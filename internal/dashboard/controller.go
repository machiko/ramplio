// Package dashboard 只負責傳輸——HTTP/WS 端點、JSON 契約與 GUI 快照型別
// (*_snap.go 與 guided.go 的轉換皆屬呈現層)。engine 編排(啟動/停止/
// 觀測/比較的執行)一律在 cmd 層的 dashController,透過 Controller 介面
// 注入;本套件不得 import engine(td-2 職責界線)。
package dashboard

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/machiko/ramplio/v3/internal/reporter"
)

// State is the lifecycle state of a dashboard-controlled load test.
type State string

const (
	StateIdle    State = "idle"
	StateRunning State = "running"
	StateDone    State = "done"
)

// RunRequest describes a URL-based load test started from the web UI.
// Either VUs, RPS, or Profile must be set; the three modes are mutually exclusive.
// OverrideVUs and OverrideDuration are optional and apply only in scenario mode:
// they rebuild the stages while keeping the imported steps.
type RunRequest struct {
	URL              string         `json:"url"`
	Method           string         `json:"method"`
	VUs              int            `json:"vus"`
	RPS              int            `json:"rps"`
	Duration         string         `json:"duration"`
	Profile          *GuidedProfile `json:"profile,omitempty"`
	OverrideVUs      int            `json:"override_vus,omitempty"`
	OverrideDuration string         `json:"override_duration,omitempty"`
	// Headers/Body 隨每個請求送出(URL 模式);值可能是憑證,不得廣播或寫進紀錄。
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	// AllowWrite 是使用者勾選的寫入確認;寫入型請求(非 GET/HEAD/OPTIONS
	// 或帶方法覆寫 header)沒有它時,controller 必須拒絕且不送出任何請求。
	AllowWrite bool `json:"allow_write,omitempty"`
}

// ErrInvalidRequest 標記使用者輸入錯誤(驗證失敗、寫入守門、無法解析):
// handler 以 errors.Is 對應 400;其他錯誤(例如已在執行中)維持 409。
var ErrInvalidRequest = errors.New("輸入有誤")

// ErrNotFound 標記「要的東西不存在」(還沒探測過、沒有這筆紀錄或它沒有報告):
// handler 以 errors.Is 對應 404。
var ErrNotFound = errors.New("找不到")

// TargetPreview 是 /api/parse-target 的解析結果。URL 與 Headers 是原始值,
// 供前端帶入編輯(瀏覽器本來就持有這些值,端點受同源+token 保護);
// 畫面顯示一律用 DisplayURL 與遮罩過的 header。
type TargetPreview struct {
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	DisplayURL string            `json:"display_url"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       string            `json:"body,omitempty"`
	BodyBytes  int               `json:"body_bytes"`
	Warnings   []string          `json:"warnings,omitempty"`
	// IsWrite 是寫入判定(非 GET/HEAD/OPTIONS,或帶方法覆寫 header)。
	IsWrite bool `json:"is_write"`
	// Uncertain 表示 curl 有無法重現的部分;前端比照寫入要求勾選確認。
	Uncertain bool `json:"uncertain"`
}

// PreflightRequest 是 /api/preflight 的輸入:開跑前對目標送 1 個真實請求。
// Headers/Body 照實送出(值可能是憑證,不得出現在回應或紀錄);寫入型請求
// 沒有 AllowWrite 時 controller 必須拒絕且不送出任何請求。
type PreflightRequest struct {
	URL        string            `json:"url"`
	Method     string            `json:"method"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       string            `json:"body,omitempty"`
	AllowWrite bool              `json:"allow_write,omitempty"`
}

// 預檢結果分類(PreflightReport.Outcome)。
const (
	PreflightPass        = "pass"        // 收到 HTTP 回應(任何狀態碼)
	PreflightNoResponse  = "no_response" // 連得上但沒有回應(逾時/被重設),可以照跑
	PreflightUnreachable = "unreachable" // DNS/拒絕連線/TLS,連不上
)

