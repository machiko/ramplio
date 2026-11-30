package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 卡 G2a:首頁網址/curl 解析、寫入守門、header/body 帶入與不外洩。

// seenRequest 是目標伺服器收到的一個請求的重點。
type seenRequest struct {
	Method string
	Header http.Header
	Body   string
}

// recordingTarget 記下收到的每個請求,供驗證 header/body 是否真的送出、或一個都沒送。
type recordingTarget struct {
	srv   *httptest.Server
	mu    sync.Mutex
	reqs  []seenRequest
	count atomic.Int64
}

func newRecordingTarget(t *testing.T) *recordingTarget {
	t.Helper()
	rt := &recordingTarget{}
	rt.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rt.mu.Lock()
		rt.reqs = append(rt.reqs, seenRequest{Method: r.Method, Header: r.Header.Clone(), Body: string(body)})
		rt.mu.Unlock()
		rt.count.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(rt.srv.Close)
	return rt
}

func (rt *recordingTarget) requests() []seenRequest {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return append([]seenRequest(nil), rt.reqs...)
}

func (rt *recordingTarget) waitFirst(t *testing.T) seenRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if reqs := rt.requests(); len(reqs) > 0 {
			return reqs[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("目標伺服器沒有收到任何請求")
	return seenRequest{}
}

// 驗收 1:貼網址 → GET、網址原樣帶回、不是寫入。
func TestParseTarget_PlainURL(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	got, err := c.ParseTarget("  http://127.0.0.1:8080/api?page=1 \n")
	require.NoError(t, err)
	assert.Equal(t, "GET", got.Method)
	assert.Equal(t, "http://127.0.0.1:8080/api?page=1", got.URL)
	assert.Equal(t, "http://127.0.0.1:8080/api?page=1", got.DisplayURL)
	assert.Empty(t, got.Headers)
	assert.Zero(t, got.BodyBytes)
	assert.False(t, got.IsWrite)
	assert.False(t, got.Uncertain)
}

// 網址帶 ?token= 時,顯示用的網址要遮罩,原網址照樣帶回供開跑。
func TestParseTarget_DisplayURLMasked(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	got, err := c.ParseTarget("https://api.example.com/x?token=SECRET&page=1")
	require.NoError(t, err)
	assert.NotContains(t, got.DisplayURL, "SECRET")
	assert.Contains(t, got.URL, "token=SECRET")
}

// 驗收 2:貼 curl → POST、header 原值(供編輯)、body 與位元組數、判定為寫入。
func TestParseTarget_Curl(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	got, err := c.ParseTarget(`curl -H 'Authorization: Bearer SECRET' -d '{"a":1}' http://127.0.0.1:1/api`)
	require.NoError(t, err)
	assert.Equal(t, "POST", got.Method)
	assert.Equal(t, "http://127.0.0.1:1/api", got.URL)
	assert.Equal(t, "Bearer SECRET", got.Headers["Authorization"])
	assert.Equal(t, `{"a":1}`, got.Body)
	assert.Equal(t, 7, got.BodyBytes)
	assert.True(t, got.IsWrite)
	for _, w := range got.Warnings {
		assert.NotContains(t, w, "SECRET", "警告不得帶出 header 值")
	}
}

// GET 帶方法覆寫 header 也算寫入(與 CLI 相同)。
func TestParseTarget_MethodOverrideIsWrite(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	got, err := c.ParseTarget(`curl -H 'X-HTTP-Method-Override: DELETE' http://127.0.0.1:1/x`)
	require.NoError(t, err)
	assert.Equal(t, "GET", got.Method)
	assert.True(t, got.IsWrite)
}

// curl 有無法重現的部分 → Uncertain,前端比照寫入要求勾選。
func TestParseTarget_CurlUncertain(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	got, err := c.ParseTarget(`curl --proxy http://p:1 http://127.0.0.1:1/x`)
	require.NoError(t, err)
	assert.True(t, got.Uncertain)
	assert.NotEmpty(t, got.Warnings)
}

// 驗收 8:不是網址也不是 curl、空字串、非 http(s) → ErrInvalidRequest(中文訊息)。
func TestParseTarget_InvalidInput(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	for _, in := range []string{"", "   ", "hello world", "ftp://example.com/x", "example.com/path", "curl -H 'X: 1'", `curl 'http://x`, "curl ftp://example.com/"} {
		t.Run(in, func(t *testing.T) {
			_, err := c.ParseTarget(in)
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "應包住 ErrInvalidRequest: %v", err)
			assert.Regexp(t, `\p{Han}`, err.Error(), "訊息要有中文說明")
		})
	}
}

