package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/machiko/ramplio/v3/internal/importer"
	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/reporter"
	"github.com/machiko/ramplio/v3/internal/webassets"
)

// StepMetric is the per-step metrics payload in a wsMessage.
type StepMetric struct {
	Name   string  `json:"name"`
	Total  int64   `json:"total"`
	P50Ms  int64   `json:"p50_ms"`
	P90Ms  int64   `json:"p90_ms"`
	P95Ms  int64   `json:"p95_ms"`
	P99Ms  int64   `json:"p99_ms"`
	ErrPct float64 `json:"err_pct"`
}

// GroupMetric is the per-group aggregated metrics payload in a wsMessage.
type GroupMetric struct {
	Name   string  `json:"name"`
	Total  int64   `json:"total"`
	P50Ms  int64   `json:"p50_ms"`
	P95Ms  int64   `json:"p95_ms"`
	P99Ms  int64   `json:"p99_ms"`
	ErrPct float64 `json:"err_pct"`
}

// wsMessage is the JSON payload pushed to every connected dashboard client.
type wsMessage struct {
	RPS          float64 `json:"rps"`
	Total        int64   `json:"total"`
	Errors       int64   `json:"errors"`
	ErrorPct     float64 `json:"error_pct"`
	MeanMs       int64   `json:"mean_ms"`
	P50Ms        int64   `json:"p50_ms"`
	P90Ms        int64   `json:"p90_ms"`
	P95Ms        int64   `json:"p95_ms"`
	P99Ms        int64   `json:"p99_ms"`
	ActiveVUs    int     `json:"active_vus"`
	StageCurrent int     `json:"stage_current"`
	StageTotal   int     `json:"stage_total"`
	StagePct     float64 `json:"stage_pct"`
	ElapsedS     float64 `json:"elapsed_s"`
	State        State   `json:"state"`
	// Verdict is the live plain-language reading of the current snapshot, using
	// the same shared source as the CLI so the live view speaks identical wording.
	Verdict          *reporter.Interpretation `json:"verdict,omitempty"`
	Result           *RunResult               `json:"result,omitempty"`
	ScenarioInfo     *ScenarioMeta            `json:"scenario_info,omitempty"`
	GuidedProfile    *GuidedProfile           `json:"guided_profile,omitempty"` // non-nil during a guided test
	StepMetrics      []StepMetric             `json:"step_metrics,omitempty"`
	GroupMetrics     []GroupMetric            `json:"group_metrics,omitempty"`
	DiscoverMode     bool                     `json:"discover_mode,omitempty"`
	DiscoverProbes   []DiscoverProbeSnap      `json:"discover_probes,omitempty"`
	DiscoverResult   *DiscoverResultSnap      `json:"discover_result,omitempty"`
	DiscoverCurrent  *DiscoverCurrentSnap     `json:"discover_current,omitempty"`
	DiscoverProbeSeq []int                    `json:"discover_probe_seq,omitempty"`
}

// Server serves the embedded dashboard HTML and streams live metrics over WebSocket.
// It also exposes a REST control API for starting and stopping tests.
type Server struct {
	ctrl     Controller
	host     string
	port     int
	token    string
	upgrader websocket.Upgrader
	addr     string
	ctx      context.Context
	// preflightSlots 限制同時進行的預檢數量(每個都會對目標送真實請求並佔住連線)。
	preflightSlots chan struct{}
}

// maxConcurrentPreflights 是同時進行的預檢上限;滿了立即回 429,不排隊。
const maxConcurrentPreflights = 4

// New creates a dashboard Server backed by the given Controller.
// host defaults to DefaultHost (loopback only) when empty.
// token, if non-empty, enables Bearer-token protection on state-changing endpoints.
func New(ctrl Controller, host string, port int, token string) *Server {
	if host == "" {
		host = DefaultHost
	}
	s := &Server{
		ctrl:           ctrl,
		host:           host,
		port:           port,
		token:          token,
		preflightSlots: make(chan struct{}, maxConcurrentPreflights),
	}
	s.upgrader = websocket.Upgrader{CheckOrigin: s.sameOrigin}
	return s
}

