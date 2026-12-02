package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/machiko/ramplio/v3/internal/baseline"
	"github.com/machiko/ramplio/v3/internal/curlparse"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/engine"
	"github.com/machiko/ramplio/v3/internal/history"
	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/observe"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/machiko/ramplio/v3/internal/reporter"
	"github.com/machiko/ramplio/v3/internal/scenarios"
)

// dashController implements dashboard.Controller, managing the load test lifecycle
// for tests triggered from the web UI or pre-started from CLI flags.
//
// 職責界線(td-2 收斂):internal/dashboard 只負責傳輸(HTTP/WS/JSON 契約)
// 與快照型別;engine 編排一律在 cmd 層的 dashController。本型別依職責拆檔:
//   - dashcontrol.go           run 生命週期(Start/Stop/runLoop/快照)
//   - dashcontrol_scenario.go  場景載入(轉換與 CLI 單一來源)
//   - dashcontrol_baseline.go  基準比較的保存與查詢
//   - dashcontrol_discover.go  容量探測生命週期
//   - dashcontrol_history.go   探測轉情境檔、最近紀錄與歷史報告
type dashController struct {
	mu                   sync.RWMutex
	state                dashboard.State
	result               *dashboard.RunResult
	cancel               context.CancelFunc
	snapCache            reporter.LiveSnapshot
	httpCfg              protocols.HTTPConfig
	scenarioMeta         *dashboard.ScenarioMeta
	pendingSteps         []engine.RampStep
	pendingSetupSteps    []engine.RampStep
	pendingTeardownSteps []engine.RampStep
	pendingStages        []scenarios.Stage
	pendingVars          map[string]string
	pendingDataRows      []map[string]string
	pendingDataMode      string
	lastProfile          *dashboard.GuidedProfile // non-nil while a guided test is running
	lastSummary          metrics.Summary
	lastSummarySet       bool

	// observeSrc 來自伺服器啟動時的 --observe(nil = 未啟用);
	// obsRampDur/obsHoldDur 是本次 run 的觀測窗口,holdDur=0 表示不適用(非 rate 模式)。
	observeSrc observe.TraceSource
	obsRampDur time.Duration
	obsHoldDur time.Duration

	// pendingBaseline 是 GUI 上傳的待比較基準(nil = 未載入);run 結束後
	// 保留,使用者可連跑多次與同一基準比較。runIdent 是本次 run 的場景識別,
	// 供 FromSummary 填 Scenario(與 CLI 規則對齊:場景名,否則 URL)。
	pendingBaseline *baseline.Baseline
	runIdent        string

	// recordDir 是自動留存的目錄(空字串 = 不留存,對應 --no-history 與測試預設);
	// historyKey 是本次 run 的同目標 key,只有 URL 快速測試與 discover 才有
	// (與 CLI 共用 runTargetKey/discoverTargetKey),guided/情境為空 = 不留存。
	recordDir  string
	historyKey string

	discoverActive     bool
	discoverProbes     []dashboard.DiscoverProbeSnap
	discoverResult     *dashboard.DiscoverResultSnap
	discoverCurrentRPS int
	discoverProbeStart time.Time
	discoverProbeDur   time.Duration
	discoverTolerance  time.Duration
	discoverProbeSeq   []int
	// lastDiscover 是最後一次結束的探測(轉情境檔用);新的探測開始時清掉。
	lastDiscover *discoverOutcome
}

func newDashController(httpCfg protocols.HTTPConfig, observeSrc observe.TraceSource) *dashController {
	return &dashController{
		state:      dashboard.StateIdle,
		httpCfg:    httpCfg,
		observeSrc: observeSrc,
	}
}

// ActiveGuidedProfile 回傳進行中 guided 測試的 profile 副本,網址已遮罩:
// 它會透過 /ws 廣播給每個連線的瀏覽器,不能帶出 ?token= 之類的憑證。
// 實際壓測仍用 c.lastProfile 的原網址。
func (c *dashController) ActiveGuidedProfile() *dashboard.GuidedProfile {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.lastProfile == nil {
		return nil
	}
	p := *c.lastProfile
	p.URL = maskURLForDisplay(p.URL)
	return &p
}

func (c *dashController) Snapshot() reporter.LiveSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snapCache
}