// 驗收 4:POST 沒帶 allow_write → ErrInvalidRequest,目標收到 0 個請求,狀態不變。
func TestWriteGuard_RunBlocksWriteWithoutConfirm(t *testing.T) {
	cases := []dashboard.RunRequest{
		{Method: "POST", VUs: 1, Duration: "3s"},
		{Method: "delete", RPS: 5, Duration: "3s"},
		{Method: "GET", VUs: 1, Duration: "3s", Headers: map[string]string{"x-http-method-override": "DELETE"}},
		{Method: "", VUs: 1, Duration: "3s", Body: "payload"}, // 方法空白+有 body = POST(與 CLI 相同)
	}
	for _, req := range cases {
		t.Run(req.Method+"/"+req.Body, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			req.URL = rt.srv.URL
			err := c.Start(req)
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "寫入守門應回 ErrInvalidRequest: %v", err)
			assert.Equal(t, dashboard.StateIdle, c.State())
			time.Sleep(200 * time.Millisecond)
			assert.Zero(t, rt.count.Load(), "被擋下時不得送出任何請求")
		})
	}
}

func TestWriteGuard_DiscoverBlocksWriteWithoutConfirm(t *testing.T) {
	cases := []dashboard.DiscoverRequest{
		{Method: "DELETE"},
		{Method: "GET", Headers: map[string]string{"X-Method-Override": "PUT"}},
		{Body: "payload"},
	}
	for _, req := range cases {
		t.Run(req.Method+"/"+req.Body, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			req.URL = rt.srv.URL
			req.MaxRPS, req.ProbeDuration = 5, "1s"
			err := c.StartDiscover(req)
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%v", err)
			assert.Equal(t, dashboard.StateIdle, c.State())
			time.Sleep(200 * time.Millisecond)
			assert.Zero(t, rt.count.Load())
		})
	}
}

// 驗證錯誤(網址空白、時間格式錯)也走 ErrInvalidRequest → 400;已在執行中不是。
func TestWriteGuard_ValidationErrorsAreInvalidRequest(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	for _, req := range []dashboard.RunRequest{
		{URL: "", VUs: 1, Duration: "3s"},
		{URL: "http://127.0.0.1:1/", VUs: 1, Duration: "abc"},
		{URL: "http://127.0.0.1:1/", VUs: 9999, Duration: "3s"},
	} {
		err := c.Start(req)
		require.Error(t, err)
		assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%+v → %v", req, err)
	}
	for _, req := range []dashboard.DiscoverRequest{
		{URL: ""},
		{URL: "http://127.0.0.1:1/", Tolerance: "x"},
		{URL: "http://127.0.0.1:1/", ProbeDuration: "x"},
	} {
		err := c.StartDiscover(req)
		require.Error(t, err)
		assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%+v → %v", req, err)
	}

	rt := newRecordingTarget(t)
	require.NoError(t, c.Start(dashboard.RunRequest{URL: rt.srv.URL, VUs: 1, Duration: "30s"}))
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })
	err := c.Start(dashboard.RunRequest{URL: rt.srv.URL, VUs: 1, Duration: "30s"})
	require.Error(t, err)
	assert.False(t, errors.Is(err, dashboard.ErrInvalidRequest), "已在執行中要維持 409,不能變成 400")
}

// 驗收 3:勾選確認後,目標收到的請求帶有該 header 和 body(VU 與 rate 兩種模式)。
func TestDashboardHeaders_RunSendsHeadersAndBody(t *testing.T) {
	for _, mode := range []string{"vu", "rate"} {
		t.Run(mode, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			req := dashboard.RunRequest{
				URL: rt.srv.URL, Method: "POST", Duration: "30s", AllowWrite: true,
				Headers: map[string]string{"Authorization": "Bearer SECRET", "Content-Type": "application/json"},
				Body:    `{"a":1}`,
			}
			if mode == "vu" {
				// VU 模式三段等分:3s → 每段 1s,第一個 VU 在 1s 內起來
				req.VUs, req.Duration = 1, "3s"
			} else {
				req.RPS = 5
			}
			require.NoError(t, c.Start(req))
			t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })

			got := rt.waitFirst(t)
			assert.Equal(t, "POST", got.Method)
			assert.Equal(t, "Bearer SECRET", got.Header.Get("Authorization"))
			assert.Equal(t, "application/json", got.Header.Get("Content-Type"))
			assert.Equal(t, `{"a":1}`, got.Body)
		})
	}
}

