package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/baseline"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/discover"
	"github.com/machiko/ramplio/v3/internal/history"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/machiko/ramplio/v3/internal/reporter"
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

// ── 卡 G3:探測結果轉情境、最近紀錄 ─────────────────────────────

// dashScenarioProbe 是 GUI 與 CLI 共用的快速探測設定:一個 1.5s、5 rps 的等級。
const (
	dashScenarioTolerance = "2s"
	dashScenarioMaxRPS    = 5
	dashScenarioProbe     = "1500ms"
)

// runDashDiscover 用 GUI 控制器跑一次探測並等它結束。
func runDashDiscover(t *testing.T, c *dashController, req dashboard.DiscoverRequest) {
	t.Helper()
	if req.Tolerance == "" {
		req.Tolerance = dashScenarioTolerance
	}
	if req.MaxRPS == 0 {
		req.MaxRPS = dashScenarioMaxRPS
	}
	if req.ProbeDuration == "" {
		req.ProbeDuration = dashScenarioProbe
	}
	if err := c.StartDiscover(req); err != nil {
		t.Fatalf("StartDiscover: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)
}

// postDashScenario 經真正的 dashboard 伺服器呼叫 POST /api/discover/scenario。
func postDashScenario(t *testing.T, c *dashController) (int, string) {
	t.Helper()
	srv := dashboard.New(c, "127.0.0.1", 0, "")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("dashboard Start: %v", err)
	}
	base := "http://" + srv.Addr()
	req, err := http.NewRequest(http.MethodPost, base+"/api/discover/scenario", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Origin", base)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// 驗收 1:GUI 產出的情境檔跟 CLI 對同一個請求、安全上限與容忍度存出的檔案逐字相同。
func TestDashScenario_MatchesCLIOutput(t *testing.T) {
	target := okTarget(t)
	url := target.URL + "/health?page=1"

	path := filepath.Join(t.TempDir(), "cli.yaml")
	out, err := execDiscover(t, "", "--url", url, "-H", "X-Env: staging",
		"--tolerance", dashScenarioTolerance, "--max-rps", "5", "--probe-duration", dashScenarioProbe,
		"--no-history", "--save-scenario", path)
	if err != nil {
		t.Fatalf("CLI discover: %v\n%s", err, out)
	}
	cliYAML, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("讀 CLI 情境檔: %v", err)
	}

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	runDashDiscover(t, c, dashboard.DiscoverRequest{URL: url, Headers: map[string]string{"X-Env": "staging"}})
	got, err := c.DiscoverScenario()
	if err != nil {
		t.Fatalf("DiscoverScenario: %v", err)
	}
	if got.YAML != string(cliYAML) {
		t.Errorf("GUI 與 CLI 的情境檔不同\nGUI:\n%s\nCLI:\n%s", got.YAML, cliYAML)
	}
	if got.Filename != "scenario.yaml" {
		t.Errorf("檔名應為 scenario.yaml,得到 %q", got.Filename)
	}
	if got.SafeLimit != 5 || got.Ramp != "30s" || got.Hold != "2m" || got.P99Ms != 2000 || got.ErrorRatePct != 1 {
		t.Errorf("負載與門檻不符: %+v", got)
	}
	if got.PathWarning == "" || !strings.Contains(out, got.PathWarning) {
		t.Errorf("路徑警告應與 CLI 相同: %q", got.PathWarning)
	}
	if got.BodyWarning != "" {
		t.Errorf("沒有 body 不該有 body 警告: %q", got.BodyWarning)
	}
	if got.EnvNames == nil || len(got.EnvNames) != 0 {
		t.Errorf("沒有憑證時 env_names 應為空陣列: %#v", got.EnvNames)
	}
}

// 驗收 2:header 與 query 的憑證不出現在 YAML 或 API 回應,只列環境變數名稱。
func TestDashScenario_NoSecretInYAMLOrResponse(t *testing.T) {
	target := okTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	runDashDiscover(t, c, dashboard.DiscoverRequest{
		URL:     target.URL + "/api?token=QSECRET",
		Headers: map[string]string{"Authorization": "Bearer SECRET"},
		Body:    `{"a":1}`,
		// body 讓方法變 POST,需要寫入確認
		AllowWrite: true,
	})

	status, body := postDashScenario(t, c)
	if status != http.StatusOK {
		t.Fatalf("應回 200,得到 %d: %s", status, body)
	}
	for _, secret := range []string{"SECRET", "QSECRET"} {
		if strings.Contains(body, secret) {
			t.Errorf("API 回應含憑證 %s: %s", secret, body)
		}
	}
	got, err := c.DiscoverScenario()
	if err != nil {
		t.Fatalf("DiscoverScenario: %v", err)
	}
	if strings.Contains(got.YAML, "SECRET") {
		t.Errorf("YAML 含憑證:\n%s", got.YAML)
	}
	want := []string{"RAMPLIO_H_AUTHORIZATION", "RAMPLIO_Q_TOKEN"}
	if strings.Join(got.EnvNames, ",") != strings.Join(want, ",") {
		t.Errorf("env_names 應為 %v,得到 %v", want, got.EnvNames)
	}
	if got.BodyWarning == "" {
		t.Error("有 body 時應有明文警告")
	}
}

// 驗收 3:探測被中斷 → 409,訊息跟 CLI 相同。
func TestDashScenario_InterruptedIs409(t *testing.T) {
	target := okTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	if err := c.StartDiscover(dashboard.DiscoverRequest{URL: target.URL, Tolerance: "2s", MaxRPS: 5, ProbeDuration: "20s"}); err != nil {
		t.Fatalf("StartDiscover: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	c.Stop()
	waitDashDone(t, c, dashHistoryWait)

	_, res, _, _, _ := c.DiscoverProgress()
	if res == nil || !res.Interrupted {
		t.Errorf("中斷的探測結果應標示 interrupted: %+v", res)
	}
	status, body := postDashScenario(t, c)
	if status != http.StatusConflict {
		t.Fatalf("應回 409,得到 %d: %s", status, body)
	}
	if strings.TrimSpace(body) != errScenarioInterrupted.Error() {
		t.Errorf("訊息應與 CLI 相同,得到 %q", body)
	}
}

// 驗收 3:安全上限 0 → 409,訊息跟 CLI 相同。
func TestDashScenario_ZeroSafeLimitIs409(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	runDashDiscover(t, c, dashboard.DiscoverRequest{URL: failing.URL})

	status, body := postDashScenario(t, c)
	if status != http.StatusConflict {
		t.Fatalf("應回 409,得到 %d: %s", status, body)
	}
	if strings.TrimSpace(body) != errScenarioZeroLimit.Error() {
		t.Errorf("訊息應與 CLI 相同,得到 %q", body)
	}
}

// 驗收 3:還沒探測過 → 404。
func TestDashScenario_NoDiscoverIs404(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	status, body := postDashScenario(t, c)
	if status != http.StatusNotFound {
		t.Fatalf("應回 404,得到 %d: %s", status, body)
	}
}

// historyFixture 依序存 n 筆紀錄(舊到新),偶數筆是快速測試(有報告)、奇數筆是探測。
// 回傳每筆的 scenario,舊到新。
func historyFixture(t *testing.T, dir string, n int) []string {
	t.Helper()
	var names []string
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("https://t%02d.example/", i)
		var rec history.Record
		if i%2 == 0 {
			rec = cliRunRecord(t, name, "k")
			rec.CreatedAt = time.Now().UTC() // 真實紀錄一定有時間;共用的 JSON fixture 沒有
			rep := reporter.Report{Total: int64(100 + i), RPS: float64(10 + i)}
			rec.Report = &rep
		} else {
			b := baseline.FromDiscover(discover.DiscoverResult{SafeLimit: 10 * i, Exhausted: true}, name)
			rec = history.Record{Baseline: b, Kind: history.KindDiscover, TargetKey: "d"}
		}
		saveRecord(t, dir, rec)
		names = append(names, name)
	}
	return names
}

// 驗收 4:12 筆混合紀錄 → 最新 10 筆、新的在前、欄位正確。
func TestHistoryList_NewestTenWithSummary(t *testing.T) {
	dir := t.TempDir()
	names := historyFixture(t, dir, 12)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir

	list, err := c.History()
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if list.Disabled {
		t.Fatal("有紀錄目錄時不該是 disabled")
	}
	if len(list.Runs) != 10 {
		t.Fatalf("應列 10 筆,得到 %d", len(list.Runs))
	}
	for i, r := range list.Runs {
		idx := 11 - i // 新的在前
		if r.Target != names[idx] {
			t.Errorf("第 %d 筆目標應為 %s,得到 %s", i, names[idx], r.Target)
		}
		if r.ID == "" || strings.ContainsAny(r.ID, `/\`) {
			t.Errorf("id 應為紀錄檔 basename: %q", r.ID)
		}
		if r.CreatedAt.IsZero() {
			t.Errorf("第 %d 筆缺時間", i)
		}
		if idx%2 == 0 {
			if r.Kind != "run" || !r.HasReport || r.P95Ms == nil || r.RPS == nil || r.ErrorRatePct == nil || r.SafeLimit != nil {
				t.Errorf("快速測試欄位不符: %+v", r)
			}
		} else {
			if r.Kind != "discover" || r.HasReport || r.SafeLimit == nil || *r.SafeLimit != 10*idx || r.P95Ms != nil {
				t.Errorf("探測欄位不符: %+v", r)
			}
		}
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "target_key") || strings.Contains(string(raw), `"k"`) {
		t.Errorf("回應不得含 target_key: %s", raw)
	}
}

// 驗收 7:--no-history(recordDir 空)→ disabled。
func TestHistoryList_DisabledWhenNoHistory(t *testing.T) {
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	list, err := c.History()
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if !list.Disabled || len(list.Runs) != 0 || list.Runs == nil {
		t.Errorf("應 disabled 且 runs 為空陣列: %+v", list)
	}
}

// 驗收 7:壞掉的紀錄檔跳過,其他筆照常列出。
func TestHistoryList_SkipsInvalidRecords(t *testing.T) {
	dir := t.TempDir()
	historyFixture(t, dir, 3)
	bad := filepath.Join(dir, history.RecordsSubdir, "29991231T235959.000Z-00.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	list, err := c.History()
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(list.Runs) != 3 {
		t.Errorf("應略過壞檔、列出 3 筆,得到 %d", len(list.Runs))
	}
}

// 驗收 5:開報告的 HTML 跟 reporter.WriteHTMLFromReport 對該筆的輸出相同。
func TestHistoryReport_MatchesRecord(t *testing.T) {
	dir := t.TempDir()
	historyFixture(t, dir, 3)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	entries := listRecords(t, dir)
	e := entries[0] // 最新一筆(第 3 筆,快速測試)
	if e.Record.Report == nil {
		t.Fatal("fixture 最新一筆應有報告")
	}

	var got, want bytes.Buffer
	if err := c.WriteHistoryReport(filepath.Base(e.Path), &got); err != nil {
		t.Fatalf("WriteHistoryReport: %v", err)
	}
	if err := reporter.WriteHTMLFromReport(&want, *e.Record.Report); err != nil {
		t.Fatal(err)
	}
	if got.String() != want.String() {
		t.Error("報告 HTML 與 CLI report 的輸出不同")
	}
}

// 驗收 6:路徑穿越、不存在、探測紀錄 → ErrNotFound(404),不讀 runs/ 以外的檔案。
func TestHistoryReport_RejectsTraversalAndUnknown(t *testing.T) {
	dir := t.TempDir()
	historyFixture(t, dir, 2)
	const decoyMarker = "DECOY-OUTSIDE-RUNS"
	decoy := cliRunRecord(t, decoyMarker, "k")
	decoyRep := reporter.Report{Total: 1}
	decoyRep.Verdict.Verdict = decoyMarker
	decoy.Report = &decoyRep
	raw, _ := json.Marshal(decoy)
	decoyPath := filepath.Join(dir, "decoy.json")
	if err := os.WriteFile(decoyPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	c.recordDir = dir
	var discoverID string
	for _, e := range listRecords(t, dir) {
		if e.Record.Kind == history.KindDiscover {
			discoverID = filepath.Base(e.Path)
		}
	}
	for _, id := range []string{"", "../decoy.json", decoyPath, "runs/x.json", `..\decoy.json`, "nope.json", discoverID} {
		var buf bytes.Buffer
		err := c.WriteHistoryReport(id, &buf)
		if !errors.Is(err, dashboard.ErrNotFound) {
			t.Errorf("id %q 應回 ErrNotFound,得到 %v", id, err)
		}
		if strings.Contains(buf.String(), decoyMarker) || buf.Len() > 0 {
			t.Errorf("id %q 不該輸出任何內容", id)
		}
	}
}

// 審查 M2:新的探測一開始就清掉上一次的結果,進行中呼叫轉情境回 ErrNotFound(404)。
func TestDashScenario_ClearedWhenNewDiscoverStarts(t *testing.T) {
	target := okTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	runDashDiscover(t, c, dashboard.DiscoverRequest{URL: target.URL})
	if _, err := c.DiscoverScenario(); err != nil {
		t.Fatalf("第一次探測完成後應能轉情境: %v", err)
	}

	if err := c.StartDiscover(dashboard.DiscoverRequest{URL: target.URL, Tolerance: "2s", MaxRPS: 5, ProbeDuration: "20s"}); err != nil {
		t.Fatalf("第二次 StartDiscover: %v", err)
	}
	t.Cleanup(func() { c.Stop(); waitDashDone(t, c, dashHistoryWait) })

	if _, err := c.DiscoverScenario(); !errors.Is(err, dashboard.ErrNotFound) {
		t.Errorf("新探測進行中應回 ErrNotFound,得到 %v", err)
	}
	if status, body := postDashScenario(t, c); status != http.StatusNotFound {
		t.Errorf("新探測進行中應回 404,得到 %d: %.80s", status, body)
	}
}
