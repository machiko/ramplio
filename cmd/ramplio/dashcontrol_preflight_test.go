package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 卡 G2b:GUI 預檢(controller 面)。
// 測試會改 preflightTimeout,本檔不可用 t.Parallel。

func newPreflightController() *dashController {
	return newDashController(protocols.DefaultHTTPConfig(), nil)
}

// shortPreflightTimeout 把預檢上限調短,讓逾時情境在測試內很快結束。
func shortPreflightTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := preflightTimeout
	preflightTimeout = d
	t.Cleanup(func() { preflightTimeout = old })
}

// 驗收 2:本機目標 → pass,有狀態碼、總時間與各階段時間。
func TestPreflight_PassReportsStatusAndTiming(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newPreflightController()

	rep, err := c.Preflight(context.Background(), dashboard.PreflightRequest{URL: rt.srv.URL + "/health", Method: "GET"})

	require.NoError(t, err)
	assert.Equal(t, dashboard.PreflightPass, rep.Outcome)
	assert.Equal(t, http.StatusOK, rep.StatusCode)
	assert.Equal(t, "GET", rep.Method)
	assert.Positive(t, rep.TotalMs+rep.TTFBMs+rep.ConnectMs, "至少要量到時間")
	assert.Equal(t, preflightTimeout.Milliseconds(), rep.TimeoutMs)
	assert.Empty(t, rep.Title)
	assert.EqualValues(t, 1, rt.count.Load(), "預檢只送 1 個請求")
}

// 5xx 也是「連得上」:pass,狀態碼照實回報。
func TestPreflight_ServerErrorIsStillPass(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c := newPreflightController()

	rep, err := c.Preflight(context.Background(), dashboard.PreflightRequest{URL: srv.URL})

	require.NoError(t, err)
	assert.Equal(t, dashboard.PreflightPass, rep.Outcome)
	assert.Equal(t, http.StatusInternalServerError, rep.StatusCode)
	assert.Equal(t, "GET", rep.Method, "空白方法沒 body 時預設 GET")
}

// 驗收 3:沒在聽的 port → unreachable,附白話說明。
func TestPreflight_UnreachableExplainsCause(t *testing.T) {
	c := newPreflightController()

	rep, err := c.Preflight(context.Background(), dashboard.PreflightRequest{URL: closedURL(t), Method: "GET"})

	require.NoError(t, err, "連不上是預檢結果,不是執行錯誤")
	assert.Equal(t, dashboard.PreflightUnreachable, rep.Outcome)
	assert.Zero(t, rep.StatusCode)
	assert.NotEmpty(t, rep.ErrorKind)
	assert.NotEmpty(t, rep.Title)
	assert.NotEmpty(t, rep.Cause)
	assert.NotEmpty(t, rep.Action)
}

// 驗收 4:目標不回應超過上限 → no_response。
func TestPreflight_TimeoutIsNoResponse(t *testing.T) {
	shortPreflightTimeout(t, 300*time.Millisecond)
	c := newPreflightController()

	rep, err := c.Preflight(context.Background(), dashboard.PreflightRequest{URL: silentServerURL(t), Method: "GET"})

	require.NoError(t, err)
	assert.Equal(t, dashboard.PreflightNoResponse, rep.Outcome)
	assert.Zero(t, rep.StatusCode)
	assert.EqualValues(t, 300, rep.TimeoutMs)
}

// 驗收 5(負向):寫入型沒勾確認 → ErrInvalidRequest,目標收到 0 個請求。
func TestPreflight_WriteGuardBlocksWithoutConfirm(t *testing.T) {
	cases := map[string]dashboard.PreflightRequest{
		"POST":            {Method: "POST", Body: `{"a":1}`},
		"DELETE":          {Method: "DELETE"},
		"method override": {Method: "GET", Headers: map[string]string{"X-HTTP-Method-Override": "DELETE"}},
		"blank with body": {Body: `{"a":1}`},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			rt := newRecordingTarget(t)
			req.URL = rt.srv.URL
			c := newPreflightController()

			_, err := c.Preflight(context.Background(), req)

			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "要對應 400")
			assert.Zero(t, rt.count.Load(), "被擋下時不得送出任何請求")
		})
	}
}