// PreflightReport 是 /api/preflight 的回應。只放遮罩過的網址與量測數字,
// 不放 header 值、body 或原始錯誤字串(Go 的錯誤字串會帶出完整網址)。
type PreflightReport struct {
	Outcome    string `json:"outcome"`
	Method     string `json:"method"`
	DisplayURL string `json:"display_url"`
	StatusCode int    `json:"status_code,omitempty"`
	TotalMs    int64  `json:"total_ms"`
	DNSMs      int64  `json:"dns_ms"`
	ConnectMs  int64  `json:"connect_ms"`
	TLSMs      int64  `json:"tls_ms"`
	TTFBMs     int64  `json:"ttfb_ms"`
	// Reused 表示沿用既有連線(DNS/連線/TLS 為 0 是因為沒有發生)。
	Reused    bool   `json:"reused,omitempty"`
	ErrorKind string `json:"error_kind,omitempty"`
	TimeoutMs int64  `json:"timeout_ms"`
	// Title/Cause/Action 是連不上時的白話說明(與 CLI 同一份文案)。
	Title  string `json:"title,omitempty"`
	Cause  string `json:"cause,omitempty"`
	Action string `json:"action,omitempty"`
}

// RunResult holds aggregate metrics after a test completes.
type RunResult struct {
	Total    int64   `json:"total"`
	Errors   int64   `json:"errors"`
	P50Ms    int64   `json:"p50_ms"`
	P90Ms    int64   `json:"p90_ms"`
	P95Ms    int64   `json:"p95_ms"`
	P99Ms    int64   `json:"p99_ms"`
	ErrorPct float64 `json:"error_pct"`
	MeanMs   int64   `json:"mean_ms"`
	RPS      float64 `json:"rps"`
	WallSec  float64 `json:"wall_sec"`
	// CorrectedP50Ms/P99Ms 是 rate 模式的使用者實感延遲(CO 修正,含排隊
	// 等待);零值 = VU 模式不適用。前端據此把 headline 延遲標示為
	// 「伺服器處理」並另列實感值——與 TTFT 卡的「完整回應」同基準,
	// 否則同屏兩個 p99(原始 vs 實感)互相衝突。
	CorrectedP50Ms int64 `json:"corrected_p50_ms,omitempty"`
	CorrectedP99Ms int64 `json:"corrected_p99_ms,omitempty"`
	// Verdict is the shared plain-language reading (same source as the terminal,
	// JSON and HTML outputs) so the browser speaks identical wording to the CLI.
	Verdict       reporter.Interpretation `json:"verdict"`
	GuidedVerdict *GuidedVerdict          `json:"guided_verdict,omitempty"` // set when started via guided wizard
	// Observe 是 trace 瓶頸關聯結果(rate 模式 + 伺服器啟動時帶 --observe 才有)。
	Observe *ObserveSnap `json:"observe,omitempty"`
	// Compare 是與已上傳基準的容量回歸比較(有載入 baseline 才有)。
	Compare *CompareSnap `json:"compare,omitempty"`
	// TTFT 是串流回應量測(場景含 stream: sse 步驟才有)。
	TTFT *TTFTSnap `json:"ttft,omitempty"`
}

// ScenarioMeta holds display metadata for a YAML scenario loaded via --scenario flag.
type ScenarioMeta struct {
	Name          string   `json:"name"`
	StepNames     []string `json:"step_names"`
	MaxVUs        int      `json:"max_vus"`
	TotalSec      float64  `json:"total_sec"`
	StageCount    int      `json:"stage_count"`
	SetupCount    int      `json:"setup_count,omitempty"`
	TeardownCount int      `json:"teardown_count,omitempty"`
}

