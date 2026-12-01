package dashboard_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/reporter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockController is a test double for dashboard.Controller.
type mockController struct {
	snap        reporter.LiveSnapshot
	state       dashboard.State
	result      *dashboard.RunResult
	startCalled []dashboard.RunRequest
	stopCalled  bool
	startErr    error

	baselineInfo        *dashboard.BaselineInfo
	loadBaselineRaw     []byte
	loadBaselineErr     error
	clearBaselineCalled bool

	loadWithDataCalled bool
	loadWithDataYAML   []byte
	loadWithDataCSV    string
	loadWithDataErr    error

	parseInputs    []string
	parsePreview   dashboard.TargetPreview
	parseErr       error
	discoverCalled []dashboard.DiscoverRequest
	discoverErr    error

	preflightMu      sync.Mutex
	preflightCalled  []dashboard.PreflightRequest
	preflightReport  dashboard.PreflightReport
	preflightErr     error
	preflightStarted chan struct{}
	preflightBlock   chan struct{}

	scenarioCalls    int
	scenarioErr      error
	historyCalls     int
	historyErr       error
	historyReportIDs []string
	historyReportErr error
}

func (m *mockController) DiscoverScenario() (dashboard.DiscoverScenarioFile, error) {
	m.scenarioCalls++
	if m.scenarioErr != nil {
		return dashboard.DiscoverScenarioFile{}, m.scenarioErr
	}
	return dashboard.DiscoverScenarioFile{Filename: "scenario.yaml", EnvNames: []string{}}, nil
}

func (m *mockController) History() (dashboard.HistoryList, error) {
	m.historyCalls++
	if m.historyErr != nil {
		return dashboard.HistoryList{}, m.historyErr
	}
	return dashboard.HistoryList{Runs: []dashboard.HistoryRun{}}, nil
}

func (m *mockController) WriteHistoryReport(id string, _ io.Writer) error {
	m.historyReportIDs = append(m.historyReportIDs, id)
	if m.historyReportErr != nil {
		return m.historyReportErr
	}
	return fmt.Errorf("mock: %w", dashboard.ErrNotFound)
}

// Preflight 會被 HTTP handler 並行呼叫:紀錄加鎖;preflightStarted/preflightBlock
// 讓測試把預檢卡在進行中(檢查同時數量上限)。
func (m *mockController) Preflight(_ context.Context, req dashboard.PreflightRequest) (dashboard.PreflightReport, error) {
	m.preflightMu.Lock()
	m.preflightCalled = append(m.preflightCalled, req)
	m.preflightMu.Unlock()
	if m.preflightStarted != nil {
		m.preflightStarted <- struct{}{}
	}
	if m.preflightBlock != nil {
		<-m.preflightBlock
	}
	return m.preflightReport, m.preflightErr
}

func (m *mockController) ParseTarget(input string) (dashboard.TargetPreview, error) {
	m.parseInputs = append(m.parseInputs, input)
	return m.parsePreview, m.parseErr
}

func (m *mockController) LoadBaseline(raw []byte) (dashboard.BaselineInfo, error) {
	m.loadBaselineRaw = raw
	if m.loadBaselineErr != nil {
		return dashboard.BaselineInfo{}, m.loadBaselineErr
	}
	if m.baselineInfo != nil {
		return *m.baselineInfo, nil
	}
	return dashboard.BaselineInfo{}, nil
}

func (m *mockController) ClearBaseline() { m.clearBaselineCalled = true }

func (m *mockController) BaselineMeta() *dashboard.BaselineInfo { return m.baselineInfo }