// requireToken is middleware that enforces Bearer token auth when s.token is set.
// It checks Authorization: Bearer <token> for HTTP requests and ?token=<token> for WebSocket.
func (s *Server) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.token == "" {
			next(w, r)
			return
		}
		var provided string
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			provided = strings.TrimPrefix(auth, "Bearer ")
		} else {
			provided = r.URL.Query().Get("token")
		}
		if provided != s.token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// Addr returns the actual bound address (host:port) after Start() has been called.
func (s *Server) Addr() string { return s.addr }

// Start begins serving the dashboard in the background. It returns when the
// HTTP listener is ready. The server shuts down gracefully when ctx is cancelled.
func (s *Server) Start(ctx context.Context) error {
	if err := CheckBind(s.host, s.token); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serveDashboard)
	// 前端函式庫不需要 token:SPA 要先載入它們才讀得到 ?token=。
	mux.Handle("/assets/", webassets.Handler())
	mux.HandleFunc("/ws", s.requireToken(s.handleWS))
	mux.HandleFunc("/api/run", s.guardOrigin(s.requireToken(s.handleRun)))
	mux.HandleFunc("/api/stop", s.guardOrigin(s.requireToken(s.handleStop)))
	mux.HandleFunc("/api/status", s.requireToken(s.handleStatus))
	mux.HandleFunc("/api/scenario", s.guardOrigin(s.requireToken(s.handleScenario)))
	mux.HandleFunc("/api/generate", s.guardOrigin(s.requireToken(s.handleGenerate)))
	mux.HandleFunc("/api/import-har", s.guardOrigin(s.requireToken(s.handleImportHAR)))
	mux.HandleFunc("/api/report", s.requireToken(s.handleReport))
	mux.HandleFunc("/api/discover", s.guardOrigin(s.requireToken(s.handleDiscover)))
	mux.HandleFunc("/api/baseline", s.guardOrigin(s.requireToken(s.handleBaseline)))
	mux.HandleFunc("/api/parse-target", s.guardOrigin(s.requireToken(s.handleParseTarget)))
	mux.HandleFunc("/api/preflight", s.guardOrigin(s.requireToken(s.handlePreflight)))
	// 轉情境用 POST 是為了套上同源守門(回應含情境檔內容)。
	mux.HandleFunc("/api/discover/scenario", s.guardOrigin(s.requireToken(s.handleDiscoverScenario)))
	mux.HandleFunc("/api/history", s.requireToken(s.handleHistory))
	mux.HandleFunc("/api/history/report", s.requireToken(s.handleHistoryReport))

	// ReadHeaderTimeout guards against slowloris-style header stalls. Read/Write
	// timeouts are deliberately omitted: /ws streams metrics on a long-lived
	// connection that a WriteTimeout would sever.
	srv := &http.Server{Handler: s.guardHost(mux), ReadHeaderTimeout: 10 * time.Second}
	s.ctx = ctx

	ready := make(chan error, 1)
	go func() {
		ln, err := newListener(s.host, s.port)
		if err != nil {
			ready <- err
			return
		}
		s.addr = ln.Addr().String()
		ready <- nil

		go func() {
			<-ctx.Done()
			shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(shutCtx)
		}()

		_ = srv.Serve(ln)
	}()

	return <-ready
}

// dashboardCSP blocks every external origin: scripts, styles, fonts, images and
// connections may only come from the dashboard itself (plus data: images).
// connect-src 'self' also covers the same-origin /ws WebSocket (CSP Level 3);
// ws:/wss: are deliberately omitted because they would allow any host.
// The goal of this phase is "zero external origins", not a strict script
// policy: 'unsafe-inline' is needed for the inline app script and
// style attributes, and 'unsafe-eval' because the Vue global build compiles
// in-DOM templates at runtime with new Function.
const dashboardCSP = "default-src 'self'; " +
	"script-src 'self' 'unsafe-inline' 'unsafe-eval'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"connect-src 'self'; " +
	"font-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'self'"

