package main

// dashController 的紀錄面:探測結果轉情境檔、最近紀錄清單與歷史報告。

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/history"
	"github.com/machiko/ramplio/v3/internal/reporter"
)

const (
	// dashScenarioFilename 是下載情境檔的預設檔名,與 CLI 說明裡的重跑指令一致。
	dashScenarioFilename = "scenario.yaml"
	// historyListLimit 是首頁「最近紀錄」最多列出的筆數。
	historyListLimit = 10
)

// DiscoverScenario 用 CLI --save-scenario 的同一段程式產生情境檔內容,不寫檔。
func (c *dashController) DiscoverScenario() (dashboard.DiscoverScenarioFile, error) {
	c.mu.RLock()
	last := c.lastDiscover
	c.mu.RUnlock()
	if last == nil {
		return dashboard.DiscoverScenarioFile{}, fmt.Errorf("%w:還沒有完成的探測,請先跑一次探測", dashboard.ErrNotFound)
	}
	data, notes, err := scenarioFromProbe(last.interrupted, last.req, last.safeLimit, last.tolerance)
	if err != nil {
		return dashboard.DiscoverScenarioFile{}, err
	}
	envNames := notes.EnvNames
	if envNames == nil {
		envNames = []string{}
	}
	return dashboard.DiscoverScenarioFile{
		Filename:     dashScenarioFilename,
		YAML:         string(data),
		SafeLimit:    notes.SafeLimit,
		Ramp:         notes.Ramp,
		Hold:         notes.Hold,
		P99Ms:        notes.P99Ms,
		ErrorRatePct: notes.ErrorRatePct,
		EnvNames:     envNames,
		PathWarning:  notes.PathWarning,
		BodyWarning:  notes.BodyWarning,
	}, nil
}

// History 列出紀錄目錄(與 CLI 共用)最新的 historyListLimit 筆,新的在前。
// 無效的紀錄檔由 history.List 跳過,不影響其他筆。
func (c *dashController) History() (dashboard.HistoryList, error) {
	c.mu.RLock()
	dir := c.recordDir
	c.mu.RUnlock()
	if dir == "" {
		return dashboard.HistoryList{Disabled: true, Runs: []dashboard.HistoryRun{}}, nil
	}
	entries, _, err := history.List(dir)
	if err != nil {
		return dashboard.HistoryList{}, err
	}
	entries = entries[:min(len(entries), historyListLimit)]
	runs := make([]dashboard.HistoryRun, 0, len(entries))
	for _, e := range entries {
		runs = append(runs, historyRunOf(e))
	}
	return dashboard.HistoryList{Runs: runs}, nil
}

// historyRunOf 摘要一筆紀錄。Target 是存檔時就遮罩過的 Scenario;
// 不帶 TargetKey(含請求指紋)。
func historyRunOf(e history.Entry) dashboard.HistoryRun {
	rec := e.Record
	run := dashboard.HistoryRun{
		ID:        filepath.Base(e.Path),
		CreatedAt: rec.CreatedAt,
		Kind:      string(rec.Kind),
		Target:    rec.Scenario,
		HasReport: rec.Report != nil,
	}
	if m := rec.Metrics; m != nil {
		p95, rps, errPct := m.P95Ms, m.ThroughputRPS, m.ErrorRatePct
		run.P95Ms, run.RPS, run.ErrorRatePct = &p95, &rps, &errPct
	}
	if d := rec.Discover; d != nil {
		safe := d.SafeLimitRPS
		run.SafeLimit = &safe
	}
	return run
}

// WriteHistoryReport 只在 history.List 列出的紀錄裡比對 basename,不用 id 拼路徑,
// 所以 ../、絕對路徑或 runs/ 以外的檔案一律找不到。
func (c *dashController) WriteHistoryReport(id string, w io.Writer) error {
	c.mu.RLock()
	dir := c.recordDir
	c.mu.RUnlock()
	if dir != "" {
		entries, _, err := history.List(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if filepath.Base(e.Path) == id && e.Record.Report != nil {
				return reporter.WriteHTMLFromReport(w, *e.Record.Report)
			}
		}
	}
	return fmt.Errorf("%w:沒有這筆紀錄,或它是探測紀錄(沒有報告)", dashboard.ErrNotFound)
}