func (m *mockController) Snapshot() reporter.LiveSnapshot       { return m.snap }
func (m *mockController) State() dashboard.State                { return m.state }
func (m *mockController) Result() *dashboard.RunResult          { return m.result }
func (m *mockController) ScenarioInfo() *dashboard.ScenarioMeta { return nil }
func (m *mockController) LoadScenario(_ []byte, _ string) error { return nil }
func (m *mockController) LoadScenarioWithData(yaml []byte, dataCSV string) error {
	m.loadWithDataCalled = true
	m.loadWithDataYAML = yaml
	m.loadWithDataCSV = dataCSV
	return m.loadWithDataErr
}
func (m *mockController) ActiveGuidedProfile() *dashboard.GuidedProfile { return nil }
func (m *mockController) Stop()                                         { m.stopCalled = true }
func (m *mockController) WriteReport(w io.Writer) error {
	if m.result == nil {
		return fmt.Errorf("no completed test run")
	}
	_, err := io.WriteString(w, "<html>mock report</html>")
	return err
}
func (m *mockController) StartDiscover(req dashboard.DiscoverRequest) error {
	if m.discoverErr != nil {
		return m.discoverErr
	}
	m.discoverCalled = append(m.discoverCalled, req)
	return nil
}
func (m *mockController) DiscoverProgress() ([]dashboard.DiscoverProbeSnap, *dashboard.DiscoverResultSnap, *dashboard.DiscoverCurrentSnap, []int, bool) {
	return nil, nil, nil, nil, false
}
func (m *mockController) Start(req dashboard.RunRequest) error {
	if m.startErr != nil {
		return m.startErr
	}
	m.startCalled = append(m.startCalled, req)
	m.state = dashboard.StateRunning
	return nil
}

func newTestServer(t *testing.T, ctrl dashboard.Controller) (*dashboard.Server, context.CancelFunc) {
	t.Helper()
	return newTestServerWithToken(t, ctrl, "")
}

func newTestServerWithToken(t *testing.T, ctrl dashboard.Controller, token string) (*dashboard.Server, context.CancelFunc) {
	t.Helper()
	srv := dashboard.New(ctrl, "", 0, token)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, srv.Start(ctx))
	return srv, cancel
}

func TestServer_ServesHTML(t *testing.T) {
	ctrl := &mockController{snap: reporter.LiveSnapshot{Total: 42, RPS: 10.5}}
	srv, _ := newTestServer(t, ctrl)
	assert.NotEmpty(t, srv.Addr())
}

func TestServer_WebSocket_ReceivesMetrics(t *testing.T) {
	snap := reporter.LiveSnapshot{
		Total: 100, Errors: 2, RPS: 14.5,
		P50: 80 * time.Millisecond, P99: 250 * time.Millisecond,
		ActiveVUs: 5, Elapsed: 10 * time.Second,
	}
	ctrl := &mockController{snap: snap, state: dashboard.StateRunning}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))

	assert.InDelta(t, 14.5, payload["rps"], 0.01)
	assert.Equal(t, float64(100), payload["total"])
	assert.Equal(t, float64(80), payload["p50_ms"])
	assert.Equal(t, float64(250), payload["p99_ms"])
	assert.Equal(t, "running", payload["state"])
}

func TestServer_WebSocket_IncludesResult(t *testing.T) {
	res := &dashboard.RunResult{Total: 500, RPS: 42.0, P99Ms: 150}
	ctrl := &mockController{state: dashboard.StateDone, result: res}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))

	assert.Equal(t, "done", payload["state"])
	result, ok := payload["result"].(map[string]any)
	require.True(t, ok, "result field should be present when state is done")
	assert.Equal(t, float64(500), result["total"])
	assert.InDelta(t, 42.0, result["rps"], 0.01)
}

// 觀測快照必須完整通過 JSON 契約送達瀏覽器——
// 釘住前端讀取的鍵名(status/top/excluded_ops/truncated),重構時不可默默改名。
func TestServer_WebSocket_IncludesObserveSnap(t *testing.T) {
	res := &dashboard.RunResult{
		Total: 500,
		Observe: &dashboard.ObserveSnap{
			Status:      "ok",
			Truncated:   true,
			ExcludedOps: []string{"SELECT orders"},
			Top: []dashboard.ObserveDegradation{
				{Operation: "GET /checkout", BaselineP95Ms: 30, StressedP95Ms: 270, Factor: 9},
			},
		},
	}
	ctrl := &mockController{state: dashboard.StateDone, result: res}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))

	result, ok := payload["result"].(map[string]any)
	require.True(t, ok, "result field should be present when state is done")
	obs, ok := result["observe"].(map[string]any)
	require.True(t, ok, "observe snapshot should ride along with the result")
	assert.Equal(t, "ok", obs["status"])
	assert.Equal(t, true, obs["truncated"])
	assert.Equal(t, []any{"SELECT orders"}, obs["excluded_ops"])
	top, ok := obs["top"].([]any)
	require.True(t, ok, "top degradations should be present")
	require.Len(t, top, 1)
	first := top[0].(map[string]any)
	assert.Equal(t, "GET /checkout", first["operation"])
	assert.InDelta(t, 9.0, first["factor"], 0.001)
}