func (s *Server) serveDashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", dashboardCSP)
	_, _ = w.Write(dashboardHTML)
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			data, _ := json.Marshal(s.buildWSMessage())
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req RunRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := s.ctrl.Start(req); err != nil {
		writeStartError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// maxRequestBytes 是 /api/run、/api/discover、/api/parse-target、/api/preflight 的 request body 上限:
// 一段 curl 或一個 API body 遠小於此,上限防止誤貼大檔佔用記憶體。
const maxRequestBytes = 1 << 20

// decodeJSONBody 以 maxRequestBytes 為上限解 JSON;超過回 413、格式錯回 400。
// 回 false 時已寫好錯誤回應。
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "請求內容過大(上限 1MiB)", http.StatusRequestEntityTooLarge)
		return false
	}
	http.Error(w, "invalid request body", http.StatusBadRequest)
	return false
}

// writeStartError 把 controller 的錯誤對應成狀態碼:使用者輸入問題(驗證、
// 寫入守門)→ 400;其他(已在執行中)→ 409。
func writeStartError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrInvalidRequest) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Error(w, err.Error(), http.StatusConflict)
}

// parseTargetRequest 是 /api/parse-target 的輸入:首頁貼上的網址或整段 curl。
type parseTargetRequest struct {
	Input string `json:"input"`
}

// handleParseTarget 解析首頁輸入。回應含原始 header 值供前端編輯(瀏覽器
// 本來就持有它們,端點受 Host 白名單、同源與 token 保護);不寫任何 log。
func (s *Server) handleParseTarget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req parseTargetRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	preview, err := s.ctrl.ParseTarget(req.Input)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(preview)
}

// handlePreflight 對目標送 1 個真實請求並回傳結構化結果。連不上也回 200
// (預檢本身成功執行);輸入錯誤或寫入守門 → 400;同時進行的預檢已達上限 → 429。
// 預檢跟著 r.Context() 走:瀏覽器斷線就提前結束。不寫任何 log。
func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req PreflightRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	select {
	case s.preflightSlots <- struct{}{}:
		defer func() { <-s.preflightSlots }()
	default:
		http.Error(w, fmt.Sprintf("同時進行的預檢已達上限(%d 個),請等前面的預檢結束再試", maxConcurrentPreflights),
			http.StatusTooManyRequests)
		return
	}
	report, err := s.ctrl.Preflight(r.Context(), req)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrInvalidRequest) {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(report)
}

// maxBaselineBytes 是上傳 baseline 的大小上限;正常快照僅數 KB,
// 上限防止誤傳大檔佔用記憶體。
const maxBaselineBytes = 1 << 20

// handleBaseline 管理待比較的基準:POST 上傳、DELETE 清除。
func (s *Server) handleBaseline(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxBaselineBytes+1))
		if err != nil {
			http.Error(w, "讀取上傳內容失敗", http.StatusBadRequest)
			return
		}
		if len(raw) > maxBaselineBytes {
			http.Error(w, "baseline 檔案過大(上限 1MB)", http.StatusRequestEntityTooLarge)
			return
		}
		info, err := s.ctrl.LoadBaseline(raw)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	case http.MethodDelete:
		s.ctrl.ClearBaseline()
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.ctrl.Stop()
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleImportHAR(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 10<<20)) // 10 MB
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	yaml, err := importer.ConvertBytes(data, importer.DefaultOptions(), "upload.har")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.ctrl.LoadScenario(yaml, ""); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleScenario(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20)) // 1 MB limit
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	if err := s.ctrl.LoadScenario(body, ""); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Generate into a buffer first so any template error returns a clean HTTP
	// error before headers are sent. Writing partial HTML to w and then calling
	// http.Error leaves the browser with an incomplete response that hangs.
	var buf bytes.Buffer
	if err := s.ctrl.WriteReport(&buf); err != nil {
		http.Error(w, "report not available: run a test first", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ramplio-report.html"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	type response struct {
		State    State         `json:"state"`
		Result   *RunResult    `json:"result,omitempty"`
		Baseline *BaselineInfo `json:"baseline,omitempty"`
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response{
		State:    s.ctrl.State(),
		Result:   s.ctrl.Result(),
		Baseline: s.ctrl.BaselineMeta(),
	})
}

