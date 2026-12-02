package main

// dashController 的容量探測面:GUI 觸發的 discover 生命週期與進度回報。

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/machiko/ramplio/v3/internal/baseline"
	"github.com/machiko/ramplio/v3/internal/curlparse"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/discover"
	"github.com/machiko/ramplio/v3/internal/history"
	"github.com/machiko/ramplio/v3/internal/protocols"
)

// discoverOutcome 是一次結束的探測:請求(含憑證,只留在記憶體)、容忍度與結果條件,
// 供轉情境檔時用跟 CLI 相同的程式產生。
type discoverOutcome struct {
	req         protocols.Request
	tolerance   time.Duration
	safeLimit   int
	interrupted bool
}

func (c *dashController) StartDiscover(req dashboard.DiscoverRequest) error {
	if req.URL == "" {
		return invalidf("url is required")
	}
	if urlErr := checkHTTPURL(req.URL); urlErr != nil {
		return invalidf("網址無法使用:%v", urlErr)
	}
	if err := validateHeaders(req.Headers); err != nil {
		return err
	}
	tol := 2 * time.Second
	if req.Tolerance != "" {
		var err error
		tol, err = time.ParseDuration(req.Tolerance)
		if err != nil {
			return invalidf("invalid tolerance %q", req.Tolerance)
		}
		if tol < time.Millisecond {
			return invalidf("tolerance 至少需要 1ms，收到 %q", req.Tolerance)
		}
	}
	pd := 15 * time.Second
	if req.ProbeDuration != "" {
		var err error
		pd, err = time.ParseDuration(req.ProbeDuration)
		if err != nil {
			return invalidf("invalid probe_duration %q", req.ProbeDuration)
		}
	}
	maxRPS := req.MaxRPS
	if maxRPS <= 0 {
		maxRPS = 500
	}
	// 方法正規化與寫入守門在取鎖、送出任何請求之前(與 Start 同一套規則)。
	target := protocols.Request{
		Method:  resolveDashMethod(req.Method, req.Body),
		URL:     req.URL,
		Headers: curlparse.MergeHeaders(nil, req.Headers),
		Body:    bodyBytes(req.Body),
	}
	if err := checkWriteAllowed(target.Method, target.Headers, req.AllowWrite); err != nil {
		return err
	}

	c.mu.Lock()
	if c.state == dashboard.StateRunning {
		c.mu.Unlock()
		return fmt.Errorf("a test is already running; stop it first")
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.state = dashboard.StateRunning
	c.result = nil
	// 與 CLI discover 共用 key;header/body 只以指紋進 key。
	c.historyKey = discoverTargetKey(target, tol, maxRPS, pd)
	probeSeq := discover.ProbeSequence(maxRPS)
	c.discoverActive = true
	c.discoverProbes = nil
	c.discoverResult = nil
	c.discoverProbeSeq = probeSeq
	c.discoverProbeDur = pd
	c.discoverTolerance = tol
	c.lastDiscover = nil
	c.mu.Unlock()

	go c.runDiscover(ctx, target, tol, maxRPS, pd)
	return nil
}

func (c *dashController) runDiscover(ctx context.Context, target protocols.Request, tol time.Duration, maxRPS int, pd time.Duration) {
	cfg := discover.Config{
		URL:           target.URL,
		Method:        target.Method,
		Headers:       target.Headers,
		Body:          target.Body,
		Tolerance:     tol,
		MaxRPS:        maxRPS,
		ProbeDuration: pd,
		HTTPConfig:    c.httpCfg,
	}

	prober := discover.New(cfg)
	result := prober.Run(ctx,
		func(rps int) {
			c.mu.Lock()
			c.discoverCurrentRPS = rps
			c.discoverProbeStart = time.Now()
			c.mu.Unlock()
		},
		func(pr discover.ProbeResult) {
			status := "pass"
			switch pr.Status {
			case discover.ProbeWarn:
				status = "warn"
			case discover.ProbeFail:
				status = "fail"
			}
			snap := dashboard.DiscoverProbeSnap{
				RPS:        pr.RPS,
				P99Ms:      pr.P99.Milliseconds(),
				ErrorPct:   pr.ErrorRate,
				Status:     status,
				NoResponse: pr.Total == 0,
			}
			c.mu.Lock()
			c.discoverProbes = append(c.discoverProbes, snap)
			c.discoverCurrentRPS = 0
			c.mu.Unlock()
		},
	)

	interrupted := ctx.Err() != nil
	discResult := &dashboard.DiscoverResultSnap{
		SafeLimit:     result.SafeLimit,
		BreakingPoint: result.BreakingPoint,
		Exhausted:     result.Exhausted,
		ToleranceMs:   tol.Milliseconds(),
		Interrupted:   interrupted,
	}
	discResult.Compare = c.discoverCompare(ctx, target.URL, result)
	c.mu.Lock()
	c.state = dashboard.StateDone
	c.discoverResult = discResult
	c.lastDiscover = &discoverOutcome{req: target, tolerance: tol, safeLimit: result.SafeLimit, interrupted: interrupted}
	c.mu.Unlock()
}

func (c *dashController) DiscoverProgress() ([]dashboard.DiscoverProbeSnap, *dashboard.DiscoverResultSnap, *dashboard.DiscoverCurrentSnap, []int, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var cur *dashboard.DiscoverCurrentSnap
	if c.discoverCurrentRPS > 0 {
		cur = &dashboard.DiscoverCurrentSnap{
			RPS:             c.discoverCurrentRPS,
			ElapsedMs:       time.Since(c.discoverProbeStart).Milliseconds(),
			ProbeDurationMs: c.discoverProbeDur.Milliseconds(),
			ToleranceMs:     c.discoverTolerance.Milliseconds(),
		}
	}
	return slices.Clone(c.discoverProbes), c.discoverResult, cur, slices.Clone(c.discoverProbeSeq), c.discoverActive
}

// discoverCompare 留存這次探測並決定比較卡:有上傳基準時以它為準,
// 否則跟同目標的上一筆比。中斷的探測不完整,不存也不比(與 CLI 相同)。
func (c *dashController) discoverCompare(ctx context.Context, url string, result discover.DiscoverResult) *dashboard.CompareSnap {
	if ctx.Err() != nil {
		return nil
	}
	c.mu.RLock()
	recordDir, histKey := c.recordDir, c.historyKey
	var uploaded *baseline.Baseline
	if c.pendingBaseline != nil {
		b := *c.pendingBaseline
		uploaded = &b
	}
	c.mu.RUnlock()

	after := baseline.FromDiscover(result, maskURLForDisplay(url))
	var autoCmp *dashboard.CompareSnap
	if recordDir != "" && histKey != "" {
		autoCmp = autoCompare(recordDir, history.Record{Baseline: after, Kind: history.KindDiscover, TargetKey: histKey})
	}
	if uploaded != nil {
		return compareWithUploaded(*uploaded, after)
	}
	return autoCmp
}