func (c *dashController) State() dashboard.State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

func (c *dashController) Result() *dashboard.RunResult {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.result
}

func (c *dashController) Stop() {
	c.mu.RLock()
	cancel := c.cancel
	c.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
}

// Start launches a new load test in the background. Allowed from idle or done state.
// If a scenario was pre-loaded via setScenario(), it runs in scenario mode (the
// request body from the browser is ignored). Otherwise it uses URL mode.
func (c *dashController) Start(req dashboard.RunRequest) error {
	// Guided wizard mode takes priority when a profile is attached.
	if req.Profile != nil {
		return c.startGuided(req.Profile, req.AllowWrite)
	}

	// Read scenario mode flag without holding write lock so validateRunRequest
	// (which is pure computation) can run outside the critical section.
	c.mu.RLock()
	isScenario := c.scenarioMeta != nil
	c.mu.RUnlock()

	// URL 模式的方法正規化一次(空白 + 有 body = POST,與 CLI 相同),
	// 寫入守門、送出的請求與歷史 key 都用同一個值。
	method := resolveDashMethod(req.Method, req.Body)
	if !isScenario {
		if err := validateRunRequest(req); err != nil {
			return err
		}
		if err := validateHeaders(req.Headers); err != nil {
			return err
		}
		if err := checkWriteAllowed(method, req.Headers, req.AllowWrite); err != nil {
			return err
		}
	}

	c.mu.Lock()
	if c.state == dashboard.StateRunning {
		c.mu.Unlock()
		return fmt.Errorf("a test is already running; stop it first")
	}

	var (
		col  *metrics.Collector
		ramp *engine.RampEngine
	)

	// 每次 run 重置觀測窗口;僅 rate 分支會重新設定(其他模式不適用)
	c.obsRampDur, c.obsHoldDur = 0, 0
	// 場景識別與 CLI 規則對齊:URL 模式用 URL;scenario 分支下面覆蓋為場景名
	c.runIdent = req.URL
	// 自動歷史只給 URL 快速測試;scenario 分支下面清空
	c.historyKey = dashRunTargetKey(req, method)
	// URL 模式每個請求都帶的 header/body(副本,不與呼叫端共用 map)
	urlReq := protocols.Request{
		Method:  method,
		URL:     req.URL,
		Headers: curlparse.MergeHeaders(nil, req.Headers),
		Body:    bodyBytes(req.Body),
	}

	switch {
	case c.scenarioMeta != nil:
		c.runIdent = c.scenarioMeta.Name
		c.historyKey = ""
		stages := c.pendingStages
		maxVUs := c.scenarioMeta.MaxVUs

		if req.OverrideVUs > 0 || req.OverrideDuration != "" {
			vus := req.OverrideVUs
			if vus <= 0 {
				vus = maxVUs
			}
			if vus <= 0 {
				vus = 1
			}
			var totalDur time.Duration
			if req.OverrideDuration != "" {
				totalDur, _ = time.ParseDuration(req.OverrideDuration)
			}
			if totalDur <= 0 {
				for _, s := range c.pendingStages {
					totalDur += s.Duration
				}
			}
			stages = buildOverrideStages(vus, totalDur)
		}

		col = metrics.NewCollector(engine.CollectorCapacity(stages))
		ramp = engine.NewRamp(engine.RampConfig{
			Stages:        stages,
			Steps:         c.pendingSteps,
			SetupSteps:    c.pendingSetupSteps,
			TeardownSteps: c.pendingTeardownSteps,
			Vars:          c.pendingVars,
			DataRows:      c.pendingDataRows,
			DataMode:      c.pendingDataMode,
			Executor:      protocols.NewHTTPExecutor(c.httpCfg),
			WSExecutor:    protocols.NewWSExecutor(),
		}, col)
	case req.RPS > 0:
		dur, _ := time.ParseDuration(req.Duration) // validated above
		// 觀測窗口只在 rate 模式有意義(負載輪廓提供基準/臨界窗)
		c.obsRampDur, c.obsHoldDur = rateProfile(dur)
		// 與 CLI 共用 rateStages:此處曾自行實作窗口數學且缺負值鉗制,
		// 短 duration 會把負時長 stage 送進 engine。
		stgs := rateStages(req.RPS, dur)
		steps := []engine.RampStep{{Request: urlReq}}
		col = metrics.NewCollector(engine.CollectorCapacity(stgs))
		ramp = engine.NewRamp(engine.RampConfig{
			Stages:   stgs,
			Steps:    steps,
			Executor: protocols.NewHTTPExecutor(c.httpCfg),
		}, col)
	default:
		vus := req.VUs
		if vus <= 0 {
			vus = 1
		}
		dur, _ := time.ParseDuration(req.Duration) // validated above
		// Three equal stages: ramp-up → hold → ramp-down
		stageDur := dur / 3
		if stageDur < time.Second {
			stageDur = time.Second
		}
		stgs := []scenarios.Stage{
			{Duration: stageDur, Target: vus},
			{Duration: stageDur, Target: vus},
			{Duration: stageDur, Target: 0},
		}
		steps := []engine.RampStep{{Request: urlReq}}
		col = metrics.NewCollector(vus)
		ramp = engine.NewRamp(engine.RampConfig{
			Stages:   stgs,
			Steps:    steps,
			Executor: protocols.NewHTTPExecutor(c.httpCfg),
		}, col)
	}

	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.state = dashboard.StateRunning
	c.result = nil
	c.snapCache = reporter.LiveSnapshot{}
	c.discoverActive = false
	c.discoverProbes = nil
	c.discoverResult = nil
	c.discoverTolerance = 0
	startedAt := time.Now()
	c.mu.Unlock()

	go c.runLoop(ctx, col, ramp, startedAt)
	return nil
}