// 未啟用觀測時 observe 鍵必須缺席(omitempty)——卡片以「缺席」表達未啟用,
// 空物件會被前端誤判為有資料。
func TestServer_WebSocket_OmitsObserveWhenNil(t *testing.T) {
	res := &dashboard.RunResult{Total: 500}
	ctrl := &mockController{state: dashboard.StateDone, result: res}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))

	result, ok := payload["result"].(map[string]any)
	require.True(t, ok)
	_, present := result["observe"]
	assert.False(t, present, "observe 未啟用時不應出現在 JSON")
}

func TestServer_MultipleClients(t *testing.T) {
	ctrl := &mockController{snap: reporter.LiveSnapshot{Total: 1}}
	srv, _ := newTestServer(t, ctrl)

	const numClients = 5
	conns := make([]*websocket.Conn, numClients)
	for i := range conns {
		wsURL := fmt.Sprintf("ws://%s/ws", srv.Addr())
		c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		require.NoError(t, err)
		conns[i] = c
		t.Cleanup(func() { c.Close() })
	}

	for _, c := range conns {
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, msg, err := c.ReadMessage()
		require.NoError(t, err)
		assert.NotEmpty(t, msg)
	}
}

func TestServer_ShutdownOnContextCancel(t *testing.T) {
	ctrl := &mockController{}
	srv, cancel := newTestServer(t, ctrl)
	addr := srv.Addr()

	cancel()
	time.Sleep(300 * time.Millisecond)

	_, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://%s/ws", addr), nil)
	assert.Error(t, err, "new connections should be rejected after shutdown")
}

// POST /api/baseline 上傳基準:成功回 info;controller 收到原始 bytes。
func TestServer_BaselineAPI_UploadReturnsInfo(t *testing.T) {
	ctrl := &mockController{
		baselineInfo: &dashboard.BaselineInfo{Scenario: "s", GitCommit: "abc", HasMetrics: true},
	}
	srv, _ := newTestServer(t, ctrl)

	body := `{"schema_version":1,"scenario":"s","metrics":{"total":1}}`
	resp, err := postSameOrigin(srv,
		"/api/baseline",
		"application/json",
		strings.NewReader(body),
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, body, string(ctrl.loadBaselineRaw), "controller 應收到原始 bytes")

	var info dashboard.BaselineInfo
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&info))
	assert.Equal(t, "s", info.Scenario)
	assert.True(t, info.HasMetrics)
}