// 驗收 5:discover 跑帶 header 的 GET → 目標收到的請求都帶該 header。
func TestDashboardHeaders_DiscoverSendsHeaders(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	require.NoError(t, c.StartDiscover(dashboard.DiscoverRequest{
		URL: rt.srv.URL, Method: "GET", MaxRPS: 5, ProbeDuration: "1s",
		Headers: map[string]string{"Authorization": "Bearer DISC"},
	}))
	waitDashDone(t, c, dashHistoryWait)

	reqs := rt.requests()
	require.NotEmpty(t, reqs)
	for i, r := range reqs {
		assert.Equal(t, "GET", r.Method, "第 %d 個請求", i)
		assert.Equal(t, "Bearer DISC", r.Header.Get("Authorization"), "第 %d 個請求", i)
	}
}

// 驗收 3(discover):勾選後的寫入方法照樣帶 body 送出。
func TestDashboardHeaders_DiscoverWriteWithConfirmSendsBody(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	require.NoError(t, c.StartDiscover(dashboard.DiscoverRequest{
		URL: rt.srv.URL, Method: "PUT", Body: "B", AllowWrite: true, MaxRPS: 5, ProbeDuration: "1s",
	}))
	waitDashDone(t, c, dashHistoryWait)
	got := rt.waitFirst(t)
	assert.Equal(t, "PUT", got.Method)
	assert.Equal(t, "B", got.Body)
}

// 驗收 6:同網址、不同 Authorization → 不比較;相同 header → 自動比較。
// 先存的那筆用 CLI 的 runTargetKey 算 key,同時證明和 CLI 互通。
func TestDashboardHeaders_CompareSeparatesAccounts(t *testing.T) {
	target := okTarget(t)
	dir := t.TempDir()
	alice := map[string]string{"Authorization": "Bearer alice"}
	bob := map[string]string{"Authorization": "Bearer bob"}
	cliKey := runTargetKey(runLoad{Method: "GET", URL: target.URL, VUs: 1, Duration: "2s", Headers: alice})
	saveRecord(t, dir, cliRunRecord(t, "alice-previous", cliKey))

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir

	require.NoError(t, c.Start(dashboard.RunRequest{URL: target.URL, VUs: 1, Duration: "2s", Headers: bob}))
	waitDashDone(t, c, dashHistoryWait)
	res := c.Result()
	require.NotNil(t, res)
	assert.Nil(t, res.Compare, "不同帳號不應跟上一筆比較")

	require.NoError(t, c.Start(dashboard.RunRequest{URL: target.URL, VUs: 1, Duration: "2s", Headers: alice}))
	waitDashDone(t, c, dashHistoryWait)
	res = c.Result()
	require.NotNil(t, res)
	require.NotNil(t, res.Compare, "相同 header 應自動比較")
	assert.Equal(t, "alice-previous", res.Compare.BaselineScenario)
}

// 驗收 6(discover):discover 的 key 也帶 header 指紋。
func TestDashboardHeaders_DiscoverKeyIncludesHeaders(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	hdr := map[string]string{"Authorization": "Bearer alice"}
	require.NoError(t, c.StartDiscover(dashboard.DiscoverRequest{URL: rt.srv.URL, MaxRPS: 5, ProbeDuration: "1s", Headers: hdr}))
	c.mu.RLock()
	got := c.historyKey
	c.mu.RUnlock()
	waitDashDone(t, c, dashHistoryWait)
	want := discoverTargetKey(protocols.Request{Method: "GET", URL: rt.srv.URL, Headers: hdr}, 2*time.Second, 5, time.Second)
	assert.Equal(t, want, got)
}

// captureStdio 把 os.Stdout/os.Stderr 換成管線,回傳取出內容的函式(伺服器 log 走這兩條)。
func captureStdio(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	var buf strings.Builder
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		os.Stdout, os.Stderr = origOut, origErr
		_ = w.Close()
		<-done
		_ = r.Close()
	}
	t.Cleanup(restore)
	return func() string {
		restore()
		return buf.String()
	}
}