func (s *Server) buildWSMessage() wsMessage {
	snap := s.ctrl.Snapshot()
	errPct := 0.0
	if snap.Total > 0 {
		errPct = float64(snap.Errors) / float64(snap.Total) * 100
	}
	msg := wsMessage{
		RPS:           snap.RPS,
		Total:         snap.Total,
		Errors:        snap.Errors,
		ErrorPct:      errPct,
		MeanMs:        snap.MeanLatency.Milliseconds(),
		P50Ms:         snap.P50.Milliseconds(),
		P90Ms:         snap.P90.Milliseconds(),
		P95Ms:         snap.P95.Milliseconds(),
		P99Ms:         snap.P99.Milliseconds(),
		ActiveVUs:     snap.ActiveVUs,
		StageCurrent:  snap.StageCurrent,
		StageTotal:    snap.StageTotal,
		StagePct:      snap.StagePct,
		ElapsedS:      snap.Elapsed.Seconds(),
		State:         s.ctrl.State(),
		Result:        s.ctrl.Result(),
		ScenarioInfo:  s.ctrl.ScenarioInfo(),
		GuidedProfile: s.ctrl.ActiveGuidedProfile(),
	}
	if snap.Total > 0 {
		v := reporter.ReadingsFor(snap.P99, errPct, snap.RPS, snap.Total, snap.Errors, "")
		msg.Verdict = &v
	}
	if len(snap.StepMetrics) > 0 {
		msg.StepMetrics = toWSStepMetrics(snap.StepMetrics)
	}
	if len(snap.GroupMetrics) > 0 {
		msg.GroupMetrics = toWSGroupMetrics(snap.GroupMetrics)
	}
	probes, discResult, discCurrent, discSeq, discActive := s.ctrl.DiscoverProgress()
	if discActive {
		msg.DiscoverMode = true
		msg.DiscoverProbes = probes
		msg.DiscoverResult = discResult
		msg.DiscoverCurrent = discCurrent
		msg.DiscoverProbeSeq = discSeq
	}
	return msg
}

func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req DiscoverRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := s.ctrl.StartDiscover(req); err != nil {
		writeStartError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleDiscoverScenario 回最後一次探測的情境檔內容(伺服器不寫檔)。
// 沒探測過 → 404;被中斷、安全上限 0 等無法產生 → 409(訊息與 CLI 相同)。
func (s *Server) handleDiscoverScenario(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	file, err := s.ctrl.DiscoverScenario()
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, ErrNotFound) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeNoStoreJSON(w, file)
}

// handleHistory 列出最近紀錄(新的在前)。
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	list, err := s.ctrl.History()
	if err != nil {
		writeHistoryReadError(w, err)
		return
	}
	writeNoStoreJSON(w, list)
}

