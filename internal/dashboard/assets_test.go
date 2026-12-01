package dashboard_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var dashboardAssetPaths = []string{"/assets/vue.global.prod.js", "/assets/chart.umd.min.js"}

// SPA 要先載入 Vue/Chart.js 才能讀 ?token= 並帶上 Bearer,
// 所以即使設了 token,靜態函式庫也必須不帶 token 就拿得到。
func TestAssets_ServedWithoutTokenAsJavaScript(t *testing.T) {
	srv, _ := newTestServerWithToken(t, &mockController{state: dashboard.StateIdle}, "secret")
	for _, path := range dashboardAssetPaths {
		t.Run(path, func(t *testing.T) {
			resp, err := http.Get(fmt.Sprintf("http://%s%s", srv.Addr(), path))
			require.NoError(t, err)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.True(t, strings.HasPrefix(resp.Header.Get("Content-Type"), "application/javascript"), resp.Header.Get("Content-Type"))
			assert.NotEmpty(t, resp.Header.Get("Cache-Control"))
			assert.Greater(t, len(body), 100_000, "函式庫本體太小,可能不是完整檔案")
		})
	}
}

func TestAssets_RejectNonGetWith405(t *testing.T) {
	srv, _ := newTestServer(t, &mockController{state: dashboard.StateIdle})
	for _, path := range dashboardAssetPaths {
		resp, err := http.Post(fmt.Sprintf("http://%s%s", srv.Addr(), path), "text/plain", nil)
		require.NoError(t, err)
		resp.Body.Close()

		assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, path)
	}
}

func TestAssets_UnknownAssetIs404(t *testing.T) {
	srv, _ := newTestServer(t, &mockController{state: dashboard.StateIdle})

	resp, err := http.Get(fmt.Sprintf("http://%s/assets/jquery.js", srv.Addr()))
	require.NoError(t, err)
	resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// HEAD 只回標頭不回本體,瀏覽器與代理可以先探查而不下載整份函式庫。
func TestAssets_HeadReturnsHeadersWithoutBody(t *testing.T) {
	srv, _ := newTestServer(t, &mockController{state: dashboard.StateIdle})

	resp, err := http.Head(fmt.Sprintf("http://%s%s", srv.Addr(), dashboardAssetPaths[0]))
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, strings.HasPrefix(resp.Header.Get("Content-Type"), "application/javascript"))
	assert.Empty(t, body)
}

// 走真實的 ServeMux:/assets/../ 會被正規化成轉址(Go 版本不同可能是 301 或 307)到站內別的路徑,
// 絕不會把 /assets/ 以外的檔案當成 JS 吐出來。
func TestAssets_PathTraversalIsNotServedAsAsset(t *testing.T) {
	srv, _ := newTestServer(t, &mockController{state: dashboard.StateIdle})
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := client.Get(fmt.Sprintf("http://%s/assets/../server.go", srv.Addr()))
	require.NoError(t, err)
	resp.Body.Close()

	assert.True(t, resp.StatusCode >= 300 && resp.StatusCode < 400, "應為轉址,實得 %d", resp.StatusCode)
	assert.Equal(t, "/server.go", resp.Header.Get("Location"))
	assert.NotContains(t, resp.Header.Get("Content-Type"), "javascript")
}

// 首頁改載同源的函式庫,不再外連 CDN。
func TestDashboardHTML_LoadsLibrariesFromSameOrigin(t *testing.T) {
	html := servedHTML(t)

	for _, path := range dashboardAssetPaths {
		assert.Contains(t, html, `<script src="`+path+`"></script>`)
	}
}

// CSP 封鎖所有外部 origin:即使模板日後被誤加外連,瀏覽器也會擋下。
func TestDashboardHTML_SendsCSPBlockingExternalOrigins(t *testing.T) {
	srv, _ := newTestServer(t, &mockController{state: dashboard.StateIdle})

	resp, err := http.Get(fmt.Sprintf("http://%s/", srv.Addr()))
	require.NoError(t, err)
	resp.Body.Close()

	csp := resp.Header.Get("Content-Security-Policy")
	for _, directive := range []string{
		"default-src 'self'",
		"script-src 'self' 'unsafe-inline' 'unsafe-eval'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data:",
		"connect-src 'self';",
		"font-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
	} {
		assert.Contains(t, csp, directive)
	}
	assert.NotContains(t, csp, "https:", "CSP 不得放行任何外部 https origin")
	// 同源 /ws 已由 'self' 涵蓋;ws:/wss: 會放行任意主機的 WebSocket。
	assert.NotContains(t, csp, "ws:", "CSP 不得放行任意主機的 WebSocket")
	assert.NotContains(t, csp, "*", "CSP 不得使用萬用字元")
}