// 驗收 7:帶 Authorization: Bearer SECRET 與 body PWD123 跑完 →
// /ws 訊息、/api/status、紀錄檔、伺服器 log 都不含 SECRET、PWD123。
func TestDashboardHeaders_NoLeak(t *testing.T) {
	const secret, pwd = "SECRET", "PWD123"
	rt := newRecordingTarget(t)
	dir := t.TempDir()
	logs := captureStdio(t)

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	srv := dashboard.New(c, "", 0, "")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, srv.Start(ctx))

	req := dashboard.RunRequest{
		URL: rt.srv.URL + "/login?token=" + secret, Method: "POST", VUs: 1, Duration: "2s", AllowWrite: true,
		Headers: map[string]string{"Authorization": "Bearer " + secret}, Body: `{"password":"` + pwd + `"}`,
	}
	require.NoError(t, c.Start(req))

	conn, _, err := websocket.DefaultDialer.Dial("ws://"+srv.Addr()+"/ws", nil)
	require.NoError(t, err)
	defer conn.Close()
	_, running, err := conn.ReadMessage()
	require.NoError(t, err)

	waitDashDone(t, c, dashHistoryWait)
	_, done, err := conn.ReadMessage()
	require.NoError(t, err)
	_, done2, err := conn.ReadMessage() // 再讀一則,確保拿到 done 之後的廣播
	require.NoError(t, err)

	resp, err := http.Get("http://" + srv.Addr() + "/api/status")
	require.NoError(t, err)
	status, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)

	files, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	require.NoError(t, err)
	more, err := filepath.Glob(filepath.Join(dir, "*.json"))
	require.NoError(t, err)
	files = append(files, more...)
	require.NotEmpty(t, files, "應留下紀錄檔")
	var records strings.Builder
	for _, f := range files {
		b, rerr := os.ReadFile(f)
		require.NoError(t, rerr)
		records.Write(b)
	}

	out := logs()
	sent := rt.waitFirst(t)
	assert.Equal(t, "Bearer "+secret, sent.Header.Get("Authorization"), "憑證要真的送到目標,這個不外洩檢查才有意義")
	assert.Contains(t, sent.Body, pwd)
	for name, text := range map[string]string{
		"ws(running)": string(running), "ws(done)": string(done) + string(done2),
		"/api/status": string(status), "紀錄檔": records.String(), "伺服器 log": out,
	} {
		assert.NotContains(t, text, secret, "%s 含 header 值或網址憑證", name)
		assert.NotContains(t, text, pwd, "%s 含 body 內容", name)
	}
}

// ── 第 5 段第 1 輪(審查 H1、M1、M2、L4) ──

// 審查 H1:guided 也要寫入守門。方法以實際要送的為準(空白時 checkout-like 預設 POST)。
func TestWriteGuard_GuidedBlocksWriteWithoutConfirm(t *testing.T) {
	cases := map[string]dashboard.GuidedProfile{
		"explicit DELETE":       {Method: "DELETE", ScenarioKind: "api"},
		"checkout-like default": {ScenarioKind: "checkout-like"},
		"padded lower post":     {Method: " post ", ScenarioKind: "browse"},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			p.URL, p.ConcurrentUsers, p.TrafficShape = rt.srv.URL, 1, "steady"
			err := c.Start(dashboard.RunRequest{Profile: &p})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "guided 寫入守門應回 ErrInvalidRequest: %v", err)
			assert.Equal(t, dashboard.StateIdle, c.State())
			assert.Nil(t, c.ActiveGuidedProfile())
			time.Sleep(200 * time.Millisecond)
			assert.Zero(t, rt.count.Load(), "被擋下時不得送出任何請求")
		})
	}
}

// 審查 H1 正向:帶 allow_write 的 guided 寫入照常開跑,送出的是實際方法。
func TestWriteGuard_GuidedAllowedWithConfirm(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	err := c.Start(dashboard.RunRequest{AllowWrite: true, Profile: &dashboard.GuidedProfile{
		URL: rt.srv.URL, ScenarioKind: "checkout-like", ConcurrentUsers: 1, TrafficShape: "steady",
	}})
	require.NoError(t, err)
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })
	assert.Equal(t, "POST", rt.waitFirst(t).Method)
}

// guided 的 GET 不需要確認(既有 guided 流程不受影響)。
func TestWriteGuard_GuidedReadNeedsNoConfirm(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	require.NoError(t, c.Start(dashboard.RunRequest{Profile: &dashboard.GuidedProfile{
		URL: rt.srv.URL, ScenarioKind: "api", ConcurrentUsers: 1, TrafficShape: "steady",
	}}))
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })
}