// startGuided launches a test translated from a PM-facing GuidedProfile.
// 寫入守門與快速測試相同,以實際要送的方法判定(空白時依情境種類,
// checkout-like 預設 POST);沒有 allowWrite 就在取鎖、送出任何請求之前拒絕。
func (c *dashController) startGuided(p *dashboard.GuidedProfile, allowWrite bool) error {
	if p.URL == "" {
		return invalidf("url is required")
	}

	method := strings.ToUpper(strings.TrimSpace(p.Method))
	if method == "" {
		method = dashboard.GuidedMethod(p.ScenarioKind)
	}
	if err := checkWriteAllowed(method, nil, allowWrite); err != nil {
		return err
	}
	plan := dashboard.TranslateProfile(*p)
	steps := []engine.RampStep{{
		Request: protocols.Request{Method: method, URL: p.URL},
	}}

	c.mu.Lock()
	if c.state == dashboard.StateRunning {
		c.mu.Unlock()
		return fmt.Errorf("a test is already running; stop it first")
	}

	// guided 一律不觀測:窗口若殘留上一輪 rate run 的值,
	// 會對本輪誤觸發觀測且窗口與 guided 的 stage 配置毫無對應。
	c.obsRampDur, c.obsHoldDur = 0, 0
	c.runIdent = p.URL
	c.historyKey = ""

	col := metrics.NewCollector(plan.MaxVUs)
	ramp := engine.NewRamp(engine.RampConfig{
		Stages:   plan.Stages,
		Steps:    steps,
		Executor: protocols.NewHTTPExecutor(c.httpCfg),
	}, col)

	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.state = dashboard.StateRunning
	c.result = nil
	c.snapCache = reporter.LiveSnapshot{}
	c.lastProfile = p
	c.discoverActive = false
	c.discoverProbes = nil
	c.discoverResult = nil
	c.discoverTolerance = 0
	startedAt := time.Now()
	c.mu.Unlock()

	go c.runLoop(ctx, col, ramp, startedAt)
	return nil
}

// dashRunTargetKey 是 GUI URL 快速測試的同目標 key,直接用 CLI 的 runTargetKey,
// 讓 CLI 與 GUI 的紀錄互通。method 是 resolveDashMethod 正規化後的值;
// header/body 只以指紋進 key(不同帳號不會被當成同一目標);
// VU 數空白時與 Start 一樣視為 1。
func dashRunTargetKey(req dashboard.RunRequest, method string) string {
	vus := req.VUs
	if vus <= 0 {
		vus = 1
	}
	return runTargetKey(runLoad{
		Method: method, URL: req.URL, VUs: vus, RPS: req.RPS,
		Duration: req.Duration, Headers: req.Headers, Body: req.Body,
	})
}

