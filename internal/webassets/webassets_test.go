package webassets_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/webassets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 鎖住第三方檔案的精確版本:換檔一定要同步改這裡與 THIRD_PARTY_NOTICES.md。
func TestEmbeddedAssets_MatchPinnedSHA256(t *testing.T) {
	cases := []struct {
		name    string
		content string
		sha256  string
		banner  string
	}{
		{"vue", webassets.VueJS, "c2e4b888ecbb12c7b24fd5e8bf65483ceaab73c37b79402f7968023977ed3e81", "vue v" + webassets.VueVersion},
		{"chart.js", webassets.ChartJS, "321e3a3fa98da4aaa957d10be57cbb514de0989eed8f9d726b5d05902cd01904", "Chart.js v" + webassets.ChartJSVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sum := sha256.Sum256([]byte(tc.content))

			assert.Equal(t, tc.sha256, hex.EncodeToString(sum[:]))
			assert.Contains(t, tc.content[:200], tc.banner, "檔頭版號要跟常數一致")
		})
	}
	assert.Equal(t, "3.5.46", webassets.VueVersion)
	assert.Equal(t, "4.4.0", webassets.ChartJSVersion)
}

// Chart.js 會被內嵌進 HTML 報告的 <script> 區塊,內容出現 </script 就會截斷標籤。
func TestEmbeddedAssets_HaveNoScriptEndTag(t *testing.T) {
	for name, content := range map[string]string{"vue": webassets.VueJS, "chart.js": webassets.ChartJS} {
		assert.NotContains(t, strings.ToLower(content), "</script", name)
	}
}

func TestHandler_ServesKnownAssetsAsJavaScript(t *testing.T) {
	for path, want := range map[string]string{
		webassets.VuePath:     webassets.VueJS,
		webassets.ChartJSPath: webassets.ChartJS,
	} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()

			webassets.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "application/javascript; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			assert.NotEmpty(t, rec.Header().Get("Cache-Control"))
			assert.NotEmpty(t, rec.Header().Get("ETag"))
			assert.Equal(t, want, rec.Body.String())
		})
	}
}

// 帶著上次的 ETag 重新驗證時回 304,瀏覽器沿用快取、不重傳本體。
func TestHandler_Returns304WhenETagMatches(t *testing.T) {
	first := httptest.NewRecorder()
	webassets.Handler().ServeHTTP(first, httptest.NewRequest(http.MethodGet, webassets.VuePath, nil))
	req := httptest.NewRequest(http.MethodGet, webassets.VuePath, nil)
	req.Header.Set("If-None-Match", first.Header().Get("ETag"))
	rec := httptest.NewRecorder()

	webassets.Handler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Empty(t, rec.Body.String())
}

func TestHandler_RejectsNonGetWith405(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := httptest.NewRecorder()

		webassets.Handler().ServeHTTP(rec, httptest.NewRequest(method, webassets.VuePath, nil))

		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
		assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"), method)
	}
}

// 只供應白名單上的檔案;未知名稱與路徑穿越一律 404。
func TestHandler_Returns404ForUnknownAssets(t *testing.T) {
	for _, path := range []string{"/assets/", "/assets/unknown.js", "/assets/../server.go", "/assets/vue.global.prod.js/x"} {
		rec := httptest.NewRecorder()

		webassets.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		assert.Equal(t, http.StatusNotFound, rec.Code, path)
	}
}