// DiscoverRequest describes a capacity discovery run started from the web UI.
type DiscoverRequest struct {
	URL           string            `json:"url"`
	Method        string            `json:"method,omitempty"` // 預設 GET(有 body 時 POST,與 CLI 相同)
	Headers       map[string]string `json:"headers,omitempty"`
	Body          string            `json:"body,omitempty"`
	AllowWrite    bool              `json:"allow_write,omitempty"`
	Tolerance     string            `json:"tolerance"`      // e.g. "2s", "500ms"; defaults to "2s"
	MaxRPS        int               `json:"max_rps"`        // default 500
	ProbeDuration string            `json:"probe_duration"` // e.g. "15s"; default "15s"
}

// DiscoverProbeSnap is a single probe result pushed over WebSocket.
type DiscoverProbeSnap struct {
	RPS        int     `json:"rps"`
	P99Ms      int64   `json:"p99_ms"`
	ErrorPct   float64 `json:"error_pct"`
	Status     string  `json:"status"` // "pass", "warn", "fail"
	NoResponse bool    `json:"no_response,omitempty"`
}

// DiscoverResultSnap is the final capacity report pushed over WebSocket.
type DiscoverResultSnap struct {
	SafeLimit     int  `json:"safe_limit"`
	BreakingPoint int  `json:"breaking_point"`
	Exhausted     bool `json:"exhausted"`
	// ToleranceMs 是這次探測實際使用的 p99 容忍門檻(ms),供結果頁拐點圖畫出
	// 警告(1x)與失敗(1.5x)門檻線,重新整理後仍與後端判定一致。
	ToleranceMs int64 `json:"tolerance_ms,omitempty"`
	// Interrupted 表示探測被中止,結果不完整(不能存成情境檔)。
	Interrupted bool `json:"interrupted,omitempty"`
	// Compare 是與上傳基準或同目標上一筆紀錄的比較(兩者都沒有時缺席)。
	Compare *CompareSnap `json:"compare,omitempty"`
}

// DiscoverScenarioFile 是 /api/discover/scenario 的回應:跟 CLI --save-scenario
// 逐字相同的情境檔內容與存檔說明。憑證已換成環境變數參照;只回變數名稱,
// 不回 header 值或原始網址。PathWarning/BodyWarning 不適用時是空字串。
type DiscoverScenarioFile struct {
	Filename     string   `json:"filename"`
	YAML         string   `json:"yaml"`
	SafeLimit    int      `json:"safe_limit"`
	Ramp         string   `json:"ramp"`
	Hold         string   `json:"hold"`
	P99Ms        int64    `json:"p99_ms"`
	ErrorRatePct float64  `json:"error_rate_pct"`
	EnvNames     []string `json:"env_names"`
	PathWarning  string   `json:"path_warning"`
	BodyWarning  string   `json:"body_warning"`
}

// HistoryList 是 /api/history 的回應。Disabled 表示這次啟動沒有開啟紀錄(--no-history)。
type HistoryList struct {
	Disabled bool         `json:"disabled"`
	Runs     []HistoryRun `json:"runs"`
}

