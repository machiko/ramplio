package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/baseline"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/discover"
	"github.com/machiko/ramplio/v3/internal/history"
	"github.com/machiko/ramplio/v3/internal/protocols"
)

const dashHistoryWait = 30 * time.Second

func okTarget(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func listRecords(t *testing.T, dir string) []history.Entry {
	t.Helper()
	entries, skipped, err := history.List(dir)
	if err != nil || len(skipped) > 0 {
		t.Fatalf("history.List: err=%v skipped=%v", err, skipped)
	}
	return entries
}

// saveRecord 模擬 CLI 先跑過一次、留下同目標的紀錄。
func saveRecord(t *testing.T, dir string, rec history.Record) {
	t.Helper()
	if _, err := history.Save(dir, rec, history.DefaultKeep); err != nil {
		t.Fatalf("history.Save: %v", err)
	}
}

func cliRunRecord(t *testing.T, scenario string, key string) history.Record {
	t.Helper()
	b, err := baseline.Parse([]byte(validBaselineJSON))
	if err != nil {
		t.Fatalf("baseline.Parse: %v", err)
	}
	b.Scenario = scenario
	return history.Record{Baseline: b, Kind: history.KindRun, TargetKey: key}
}

// 驗收 7:CLI `run --url X --vus 5 -d 3s` 留下的紀錄,GUI 用相同參數再跑 →
// 結果自動附「跟上一次比」。key 與 CLI 共用 runTargetKey(方法預設 GET、沒 header/body)。
func TestDashboardHistory_CLIRecordEnablesAutoCompare(t *testing.T) {
	target := okTarget(t)
	dir := t.TempDir()
	cliKey := runTargetKey(runLoad{Method: "GET", URL: target.URL, VUs: 5, Duration: "3s", Headers: parseHeaders(nil)})
	saveRecord(t, dir, cliRunRecord(t, "cli-previous", cliKey))

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	// GUI 沒選方法時送空字串,必須正規化成跟 CLI 一樣的 GET
	if err := c.Start(dashboard.RunRequest{URL: target.URL, VUs: 5, Duration: "3s"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)

	res := c.Result()
	if res == nil || res.Compare == nil {
		t.Fatalf("同目標有上一筆紀錄時應自動比較: %+v", res)
	}
	if !res.Compare.AutoPrevious {
		t.Error("自動比較應標記 AutoPrevious,前端據此顯示「跟上一次比」")
	}
	if res.Compare.BaselineScenario != "cli-previous" {
		t.Errorf("應跟 CLI 留下的上一筆比,得到 %q", res.Compare.BaselineScenario)
	}
	entries := listRecords(t, dir)
	if len(entries) != 2 {
		t.Fatalf("GUI 這次也應存進紀錄,共 2 筆,得到 %d", len(entries))
	}
	for _, e := range entries {
		if e.Record.TargetKey != cliKey {
			t.Errorf("GUI 存的 key 應與 CLI 相同:\n got %q\nwant %q", e.Record.TargetKey, cliKey)
		}
	}
}

// 第一次跑:存下紀錄,但沒有可比的對象 → 不掛比較卡。
func TestDashboardHistory_FirstRunSavedWithoutCompare(t *testing.T) {
	target := okTarget(t)
	dir := t.TempDir()
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir

	if err := c.Start(dashboard.RunRequest{URL: target.URL, Method: "GET", RPS: 10, Duration: "2s"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)

	if res := c.Result(); res == nil || res.Compare != nil {
		t.Errorf("第一筆不應有比較: %+v", res)
	}
	entries := listRecords(t, dir)
	if len(entries) != 1 {
		t.Fatalf("應存 1 筆,得到 %d", len(entries))
	}
	if entries[0].Record.Kind != history.KindRun || entries[0].Record.Report == nil {
		t.Errorf("紀錄應是 run 並帶報告(與 CLI 相同): %+v", entries[0].Record.Kind)
	}
}

// 驗收 7:--no-history → recordDir 為空,不存也不比。
func TestDashboardHistory_NoHistoryDisables(t *testing.T) {
	if got := dashRecordDir(true); got != "" {
		t.Errorf("--no-history 時不應留存,得到 %q", got)
	}
	t.Setenv(historyDirEnv, "/tmp/somewhere")
	if got := dashRecordDir(false); got != "/tmp/somewhere" {
		t.Errorf("沒加 --no-history 時應沿用 CLI 的 historyDir(),得到 %q", got)
	}

	target := okTarget(t)
	dir := t.TempDir()
	saveRecord(t, dir, cliRunRecord(t, "prev", runTargetKey(runLoad{Method: "GET", URL: target.URL, VUs: 1, Duration: "2s", Headers: parseHeaders(nil)})))

	c := newDashController(protocols.DefaultHTTPConfig(), nil) // recordDir 預設空 = 不留存
	if err := c.Start(dashboard.RunRequest{URL: target.URL, VUs: 1, Duration: "2s"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)
	if res := c.Result(); res == nil || res.Compare != nil {
		t.Errorf("不留存時也不比較: %+v", res)
	}
	if n := len(listRecords(t, dir)); n != 1 {
		t.Errorf("不留存時不得新增紀錄,得到 %d 筆", n)
	}
}

// 驗收 7:手動上傳 baseline 時以它為準;這次仍照常留存。
func TestDashboardCompare_UploadedBaselineWins(t *testing.T) {
	target := okTarget(t)
	dir := t.TempDir()
	key := runTargetKey(runLoad{Method: "GET", URL: target.URL, VUs: 1, Duration: "2s", Headers: parseHeaders(nil)})
	saveRecord(t, dir, cliRunRecord(t, "auto-previous", key))

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	if _, err := c.LoadBaseline([]byte(validBaselineJSON)); err != nil {
		t.Fatalf("LoadBaseline: %v", err)
	}
	if err := c.Start(dashboard.RunRequest{URL: target.URL, VUs: 1, Duration: "2s"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)

	res := c.Result()
	if res == nil || res.Compare == nil {
		t.Fatalf("應有比較: %+v", res)
	}
	if res.Compare.AutoPrevious || res.Compare.BaselineScenario != "https://example.com/" {
		t.Errorf("上傳的 baseline 應優先: %+v", res.Compare)
	}
	if n := len(listRecords(t, dir)); n != 2 {
		t.Errorf("上傳 baseline 不影響留存,應 2 筆,得到 %d", n)
	}
}

// 中斷的 run 是不完整的,不存(與 CLI 相同),免得下次比較看起來大退步。
func TestDashboardHistory_StoppedRunNotRecorded(t *testing.T) {
	target := okTarget(t)
	dir := t.TempDir()
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	if err := c.Start(dashboard.RunRequest{URL: target.URL, VUs: 1, Duration: "30s"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	c.Stop()
	waitDashDone(t, c, dashHistoryWait)
	if n := len(listRecords(t, dir)); n != 0 {
		t.Errorf("中斷的 run 不應存,得到 %d 筆", n)
	}
}

// guided 與情境模式沒有穩定的 CLI 目標 key,不做自動歷史。
func TestDashboardHistory_GuidedHasNoKey(t *testing.T) {
	target := okTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = t.TempDir()
	if err := c.Start(dashboard.RunRequest{URL: target.URL, VUs: 1, Duration: "30s"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	c.Stop()
	waitDashDone(t, c, dashHistoryWait)
	c.mu.RLock()
	urlKey := c.historyKey
	c.mu.RUnlock()
	if urlKey == "" {
		t.Fatal("URL 快速測試應有 key")
	}

	if err := c.Start(dashboard.RunRequest{Profile: &dashboard.GuidedProfile{URL: target.URL}}); err != nil {
		t.Fatalf("Start guided: %v", err)
	}
	c.mu.RLock()
	guidedKey := c.historyKey
	c.mu.RUnlock()
	c.Stop()
	waitDashDone(t, c, dashHistoryWait)
	if guidedKey != "" {
		t.Errorf("guided 不應有歷史 key,得到 %q", guidedKey)
	}
}

// 驗收 7(discover):CLI 留下的 discover 紀錄,GUI 用相同參數探測後自動比較,
// 結果放在 DiscoverResultSnap.Compare。
func TestDashboardHistory_DiscoverAutoCompare(t *testing.T) {
	target := okTarget(t)
	dir := t.TempDir()
	key := discoverTargetKey(protocols.Request{Method: "GET", URL: target.URL}, 2*time.Second, 5, time.Second)
	prev := baseline.FromDiscover(discover.DiscoverResult{SafeLimit: 5, Exhausted: true}, "cli-discover")
	saveRecord(t, dir, history.Record{Baseline: prev, Kind: history.KindDiscover, TargetKey: key})

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	if err := c.StartDiscover(dashboard.DiscoverRequest{URL: target.URL, Tolerance: "2s", MaxRPS: 5, ProbeDuration: "1s"}); err != nil {
		t.Fatalf("StartDiscover: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)

	_, res, _, _, _ := c.DiscoverProgress()
	if res == nil || res.Compare == nil {
		t.Fatalf("discover 應自動跟上一次比: %+v", res)
	}
	if !res.Compare.AutoPrevious || res.Compare.BaselineScenario != "cli-discover" {
		t.Errorf("應跟 CLI 的上一筆比: %+v", res.Compare)
	}
	entries := listRecords(t, dir)
	if len(entries) != 2 {
		t.Fatalf("應存 2 筆,得到 %d", len(entries))
	}
	for _, e := range entries {
		if e.Record.Kind != history.KindDiscover || e.Record.TargetKey != key {
			t.Errorf("discover 紀錄 kind/key 不符: %s %q", e.Record.Kind, e.Record.TargetKey)
		}
	}
}

// 驗收 8:guided 網址帶 ?token=SECRET,透過 ActiveGuidedProfile(即 /ws 廣播內容)
// 看不到 SECRET;但實際送出的請求仍用原網址。
func TestGuidedMask_ProfileURLMasked(t *testing.T) {
	var mu sync.Mutex
	var gotQuery string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotQuery = r.URL.RawQuery
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	rawURL := target.URL + "/?token=SECRET&page=1"
	if err := c.Start(dashboard.RunRequest{Profile: &dashboard.GuidedProfile{URL: rawURL}}); err != nil {
		t.Fatalf("Start guided: %v", err)
	}
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })

	p := c.ActiveGuidedProfile()
	if p == nil {
		t.Fatal("guided 進行中應有 profile")
	}
	if strings.Contains(p.URL, "SECRET") {
		t.Errorf("廣播的 guided 網址不得含憑證: %q", p.URL)
	}
	if !strings.Contains(p.URL, "page=1") {
		t.Errorf("非敏感參數應保留: %q", p.URL)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		q := gotQuery
		mu.Unlock()
		if q != "" {
			if !strings.Contains(q, "token=SECRET") {
				t.Errorf("實際請求應用原網址,得到 query %q", q)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("guided 測試沒有送出任何請求")
}