// bodyBytes 把 GUI 的 body 字串轉成請求 body;空字串 = 不帶 body。
func bodyBytes(body string) []byte {
	if body == "" {
		return nil
	}
	return []byte(body)
}

// autoCompare 把 rec 存進 dir,並跟同目標的上一筆比較(與 CLI 同一套 saveAndCompare)。
// 沒有上一筆或比較失敗時回 nil(失敗只警告):留存與比較是補充,不影響結果。
func autoCompare(dir string, rec history.Record) *dashboard.CompareSnap {
	rec.GitCommit = currentGitCommit()
	prev, cmp, ok := saveAndCompare(os.Stdout, os.Stderr, dir, rec)
	if !ok {
		return nil
	}
	snap := dashboard.CompareSnapFrom(cmp, prev.Record.Baseline)
	snap.AutoPrevious = true
	return &snap
}

// compareWithUploaded 跟 GUI 上傳的基準比較;失敗只警告不掛卡片
// (比較是結果的補充,不可污染主流程,比照 observe/sink 慣例)。
func compareWithUploaded(before baseline.Baseline, after baseline.Baseline) *dashboard.CompareSnap {
	cmp, err := baseline.Compare(before, after, baseline.DefaultTolerance())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: 基準比較失敗:%v,結果頁略過比較卡片\n", err)
		return nil
	}
	snap := dashboard.CompareSnapFrom(cmp, before)
	return &snap
}

// validateRunRequest 的錯誤都包住 ErrInvalidRequest(handler 對應 400)。
func validateRunRequest(req dashboard.RunRequest) error {
	if req.URL == "" {
		return invalidf("url is required")
	}
	if urlErr := checkHTTPURL(req.URL); urlErr != nil {
		return invalidf("網址無法使用:%v", urlErr)
	}
	if req.RPS > 0 && req.VUs > 1 {
		return invalidf("vus and rps are mutually exclusive")
	}
	if req.RPS < 0 || req.RPS > 100000 {
		return invalidf("rps must be between 1 and 100000")
	}
	if req.VUs < 0 || req.VUs > 5000 {
		return invalidf("vus must be between 1 and 5000")
	}
	dur, err := time.ParseDuration(req.Duration)
	if err != nil || dur <= 0 {
		return invalidf("invalid duration %q: use a positive value like 30s or 2m", req.Duration)
	}
	return nil
}