// handleHistoryReport 下載某筆紀錄的 HTML 報告;id 只用來比對紀錄清單,不拼路徑。
func (s *Server) handleHistoryReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// 先寫進 buffer:產生失敗時還能回乾淨的錯誤(同 handleReport)。
	var buf bytes.Buffer
	if err := s.ctrl.WriteHistoryReport(r.URL.Query().Get("id"), &buf); err != nil {
		if errors.Is(err, ErrNotFound) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		writeHistoryReadError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ramplio-report.html"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// historyReadErrorMsg 是讀紀錄失敗時回給瀏覽器的固定訊息;原始錯誤含本機路徑,只記在伺服器端。
const historyReadErrorMsg = "讀取紀錄失敗，詳細原因請看啟動 ramplio 的終端機"

func writeHistoryReadError(w http.ResponseWriter, err error) {
	fmt.Fprintf(os.Stderr, "warning: 讀取執行紀錄失敗: %v\n", err)
	http.Error(w, historyReadErrorMsg, http.StatusInternalServerError)
}

func writeNoStoreJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func toWSStepMetrics(steps []metrics.StepSummary) []StepMetric {
	out := make([]StepMetric, len(steps))
	for i, s := range steps {
		errPct := 0.0
		if s.Total > 0 {
			errPct = float64(s.Errors) / float64(s.Total) * 100
		}
		out[i] = StepMetric{
			Name:   s.Name,
			Total:  s.Total,
			P50Ms:  s.P50.Milliseconds(),
			P90Ms:  s.P90.Milliseconds(),
			P95Ms:  s.P95.Milliseconds(),
			P99Ms:  s.P99.Milliseconds(),
			ErrPct: errPct,
		}
	}
	return out
}

func toWSGroupMetrics(groups []metrics.GroupSummary) []GroupMetric {
	out := make([]GroupMetric, len(groups))
	for i, g := range groups {
		errPct := 0.0
		if g.Total > 0 {
			errPct = float64(g.Errors) / float64(g.Total) * 100
		}
		out[i] = GroupMetric{
			Name:   g.Name,
			Total:  g.Total,
			P50Ms:  g.P50.Milliseconds(),
			P95Ms:  g.P95.Milliseconds(),
			P99Ms:  g.P99.Milliseconds(),
			ErrPct: errPct,
		}
	}
	return out
}

// DefaultHost 是 dashboard 預設綁定的位址:只有本機連得到。
const DefaultHost = "127.0.0.1"

// isLoopbackHost 判斷綁定位址是否只接受本機連線。
// "localhost" 照名稱視為本機;其他主機名稱無法在這裡確定解析結果,一律當作對外。
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// CheckBind 在非 loopback 綁定又沒設 token 時拒絕啟動(fail-closed,
// 與 --allow-write 同一原則):同網段的任何人都能叫這台機器去壓測任意目標。
// host 為空視為 DefaultHost。
func CheckBind(host, token string) error {
	if host == "" || isLoopbackHost(host) || token != "" {
		return nil
	}
	return fmt.Errorf("dashboard 綁定 %s 會讓其他機器連得到,必須加 --dashboard-token 才能啟動"+
		"(只在本機用就不要設 --dashboard-host)", host)
}

// isStateChanging 是會改變伺服器狀態的方法;這些方法在沒設 token 時必須帶同源 Origin。
func isStateChanging(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// sameOrigin 是 /ws 與所有改狀態 /api/* 共用的同源守門:
//   - Sec-Fetch-Site 由瀏覽器填寫、網頁改不了:存在且不是 same-origin/none → 拒絕;
//   - Origin 存在且 host 不等於 r.Host → 拒絕(含 "null");
//   - 沒設 token 時,改狀態的請求必須帶同源 Origin(沒有其他憑據可信)。
func (s *Server) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
		return true
	}
	return s.token != "" || !isStateChanging(r.Method)
}

// guardOrigin 把 sameOrigin 套在 HTTP 路由上;不碰各 API 原本的 Content-Type 契約。
func (s *Server) guardOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isStateChanging(r.Method) && !s.sameOrigin(r) {
			http.Error(w, "forbidden: cross-origin request", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// requestHostName 取出 Host header 的主機部分:去 port(沒有 port 就用原字串)、
// 去 IPv6 的 []、去尾端的 '.'(FQDN 寫法 "localhost." 與 "localhost" 等價)。
func requestHostName(hostport string) string {
	h := hostport
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		h = host
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	return strings.TrimSuffix(h, ".")
}

// hostAllowed 擋 DNS rebinding:攻擊者網域解析到 127.0.0.1 時,瀏覽器送出的
// Host 與 Origin 都是攻擊者網域、Sec-Fetch-Site 也是 same-origin,同源守門擋不住。
// loopback 綁定時只接受本機名稱(localhost 或 loopback IP)。非 loopback 綁定
// 必定有 token(CheckBind),使用者會用區網 IP 或主機名稱連進來,不做白名單。
func (s *Server) hostAllowed(r *http.Request) bool {
	if !isLoopbackHost(s.host) {
		return true
	}
	return isLoopbackHost(requestHostName(r.Host))
}

// guardHost 把 hostAllowed 套在所有路由上(/、/ws、全部 /api/* 含 GET)。
func (s *Server) guardHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r) {
			http.Error(w, "forbidden: unexpected Host header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