// 審查 M2:寫入判定的邊界——方法前後空白、大小寫混用、X-HTTP-Method 覆寫。
func TestWriteGuard_MethodNormalizationTable(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		headers map[string]string
	}{
		{"padded lower delete", " delete ", nil},
		{"mixed case post", "PoSt", nil},
		{"mixed case patch", "patch", nil},
		{"X-HTTP-Method override", "GET", map[string]string{"X-HTTP-Method": "DELETE"}},
		{"lowercase override name", "get", map[string]string{"x-http-method-override": "PUT"}},
	}
	for _, tc := range cases {
		t.Run("run/"+tc.name, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			err := c.Start(dashboard.RunRequest{URL: rt.srv.URL, Method: tc.method, Headers: tc.headers, VUs: 1, Duration: "3s"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%v", err)
			time.Sleep(100 * time.Millisecond)
			assert.Zero(t, rt.count.Load())
		})
		t.Run("discover/"+tc.name, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			err := c.StartDiscover(dashboard.DiscoverRequest{URL: rt.srv.URL, Method: tc.method, Headers: tc.headers, MaxRPS: 5, ProbeDuration: "1s"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%v", err)
			time.Sleep(100 * time.Millisecond)
			assert.Zero(t, rt.count.Load())
		})
	}
	// 方法大小寫混用且已確認時,送出的是正規化後的大寫方法
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	require.NoError(t, c.Start(dashboard.RunRequest{URL: rt.srv.URL, Method: " pAtCh ", AllowWrite: true, RPS: 5, Duration: "30s"}))
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })
	assert.Equal(t, "PATCH", rt.waitFirst(t).Method)
}

// 審查 M1:header 名稱與值要合法;不分大小寫重複的名稱也拒絕。錯誤訊息不得帶值。
func TestWriteGuard_InvalidHeadersRejected(t *testing.T) {
	const secret = "SECRETVALUE"
	cases := map[string]map[string]string{
		"CRLF in value":        {"X-A": secret + "\r\nX-Injected: 1"},
		"LF in value":          {"X-A": secret + "\nX"},
		"NUL in value":         {"X-A": secret + "\x00"},
		"empty name":           {"": secret},
		"space in name":        {"X A": secret},
		"colon in name":        {"X:A": secret},
		"non-ascii name":       {"X-名稱": secret},
		"case-insensitive dup": {"x-a": secret, "X-A": secret + "2"},
	}
	for name, h := range cases {
		t.Run("run/"+name, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			err := c.Start(dashboard.RunRequest{URL: rt.srv.URL, Headers: h, VUs: 1, Duration: "3s"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%v", err)
			assert.NotContains(t, err.Error(), secret, "錯誤訊息不得回顯 header 值")
			time.Sleep(100 * time.Millisecond)
			assert.Zero(t, rt.count.Load())
		})
		t.Run("discover/"+name, func(t *testing.T) {
			rt := newRecordingTarget(t)
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			err := c.StartDiscover(dashboard.DiscoverRequest{URL: rt.srv.URL, Headers: h, MaxRPS: 5, ProbeDuration: "1s"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "%v", err)
			assert.NotContains(t, err.Error(), secret)
			time.Sleep(100 * time.Millisecond)
			assert.Zero(t, rt.count.Load())
		})
	}
}

// 合法 header(含 tab、obs-text 值與常見 token 字元名稱)照常通過。
func TestWriteGuard_ValidHeadersAccepted(t *testing.T) {
	rt := newRecordingTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	h := map[string]string{"X-Trace_ID.v2!#$%&'*+^`|~": "a\tb", "Accept-Language": "zh-TW", "X-Empty": ""}
	require.NoError(t, c.Start(dashboard.RunRequest{URL: rt.srv.URL, Headers: h, RPS: 5, Duration: "30s"}))
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })
	assert.Equal(t, "zh-TW", rt.waitFirst(t).Header.Get("Accept-Language"))
}

// 審查 L4:快速測試與 discover 也只接受 http(s) 網址。
func TestWriteGuard_NonHTTPURLRejected(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	for _, u := range []string{"ftp://example.com/", "example.com/path", "file:///etc/passwd", "http://"} {
		t.Run(u, func(t *testing.T) {
			err := c.Start(dashboard.RunRequest{URL: u, VUs: 1, Duration: "3s"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "run: %v", err)
			err = c.StartDiscover(dashboard.DiscoverRequest{URL: u, MaxRPS: 5, ProbeDuration: "1s"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, dashboard.ErrInvalidRequest), "discover: %v", err)
			assert.Equal(t, dashboard.StateIdle, c.State())
		})
	}
}