// 驗收 5(正向):勾了確認 → 剛好 1 個請求,header 與 body 照實送出。
func TestPreflight_WriteWithConfirmSendsOneFullRequest(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newPreflightController()

	rep, err := c.Preflight(context.Background(), dashboard.PreflightRequest{
		URL:        rt.srv.URL + "/orders",
		Method:     "POST",
		Headers:    map[string]string{"Authorization": "Bearer t0k", "Content-Type": "application/json"},
		Body:       `{"a":1}`,
		AllowWrite: true,
	})

	require.NoError(t, err)
	assert.Equal(t, dashboard.PreflightPass, rep.Outcome)
	reqs := rt.requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, "POST", reqs[0].Method)
	assert.Equal(t, "Bearer t0k", reqs[0].Header.Get("Authorization"))
	assert.Equal(t, "application/json", reqs[0].Header.Get("Content-Type"))
	assert.Equal(t, `{"a":1}`, reqs[0].Body)
}

// G2a 的驗證同樣套在預檢:壞 header、非 http 網址 → ErrInvalidRequest,不送請求。
func TestPreflight_ValidationRejectsBadInput(t *testing.T) {
	rt := newRecordingTarget(t)
	cases := map[string]dashboard.PreflightRequest{
		"header name":  {URL: rt.srv.URL, Headers: map[string]string{"Bad Name": "x"}},
		"header value": {URL: rt.srv.URL, Headers: map[string]string{"X-A": "a\r\nX-B: b"}},
		"scheme":       {URL: "ftp://127.0.0.1/x"},
		"no host":      {URL: "http:///x"},
		"empty":        {URL: ""},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			c := newPreflightController()
			_, err := c.Preflight(context.Background(), req)
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest))
		})
	}
	assert.Zero(t, rt.count.Load())
}

// 驗收 6:回應(序列化後)不含 header 值、body、網址裡的憑證;連不上時也一樣。
func TestPreflight_ReportDoesNotLeakSecrets(t *testing.T) {
	rt := newRecordingTarget(t)
	targets := map[string]string{
		"pass":        rt.srv.URL + "/x?token=QSECRET&page=1",
		"unreachable": closedURL(t) + "x?token=QSECRET&page=1",
	}
	for name, target := range targets {
		t.Run(name, func(t *testing.T) {
			c := newPreflightController()
			rep, err := c.Preflight(context.Background(), dashboard.PreflightRequest{
				URL:        target,
				Method:     "POST",
				Headers:    map[string]string{"Authorization": "Bearer SECRET"},
				Body:       "PWD123",
				AllowWrite: true,
			})
			require.NoError(t, err)
			raw, err := json.Marshal(rep)
			require.NoError(t, err)
			out := string(raw)
			for _, secret := range []string{"SECRET", "PWD123", "QSECRET"} {
				assert.NotContains(t, out, secret)
			}
			assert.Contains(t, rep.DisplayURL, "token=***", "網址照舊遮罩")
		})
	}
}

// 技術檢查點:預檢不動執行狀態,可與狀態讀取並行(-race 驗證)。
func TestPreflight_DoesNotTouchRunState(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newPreflightController()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Preflight(context.Background(), dashboard.PreflightRequest{URL: rt.srv.URL})
			assert.NoError(t, err)
			_ = c.State()
			_ = c.Result()
		}()
	}
	wg.Wait()

	assert.Equal(t, dashboard.StateIdle, c.State())
	assert.Nil(t, c.Result())
	assert.EqualValues(t, 4, rt.count.Load())
}

// 審查 M3:瀏覽器斷線(ctx 取消)時預檢提前結束,不等滿 8 秒上限。
func TestPreflight_CanceledContextEndsEarly(t *testing.T) {
	c := newPreflightController()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)

	start := time.Now()
	_, err := c.Preflight(ctx, dashboard.PreflightRequest{URL: silentServerURL(t), Method: "GET"})
	elapsed := time.Since(start)

	require.Error(t, err, "被取消的預檢不能回報成結果")
	assert.False(t, errors.Is(err, dashboard.ErrInvalidRequest), "取消不是輸入錯誤")
	assert.Less(t, elapsed, 2*time.Second, "應跟著 ctx 取消提前結束(上限是 %s)", preflightTimeout)
}
