package dashboard_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 卡 G2b:/api/preflight 的傳輸面(路由、守門、錯誤對應、JSON 契約)。

// 驗收 2:POST /api/preflight → 200,回傳 controller 的結構化結果。
func TestPreflight_API_ReturnsReport(t *testing.T) {
	ctrl := &mockController{preflightReport: dashboard.PreflightReport{
		Outcome: dashboard.PreflightPass, Method: "GET", DisplayURL: "http://t/x",
		StatusCode: 200, TotalMs: 12, DNSMs: 1, ConnectMs: 2, TTFBMs: 9, TimeoutMs: 8000,
	}}
	srv, _ := newTestServer(t, ctrl)

	resp, body := postJSON(t, srv, "/api/preflight", `{"url":"http://t/x","method":"GET"}`)

	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, "pass", got["outcome"])
	assert.EqualValues(t, 200, got["status_code"])
	for _, key := range []string{"total_ms", "dns_ms", "connect_ms", "tls_ms", "ttfb_ms"} {
		assert.Contains(t, got, key)
	}
	require.Len(t, ctrl.preflightCalled, 1)
	assert.Equal(t, "http://t/x", ctrl.preflightCalled[0].URL)
}

// 驗收 3:連不上仍是 200(預檢本身成功執行),outcome 帶說明。
func TestPreflight_API_UnreachableIs200(t *testing.T) {
	ctrl := &mockController{preflightReport: dashboard.PreflightReport{
		Outcome: dashboard.PreflightUnreachable, Title: "連不上", Cause: "c", Action: "a",
	}}
	srv, _ := newTestServer(t, ctrl)

	resp, body := postJSON(t, srv, "/api/preflight", `{"url":"http://127.0.0.1:1/"}`)

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, body, `"outcome":"unreachable"`)
	assert.Contains(t, body, `"title":"連不上"`)
}

// 驗收 5:header/body/method/allow_write 原樣交給 controller;守門錯誤 → 400。
func TestPreflight_API_PassesFieldsAndMapsGuardTo400(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)
	resp, _ := postJSON(t, srv, "/api/preflight",
		`{"url":"http://t/","method":"POST","headers":{"Authorization":"Bearer X"},"body":"{}","allow_write":true}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, ctrl.preflightCalled, 1)
	got := ctrl.preflightCalled[0]
	assert.Equal(t, "POST", got.Method)
	assert.Equal(t, "Bearer X", got.Headers["Authorization"])
	assert.Equal(t, "{}", got.Body)
	assert.True(t, got.AllowWrite)

	guard := &mockController{preflightErr: fmt.Errorf("%w: POST 可能會改動資料", dashboard.ErrInvalidRequest)}
	srv2, _ := newTestServer(t, guard)
	resp2, body2 := postJSON(t, srv2, "/api/preflight", `{"url":"http://t/","method":"POST"}`)
	assert.Equal(t, http.StatusBadRequest, resp2.StatusCode)
	assert.Contains(t, body2, "POST 可能會改動資料")
}

func TestPreflight_API_RejectsGetAndBadJSON(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)
	resp := doRequest(t, srv, http.MethodGet, "/api/preflight", nil)
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)

	resp2, _ := postJSON(t, srv, "/api/preflight", `not json`)
	assert.Equal(t, http.StatusBadRequest, resp2.StatusCode)
	assert.Empty(t, ctrl.preflightCalled)
}

// 1 MiB 上限與其他端點一致。
func TestPreflight_API_OversizedBodyRejected(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)
	huge := `{"url":"http://t/","body":"` + strings.Repeat("a", 1<<20) + `"}`
	resp, _ := postJSON(t, srv, "/api/preflight", huge)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
	assert.Empty(t, ctrl.preflightCalled)
}

// 資安檢查點:跨站 Origin → 403;設 token 時沒帶 → 401;controller 都不被呼叫。
func TestPreflight_API_CrossOriginRejected(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)
	resp := doRequest(t, srv, http.MethodPost, "/api/preflight", map[string]string{"Origin": "http://evil.example"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, ctrl.preflightCalled)
}

func TestPreflight_API_RequiresToken(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")
	resp := doRequest(t, srv, http.MethodPost, "/api/preflight", map[string]string{"Origin": "http://" + srv.Addr()})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Empty(t, ctrl.preflightCalled)
}

// 技術檢查點:壓測進行中也能預檢(不回 409)。
func TestPreflight_API_AllowedWhileRunning(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateRunning, preflightReport: dashboard.PreflightReport{Outcome: dashboard.PreflightPass}}
	srv, _ := newTestServer(t, ctrl)
	resp, _ := postJSON(t, srv, "/api/preflight", `{"url":"http://t/"}`)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

// 審查 M3:同時最多 4 個預檢;第 5 個立即回 429(中文訊息),不呼叫 controller。
func TestPreflight_API_ConcurrencyLimitReturns429(t *testing.T) {
	const limit = 4
	ctrl := &mockController{
		preflightStarted: make(chan struct{}, limit+1),
		preflightBlock:   make(chan struct{}),
	}
	srv, _ := newTestServer(t, ctrl)
	// 保險:沒有上限時第 5 個也會卡在 controller,限時放行讓測試以失敗收場而不是卡住
	release := sync.OnceFunc(func() { close(ctrl.preflightBlock) })
	time.AfterFunc(3*time.Second, release)
	t.Cleanup(release)

	var wg sync.WaitGroup
	statuses := make(chan int, limit)
	for range limit {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := postSameOrigin(srv, "/api/preflight", "application/json", strings.NewReader(`{"url":"http://t/"}`))
			if err != nil {
				statuses <- -1
				return
			}
			_ = resp.Body.Close()
			statuses <- resp.StatusCode
		}()
	}
	for range limit {
		select {
		case <-ctrl.preflightStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("前 4 個預檢沒有全部開始")
		}
	}

	resp, body := postJSON(t, srv, "/api/preflight", `{"url":"http://t/"}`)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Contains(t, body, "預檢")

	release()
	wg.Wait()
	close(statuses)
	for code := range statuses {
		assert.Equal(t, http.StatusOK, code)
	}
	ctrl.preflightMu.Lock()
	defer ctrl.preflightMu.Unlock()
	assert.Len(t, ctrl.preflightCalled, limit, "第 5 個不得送到 controller")
}

// 審查 M3:名額用完後會歸還,依序的預檢不受影響。
func TestPreflight_API_SlotsReleasedAfterCompletion(t *testing.T) {
	ctrl := &mockController{preflightErr: fmt.Errorf("%w: bad", dashboard.ErrInvalidRequest)}
	srv, _ := newTestServer(t, ctrl)
	for i := 0; i < 6; i++ {
		resp, _ := postJSON(t, srv, "/api/preflight", `{"url":"http://t/"}`)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode, "第 %d 個:錯誤路徑也要歸還名額", i+1)
	}
}