// HistoryRun 是一筆紀錄的摘要。ID 是紀錄檔的 basename;Target 是存檔時就遮罩過的目標。
// 快速測試有 P95Ms/RPS/ErrorRatePct,探測有 SafeLimit;不適用的欄位缺席。
type HistoryRun struct {
	ID           string    `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	Kind         string    `json:"kind"`
	Target       string    `json:"target"`
	P95Ms        *float64  `json:"p95_ms,omitempty"`
	RPS          *float64  `json:"rps,omitempty"`
	ErrorRatePct *float64  `json:"error_rate_pct,omitempty"`
	SafeLimit    *int      `json:"safe_limit,omitempty"`
	HasReport    bool      `json:"has_report"`
}

// DiscoverCurrentSnap describes the probe currently in progress.
type DiscoverCurrentSnap struct {
	RPS             int   `json:"rps"`
	ElapsedMs       int64 `json:"elapsed_ms"`
	ProbeDurationMs int64 `json:"probe_duration_ms"`
	ToleranceMs     int64 `json:"tolerance_ms,omitempty"`
}

// Controller extends LiveProvider with start/stop lifecycle control for the web dashboard.
type Controller interface {
	reporter.LiveProvider
	// Start launches a new load test in the background. Returns an error if a test
	// is already running or if the RunRequest is invalid.
	Start(req RunRequest) error
	// Stop cancels the currently running test, if any.
	Stop()
	// State returns the current lifecycle state.
	State() State
	// Result returns the final RunResult after a test completes, or nil if not done.
	Result() *RunResult
	// ScenarioInfo returns metadata about the loaded YAML scenario, or nil in URL mode.
	ScenarioInfo() *ScenarioMeta
	// LoadScenario parses raw YAML content and loads it as the active scenario.
	// scenarioDir is used to resolve relative paths (e.g. vars_from file); pass "" for cwd.
	// Returns an error if the YAML is invalid or a test is already running.
	LoadScenario(yaml []byte, scenarioDir string) error
	// LoadScenarioWithData loads a scenario whose companion data comes from an
	// in-memory CSV string rather than a disk file, so a generated scenario can be
	// run directly from the browser without the data file ever touching disk.
	// An empty dataCSV means the scenario has no data-driven parameters.
	// Returns an error if the YAML or CSV is invalid or a test is already running.
	LoadScenarioWithData(yaml []byte, dataCSV string) error
	// ActiveGuidedProfile returns the GuidedProfile for the currently running guided test,
	// or nil when the test was not started via the wizard.
	ActiveGuidedProfile() *GuidedProfile
	// WriteReport generates an HTML report for the last completed test and writes it to w.
	// Returns an error if no test has completed yet.
	WriteReport(w io.Writer) error
	// LoadBaseline parses uploaded baseline JSON and holds it for post-run comparison.
	// Returns a summary of the loaded baseline, or an error if the data is invalid.
	LoadBaseline(raw []byte) (BaselineInfo, error)
	// ClearBaseline removes the held baseline; subsequent runs are not compared.
	ClearBaseline()
	// BaselineMeta returns the held baseline's summary, or nil when none is loaded.
	BaselineMeta() *BaselineInfo
	// StartDiscover launches a capacity discovery probe in the background.
	// Returns an error if a test is already running or if req is invalid.
	StartDiscover(req DiscoverRequest) error
	// ParseTarget 把首頁貼上的網址或 curl 解析成預覽;無法解析時回包住
	// ErrInvalidRequest 的錯誤(訊息是給使用者看的中文,不含 header 值)。
	ParseTarget(input string) (TargetPreview, error)
	// Preflight 對目標送 1 個真實請求並回傳結構化結果;不動執行狀態,壓測
	// 進行中也能呼叫。ctx 取消(瀏覽器斷線)時提前結束;逾時上限由實作從 ctx
	// 衍生。輸入錯誤或寫入守門回包住 ErrInvalidRequest 的錯誤。
	Preflight(ctx context.Context, req PreflightRequest) (PreflightReport, error)
	// DiscoverProgress returns accumulated probe results, the final result (non-nil when done),
	// the currently running probe (non-nil while a probe is in progress), the planned probe
	// sequence, and whether the controller is currently in discover mode.
	// DiscoverScenario 把最後一次完成的探測轉成情境檔內容(不寫檔)。沒探測過回包住
	// ErrNotFound 的錯誤;被中斷或安全上限為 0 等無法產生時回其他錯誤(訊息與 CLI 相同)。
	DiscoverScenario() (DiscoverScenarioFile, error)
	// History 列出紀錄目錄裡最新的幾筆(新的在前),無效的紀錄檔跳過。
	History() (HistoryList, error)
	// WriteHistoryReport 把 id(紀錄檔 basename)那筆的 HTML 報告寫到 w。只找
	// history.List 列得出來的紀錄,不用 id 拼路徑;找不到或沒有報告回包住 ErrNotFound 的錯誤。
	WriteHistoryReport(id string, w io.Writer) error
	DiscoverProgress() (probes []DiscoverProbeSnap, result *DiscoverResultSnap, current *DiscoverCurrentSnap, probeSeq []int, active bool)
}