func (c *dashController) runLoop(
	ctx context.Context,
	col *metrics.Collector,
	ramp *engine.RampEngine,
	startedAt time.Time,
) {
	sumCh := make(chan metrics.Summary, 1)
	go func() { sumCh <- ramp.Run(ctx) }()

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			c.refreshSnap(col, ramp, startedAt)
		case sum := <-sumCh:
			c.refreshSnap(col, ramp, startedAt)

			// 觀測(網路 I/O,秒級)必須在取鎖前完成,不可鎖內拉 trace。
			// ctx 已取消 = 使用者主動 Stop:窗口是照原計畫時長推導的,
			// 提前中止後與實際負載不符,觀測數字不可信,直接跳過——
			// 也避免 Stop 後還卡最長 30 秒(兩窗各 15s 逾時)才進 done。
			var obsSnap *dashboard.ObserveSnap
			c.mu.RLock()
			obsSrc, obsRamp, obsHold := c.observeSrc, c.obsRampDur, c.obsHoldDur
			recordDir, histKey, ident := c.recordDir, c.historyKey, c.runIdent
			c.mu.RUnlock()
			if obsSrc != nil && obsHold > 0 && ctx.Err() == nil {
				if analysis, truncated, obsErr := fetchAndAnalyze(obsSrc, startedAt, obsRamp, obsHold); obsErr == nil {
					snap := dashboard.ObserveSnapFrom(analysis, truncated)
					obsSnap = &snap
				} else {
					fmt.Fprintf(os.Stderr, "warning: %v,結果頁略過觀測卡片\n", obsErr)
				}
			}

			// 自動留存(檔案 I/O)同樣在鎖外做;中斷的 run 不完整,不存(與 CLI 相同)。
			var autoCmp *dashboard.CompareSnap
			if recordDir != "" && histKey != "" && ctx.Err() == nil {
				rep := reporter.SummaryToReport(sum)
				autoCmp = autoCompare(recordDir, history.Record{
					Baseline:  baseline.FromSummary(sum, maskURLForDisplay(ident)),
					Kind:      history.KindRun,
					TargetKey: histKey,
					Report:    &rep,
				})
			}

			c.mu.Lock()
			c.state = dashboard.StateDone
			errPct := 0.0
			if sum.Total > 0 {
				errPct = float64(sum.Errors) / float64(sum.Total) * 100
			}
			result := &dashboard.RunResult{
				Total:    sum.Total,
				Errors:   sum.Errors,
				P50Ms:    sum.P50.Milliseconds(),
				P90Ms:    sum.P90.Milliseconds(),
				P95Ms:    sum.P95.Milliseconds(),
				P99Ms:    sum.P99.Milliseconds(),
				ErrorPct: errPct,
				MeanMs:   sum.MeanLatency().Milliseconds(),
				RPS:      sum.RPS(),
				WallSec:  sum.WallTime.Seconds(),
				Verdict:  reporter.Interpret(sum),
			}
			// rate 模式透傳使用者實感延遲,前端據此標示 headline 為
			// 「伺服器處理」並另列實感值(與 TTFT 卡同基準,不衝突)。
			if sum.HasCorrected {
				result.CorrectedP50Ms = sum.CorrectedP50.Milliseconds()
				result.CorrectedP99Ms = sum.CorrectedP99.Milliseconds()
			}
			if c.lastProfile != nil {
				verdict := dashboard.InterpretResult(*c.lastProfile, *result)
				result.GuidedVerdict = &verdict
				c.lastProfile = nil
			}
			result.Observe = obsSnap
			// 串流量測快照(非串流場景為 nil,卡片缺席)。
			result.TTFT = dashboard.TTFTSnapFrom(sum)
			// 有上傳基準時以它為準(純計算,鎖內安全);否則用自動跟上一次比的結果。
			if c.pendingBaseline != nil {
				result.Compare = compareWithUploaded(*c.pendingBaseline, baseline.FromSummary(sum, c.runIdent))
			} else {
				result.Compare = autoCmp
			}
			c.result = result
			c.lastSummary = sum
			c.lastSummarySet = true
			c.mu.Unlock()
			return
		}
	}
}

// buildOverrideStages creates a simple 3-stage ramp-hold-ramp profile for
// scenario mode when the user overrides VUs or duration from the dashboard.
func buildOverrideStages(vus int, total time.Duration) []scenarios.Stage {
	ramp := total / 4
	if ramp < time.Second {
		ramp = time.Second
	}
	hold := total - 2*ramp
	if hold < time.Second {
		hold = time.Second
	}
	return []scenarios.Stage{
		{Duration: ramp, Target: vus},
		{Duration: hold, Target: vus},
		{Duration: ramp, Target: 0},
	}
}

func (c *dashController) WriteReport(w io.Writer) error {
	c.mu.RLock()
	sum := c.lastSummary
	set := c.lastSummarySet
	c.mu.RUnlock()
	if !set {
		return fmt.Errorf("no completed test run")
	}
	return reporter.WriteHTML(w, sum)
}

func (c *dashController) refreshSnap(col *metrics.Collector, ramp *engine.RampEngine, startedAt time.Time) {
	livSum := col.LiveSummary()
	p50, p90, p95, p99 := col.LivePercentiles()
	cur, total, pct := ramp.StageInfo()
	snap := reporter.LiveSnapshot{
		Total:        livSum.Total,
		Errors:       livSum.Errors,
		RPS:          livSum.RPS(),
		MeanLatency:  livSum.MeanLatency(),
		P50:          p50,
		P90:          p90,
		P95:          p95,
		P99:          p99,
		ActiveVUs:    ramp.ActiveVUs(),
		StageCurrent: cur,
		StageTotal:   total,
		StagePct:     pct,
		Elapsed:      time.Since(startedAt),
		StepMetrics:  col.LiveStepMetrics(),
		GroupMetrics: col.LiveGroupMetrics(),
	}
	c.mu.Lock()
	c.snapCache = snap
	c.mu.Unlock()
}