// 壞 baseline 必須回 400,錯誤訊息給使用者看得懂的原因。
func TestServer_BaselineAPI_RejectsInvalid(t *testing.T) {
	ctrl := &mockController{loadBaselineErr: fmt.Errorf("解析 baseline 失敗")}
	srv, _ := newTestServer(t, ctrl)

	resp, err := postSameOrigin(srv,
		"/api/baseline",
		"application/json",
		strings.NewReader("{not json"),
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// DELETE /api/baseline 清除已載入的基準。
func TestServer_BaselineAPI_DeleteClears(t *testing.T) {
	ctrl := &mockController{baselineInfo: &dashboard.BaselineInfo{Scenario: "s"}}
	srv, _ := newTestServer(t, ctrl)

	req, err := http.NewRequest(http.MethodDelete,
		fmt.Sprintf("http://%s/api/baseline", srv.Addr()), nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "http://"+srv.Addr())
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.True(t, ctrl.clearBaselineCalled)
}

// /api/status 帶出已載入基準——GUI 重新整理後不可與 controller 實際狀態脫鉤。
func TestServer_StatusAPI_IncludesBaseline(t *testing.T) {
	ctrl := &mockController{
		state:        dashboard.StateIdle,
		baselineInfo: &dashboard.BaselineInfo{Scenario: "s", GitCommit: "abc"},
	}
	srv, _ := newTestServer(t, ctrl)

	resp, err := http.Get(fmt.Sprintf("http://%s/api/status", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()

	var payload map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	b, ok := payload["baseline"].(map[string]any)
	require.True(t, ok, "status 應含 baseline 欄位")
	assert.Equal(t, "s", b["scenario"])
}

// 未載入基準時 status 的 baseline 鍵缺席(omitempty)。
func TestServer_StatusAPI_OmitsBaselineWhenNil(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	resp, err := http.Get(fmt.Sprintf("http://%s/api/status", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()

	var payload map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	_, present := payload["baseline"]
	assert.False(t, present)
}

func TestServer_RunAPI_AcceptsValidRequest(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	body := `{"url":"http://example.com","method":"GET","vus":10,"duration":"30s"}`
	resp, err := postSameOrigin(srv,
		"/api/run",
		"application/json",
		strings.NewReader(body),
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Len(t, ctrl.startCalled, 1)
	assert.Equal(t, "http://example.com", ctrl.startCalled[0].URL)
	assert.Equal(t, 10, ctrl.startCalled[0].VUs)
}

func TestServer_RunAPI_RejectsIfAlreadyRunning(t *testing.T) {
	ctrl := &mockController{startErr: fmt.Errorf("test already running")}
	srv, _ := newTestServer(t, ctrl)

	body := `{"url":"http://example.com","vus":5,"duration":"10s"}`
	resp, err := postSameOrigin(srv,
		"/api/run",
		"application/json",
		strings.NewReader(body),
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}

func TestServer_RunAPI_RejectsInvalidMethod(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)

	resp, err := http.Get(fmt.Sprintf("http://%s/api/run", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
}

func TestServer_StopAPI_StopsTest(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateRunning}
	srv, _ := newTestServer(t, ctrl)

	resp, err := postSameOrigin(srv,
		"/api/stop",
		"application/json",
		nil,
	)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, ctrl.stopCalled)
}

func TestServer_StatusAPI_ReturnsCurrentState(t *testing.T) {
	res := &dashboard.RunResult{Total: 200, RPS: 10.0}
	ctrl := &mockController{state: dashboard.StateDone, result: res}
	srv, _ := newTestServer(t, ctrl)

	resp, err := http.Get(fmt.Sprintf("http://%s/api/status", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload))
	assert.Equal(t, "done", payload["state"])
	result, ok := payload["result"].(map[string]any)
	require.True(t, ok)
	assert.InDelta(t, 10.0, result["rps"], 0.01)
}

func TestServer_ReportAPI_DownloadsHTML(t *testing.T) {
	res := &dashboard.RunResult{Total: 500, RPS: 25.0}
	ctrl := &mockController{state: dashboard.StateDone, result: res}
	srv, _ := newTestServer(t, ctrl)

	resp, err := http.Get(fmt.Sprintf("http://%s/api/report", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
	assert.Contains(t, resp.Header.Get("Content-Disposition"), "attachment")
	assert.NotEmpty(t, resp.Header.Get("Content-Length"))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "<html")
}

func TestServer_ReportAPI_404WhenNoTestRun(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	resp, err := http.Get(fmt.Sprintf("http://%s/api/report", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestServer_Token_BlocksWithoutCredential(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	// POST /api/run without token → 401
	resp, err := http.Post(
		fmt.Sprintf("http://%s/api/run", srv.Addr()),
		"application/json",
		strings.NewReader(`{"url":"http://example.com","vus":1,"duration":"5s"}`),
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_Token_AllowsWithBearerHeader(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	req, _ := http.NewRequest(http.MethodPost,
		fmt.Sprintf("http://%s/api/run", srv.Addr()),
		strings.NewReader(`{"url":"http://example.com","vus":1,"duration":"5s"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer secret123")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
}

// M1:設了 token 時,唯讀的 status／report 也帶著結果與目標資訊,同樣要 token。
// (取代舊的 AllowsStatusWithoutCredential:那是本次刻意改掉的行為,見 CARD Decisions)
func TestServer_Token_StatusRequiresToken(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	resp := doRequest(t, srv, http.MethodGet, "/api/status", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp = doRequest(t, srv, http.MethodGet, "/api/status", map[string]string{"Authorization": "Bearer secret123"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestServer_Token_ReportRequiresToken(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	resp := doRequest(t, srv, http.MethodGet, "/api/report", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// 有 token 但還沒跑過 → 404(handler 本身的行為)
	resp = doRequest(t, srv, http.MethodGet, "/api/report", map[string]string{"Authorization": "Bearer secret123"})
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// 沒設 token(loopback):status／report 照舊不用 token。
func TestServer_NoToken_StatusAndReportOpen(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)
	assert.Equal(t, http.StatusOK, doRequest(t, srv, http.MethodGet, "/api/status", nil).StatusCode)
	assert.Equal(t, http.StatusNotFound, doRequest(t, srv, http.MethodGet, "/api/report", nil).StatusCode)
}

func TestServer_Token_WSWithQueryParam(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	// WebSocket without token → rejected
	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	_, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	assert.Error(t, err, "WS without token should be rejected")

	// WebSocket with correct token → accepted
	wsURL.RawQuery = "token=secret123"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err, "WS with correct token should connect")
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	assert.NotEmpty(t, msg)
}

// TTFT 快照的 JSON 契約:鍵名釘死(前端讀取依據)、omitempty 缺席語意。
func TestServer_WebSocket_IncludesTTFTSnap(t *testing.T) {
	res := &dashboard.RunResult{
		Total: 100,
		TTFT:  &dashboard.TTFTSnap{P50Ms: 80, P99Ms: 200, FullP50Ms: 400, FullP99Ms: 900},
	}
	ctrl := &mockController{state: dashboard.StateDone, result: res}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))
	result := payload["result"].(map[string]any)
	ttft, ok := result["ttft"].(map[string]any)
	require.True(t, ok, "ttft 快照應隨結果送達")
	assert.Equal(t, float64(80), ttft["p50_ms"])
	assert.Equal(t, float64(400), ttft["full_p50_ms"])
}

func TestServer_WebSocket_OmitsTTFTWhenNil(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateDone, result: &dashboard.RunResult{Total: 100}}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(msg, &payload))
	result := payload["result"].(map[string]any)
	_, present := result["ttft"]
	assert.False(t, present, "非串流場景 ttft 鍵應缺席")
}

// postSameOrigin 模擬瀏覽器從 dashboard 頁面本身發出的 POST:帶同源 Origin。
// 沒設 token 時,同源守門要求 POST/DELETE 必須帶同源 Origin,
// 所以既有的「正常流程」測試改走這個 helper(見 CARD Decisions)。
func postSameOrigin(srv *dashboard.Server, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodPost, "http://"+srv.Addr()+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Origin", "http://"+srv.Addr())
	return http.DefaultClient.Do(req)
}

func doRequest(t *testing.T, srv *dashboard.Server, method, path string, headers map[string]string) *http.Response {
	t.Helper()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{"url":"http://example.com","vus":1,"duration":"5s"}`)
	}
	req, err := http.NewRequest(method, "http://"+srv.Addr()+path, body)
	require.NoError(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// 驗收 1:跨站 Origin 的 POST 一律 403,controller 不得被呼叫。
func TestOrigin_CrossSitePostRejected(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	resp := doRequest(t, srv, http.MethodPost, "/api/run", map[string]string{"Origin": "http://evil.example"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, ctrl.startCalled, "跨站請求不得觸發壓測")
}

// 有 token 也一樣:跨站請求不因為帶了正確 token 就放行(token 可能被嵌在網頁裡)。
func TestOrigin_CrossSitePostRejectedEvenWithToken(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	resp := doRequest(t, srv, http.MethodPost, "/api/run", map[string]string{
		"Origin": "http://evil.example", "Authorization": "Bearer secret123",
	})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, ctrl.startCalled)
}

// Sec-Fetch-Site 是瀏覽器自己填的,網頁改不了:cross-site/same-site 都擋。
func TestOrigin_SecFetchSiteRejected(t *testing.T) {
	for _, site := range []string{"cross-site", "same-site"} {
		t.Run(site, func(t *testing.T) {
			ctrl := &mockController{state: dashboard.StateIdle}
			srv, _ := newTestServer(t, ctrl)
			resp := doRequest(t, srv, http.MethodPost, "/api/run", map[string]string{
				"Origin": "http://" + srv.Addr(), "Sec-Fetch-Site": site,
			})
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
			assert.Empty(t, ctrl.startCalled)
		})
	}
}

// 同源(Sec-Fetch-Site: same-origin 或 none)→ 正常。
func TestOrigin_SameOriginPostAllowed(t *testing.T) {
	for _, site := range []string{"same-origin", "none", ""} {
		t.Run("site="+site, func(t *testing.T) {
			ctrl := &mockController{state: dashboard.StateIdle}
			srv, _ := newTestServer(t, ctrl)
			headers := map[string]string{"Origin": "http://" + srv.Addr()}
			if site != "" {
				headers["Sec-Fetch-Site"] = site
			}
			resp := doRequest(t, srv, http.MethodPost, "/api/run", headers)
			assert.Equal(t, http.StatusAccepted, resp.StatusCode)
			assert.Len(t, ctrl.startCalled, 1)
		})
	}
}

// 沒設 token:POST 沒帶 Origin(例如 <form> 以外的非瀏覽器來源也算)→ 403。
func TestOrigin_NoTokenPostWithoutOriginRejected(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	resp := doRequest(t, srv, http.MethodPost, "/api/run", nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, ctrl.startCalled)
}

// 有 token:腳本或 curl 只帶 Bearer、不帶 Origin → 照常可用(token 本身就是授權)。
func TestOrigin_TokenPostWithoutOriginAllowed(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")

	resp := doRequest(t, srv, http.MethodPost, "/api/run", map[string]string{"Authorization": "Bearer secret123"})
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
}

// 守門套在所有會改狀態的 /api/*:逐一確認跨站 POST/DELETE 都被擋。
func TestOrigin_AllStateChangingRoutesGuarded(t *testing.T) {
	routes := []struct{ method, path string }{
		{http.MethodPost, "/api/run"},
		{http.MethodPost, "/api/stop"},
		{http.MethodPost, "/api/scenario"},
		{http.MethodPost, "/api/generate"},
		{http.MethodPost, "/api/import-har"},
		{http.MethodPost, "/api/discover"},
		{http.MethodPost, "/api/baseline"},
		{http.MethodPost, "/api/parse-target"},
		{http.MethodPost, "/api/preflight"},
		{http.MethodDelete, "/api/baseline"},
	}
	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			ctrl := &mockController{state: dashboard.StateIdle}
			srv, _ := newTestServer(t, ctrl)
			resp := doRequest(t, srv, r.method, r.path, map[string]string{"Origin": "http://evil.example"})
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
			assert.False(t, ctrl.stopCalled)
			assert.False(t, ctrl.clearBaselineCalled)
			assert.Nil(t, ctrl.loadBaselineRaw)
			assert.Empty(t, ctrl.preflightCalled)
		})
	}
}

// Origin: null(sandbox iframe、file://)也算跨站。
func TestOrigin_NullOriginRejected(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	resp := doRequest(t, srv, http.MethodPost, "/api/run", map[string]string{"Origin": "null"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

// 驗收 1:跨站 Origin 的 WebSocket 握手 → 403;同源 → 連得上。
func TestOrigin_WebSocketCrossSiteRejected(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
	h := http.Header{}
	h.Set("Origin", "http://evil.example")
	_, resp, err := websocket.DefaultDialer.Dial(wsURL.String(), h)
	require.Error(t, err, "跨站 WS 應被拒絕")
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	ok := http.Header{}
	ok.Set("Origin", "http://"+srv.Addr())
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), ok)
	require.NoError(t, err, "同源 WS 應連得上")
	_ = conn.Close()
}

// 驗收 1:預設只綁 127.0.0.1。
func TestDashboardHost_DefaultsToLoopback(t *testing.T) {
	srv := dashboard.New(&mockController{}, "", 0, "")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	require.NoError(t, srv.Start(ctx))
	assert.True(t, strings.HasPrefix(srv.Addr(), "127.0.0.1:"), "預設應只綁 loopback,得到 %s", srv.Addr())
}

// 驗收 2:非 loopback 又沒 token → 伺服器本身也拒絕啟動(縱深防禦,不只靠 CLI 檢查)。
func TestDashboardHost_NonLoopbackWithoutTokenRefused(t *testing.T) {
	srv := dashboard.New(&mockController{}, "0.0.0.0", 0, "")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	err := srv.Start(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--dashboard-token")
}

func TestLoopback_CheckBind(t *testing.T) {
	cases := []struct {
		host, token string
		wantErr     bool
	}{
		{"", "", false},
		{"127.0.0.1", "", false},
		{"localhost", "", false},
		{"::1", "", false},
		{"127.0.0.5", "", false},
		{"0.0.0.0", "", true},
		{"::", "", true},
		{"192.168.1.10", "", true},
		{"example.com", "", true},
		{"0.0.0.0", "tok", false},
		{"192.168.1.10", "tok", false},
	}
	for _, c := range cases {
		t.Run(c.host+"/"+c.token, func(t *testing.T) {
			err := dashboard.CheckBind(c.host, c.token)
			if c.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "--dashboard-token")
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// hostRequest 送出 Host header 被改寫的請求,模擬 DNS rebinding:
// 攻擊者網域解析到 127.0.0.1,瀏覽器送的 Host 與 Origin 都是攻擊者網域。
func hostRequest(t *testing.T, srv *dashboard.Server, method, path, host string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+srv.Addr()+path, nil)
	require.NoError(t, err)
	req.Host = host
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func portOf(t *testing.T, srv *dashboard.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(srv.Addr())
	require.NoError(t, err)
	return port
}

// H1:loopback 綁定時,Host 不是本機名稱 → 所有路由 403(含 GET 與 /ws)。
func TestOrigin_DNSRebindingHostRejected(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateRunning}
	srv, _ := newTestServer(t, ctrl)
	evilHost := "evil.example:" + portOf(t, srv)
	sameOriginEvil := map[string]string{"Origin": "http://" + evilHost, "Sec-Fetch-Site": "same-origin"}

	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/stop"},
		{http.MethodPost, "/api/run"},
		{http.MethodGet, "/api/status"},
		{http.MethodGet, "/api/report"},
		{http.MethodGet, "/"},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			resp := hostRequest(t, srv, c.method, c.path, evilHost, sameOriginEvil)
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		})
	}
	assert.False(t, ctrl.stopCalled, "rebinding 請求不得停掉測試")
	assert.Empty(t, ctrl.startCalled)

	t.Run("ws", func(t *testing.T) {
		h := http.Header{}
		h.Set("Host", evilHost)
		h.Set("Origin", "http://"+evilHost)
		wsURL := url.URL{Scheme: "ws", Host: srv.Addr(), Path: "/ws"}
		_, resp, err := websocket.DefaultDialer.Dial(wsURL.String(), h)
		require.Error(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})
}

// H1 正向:本機名稱(含大小寫、尾端點、IPv6 括號、沒帶 port)都正常。
func TestOrigin_LoopbackHostsAllowed(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)
	port := portOf(t, srv)
	for _, host := range []string{
		"127.0.0.1:" + port, "localhost:" + port, "[::1]:" + port,
		"LocalHost:" + port, "localhost.:" + port, "localhost", "127.0.0.2:" + port,
	} {
		t.Run(host, func(t *testing.T) {
			assert.Equal(t, http.StatusOK, hostRequest(t, srv, http.MethodGet, "/", host, nil).StatusCode)
			assert.Equal(t, http.StatusOK, hostRequest(t, srv, http.MethodGet, "/api/status", host, nil).StatusCode)
			resp := hostRequest(t, srv, http.MethodPost, "/api/stop", host, map[string]string{"Origin": "http://" + host})
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		})
	}
}

// H1:看起來像本機、其實不是的 Host 也要擋。
func TestOrigin_LookalikeHostsRejected(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)
	port := portOf(t, srv)
	for _, host := range []string{
		"localhost.evil.example:" + port, "127.0.0.1.nip.io:" + port, "0.0.0.0:" + port, "192.168.1.10:" + port,
	} {
		t.Run("host="+host, func(t *testing.T) {
			assert.Equal(t, http.StatusForbidden, hostRequest(t, srv, http.MethodGet, "/api/status", host, nil).StatusCode)
		})
	}
}
