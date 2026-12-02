package dashboard_test

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 前端沒有 JS 測試框架,照 capacity_ui_test.go 的慣例:對伺服器送出的 HTML
// 做字串斷言,釘住關鍵行為的程式碼標記;實際互動由主對話用瀏覽器端到端實測。

func servedHTML(t *testing.T) string {
	t.Helper()
	srv, _ := newTestServer(t, &mockController{state: dashboard.StateIdle})
	resp, err := http.Get(fmt.Sprintf("http://%s/", srv.Addr()))
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(body)
}

// jsFunction 取出 `function name(` 開頭到第一個同縮排 `}` 為止的函式本體。
func jsFunction(t *testing.T, html, name string) string {
	t.Helper()
	start := strings.Index(html, "function "+name+"(")
	require.GreaterOrEqual(t, start, 0, "找不到函式 %s", name)
	end := strings.Index(html[start:], "\n    }\n")
	require.Greater(t, end, 0, "函式 %s 沒有結尾", name)
	return html[start : start+end]
}

// 驗收 3:?token= 讀進 sessionStorage,再用 replaceState 從網址列抹掉。
func TestRestore_TokenFromURLStoredAndStripped(t *testing.T) {
	html := servedHTML(t)
	for _, marker := range []string{
		"new URLSearchParams(location.search)",
		"sessionStorage.setItem(TOKEN_KEY",
		"sessionStorage.getItem(TOKEN_KEY)",
		"history.replaceState(",
	} {
		assert.Contains(t, html, marker)
	}
}

// 驗收 3:所有 API 呼叫都經過 apiFetch(帶 Bearer),WS 帶 ?token=。
func TestRestore_AllRequestsCarryToken(t *testing.T) {
	html := servedHTML(t)
	assert.NotContains(t, html, "fetch('/api/", "不得直接 fetch API;一律經 apiFetch 才會帶 token")
	body := jsFunction(t, html, "apiFetch")
	assert.Contains(t, body, "'Bearer ' + ")
	assert.Contains(t, html, "'?token=' + encodeURIComponent(")
}

// 驗收 4、5:開頁第一則 WS 訊息決定恢復到哪一頁(結果頁/探測結果頁/情境預覽)。
func TestRestore_FirstMessageRestoresView(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "restoreFromFirstMessage")
	for _, marker := range []string{
		"view.value = 'discover-result'",
		"view.value = 'result'",
		"setupMode.value = 'scenario'",
		"view.value = 'setup'",
	} {
		assert.Contains(t, body, marker)
	}
	assert.Contains(t, html, "restoreFromFirstMessage(d)")
}

// 驗收 5:從首頁點進情境模式不得清掉已載入的情境。
func TestRestore_PickScenarioKeepsLoaded(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "pickMode")
	assert.NotContains(t, body, "clearScenario()")
}

// 驗收 6:結果頁有下載報告按鈕,經 apiFetch 帶 token,檔名 ramplio-report.html。
func TestReport_DownloadButton(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, html, `@click="downloadReport"`)
	body := jsFunction(t, html, "downloadReport")
	assert.Contains(t, body, "apiFetch('/api/report')")
	assert.Contains(t, body, "ramplio-report.html")
}

// 驗收 4、7:discover 結果頁有比較卡;自動比較時標成「跟上一次比」。
func TestDashboardCompare_DiscoverCardAndAutoLabel(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, html, `v-if="discoverResult?.compare"`)
	assert.Contains(t, html, "auto_previous")
	assert.Contains(t, html, "跟上一次比")
}

// 卡 G2a 驗收 1、2:首頁最上方一個輸入框,貼網址或 curl 按「下一步」,經 apiFetch 呼叫
// /api/parse-target。卡 H1 Decisions:首頁直接提供 guided、scenario、generate 三個入口;
// 快速測試與探測由解析後預覽卡的 launchFromHome('url'|'discover') 提供(仍可從首頁到達)。
func TestHomeInput_ParseBoxOnHome(t *testing.T) {
	html := servedHTML(t)
	home := homeSection(t, html)
	assert.Contains(t, home, `v-model="homeInput"`)
	assert.Contains(t, home, `@click="parseHomeInput"`)
	for _, mode := range []string{"guided", "scenario", "generate"} {
		assert.Contains(t, home, "pickMode('"+mode+"')", "首頁要保留入口 %s", mode)
	}
	for _, mode := range []string{"url", "discover"} {
		assert.Contains(t, home, "launchFromHome('"+mode+"')", "%s 要能從首頁預覽卡到達", mode)
	}
	assert.Less(t, strings.Index(home, `v-model="homeInput"`), strings.Index(home, "pickMode('guided')"), "輸入框要在其他入口上方")
	body := jsFunction(t, html, "parseHomeInput")
	assert.Contains(t, body, "apiFetch('/api/parse-target'")
}

// 驗收 2:解析結果的 header 一律以名稱+*** 顯示;原值只在展開編輯時才進 DOM。
func TestHomeInput_HeadersMaskedInPreview(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "maskedHeaderList")
	assert.Contains(t, body, "': ***'")
	assert.Contains(t, html, `v-if="target.editing"`, "header 原值的編輯框要用 v-if,收合時不在 DOM")
	assert.Contains(t, html, "target.display_url")
	assert.Contains(t, html, "byteLength(target.body)", "body 位元組數依目前內容即時計算(編輯後也正確)")
}

// 驗收 3:寫入型(方法或方法覆寫 header,或 curl 有無法重現的部分)要勾選確認,
// 沒勾時兩顆開跑按鈕不能按。
func TestHomeInput_WriteConfirmGatesButtons(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, html, "我了解這會對目標送出大量寫入請求，可能改動資料")
	isWrite := jsFunction(t, html, "isWriteRequest")
	for _, marker := range []string{"'GET'", "'HEAD'", "'OPTIONS'", "x-http-method-override", "x-method-override", "x-http-method"} {
		assert.Contains(t, isWrite, marker)
	}
	assert.Contains(t, html, `@click="launchFromHome('url')" :disabled="!canLaunchFromHome"`)
	assert.Contains(t, html, `@click="launchFromHome('discover')" :disabled="!canLaunchFromHome"`)
}

// 驗收 3、5:快速測試與 discover 的送出都帶 method、headers、body、allow_write。
func TestHomeInput_PayloadCarriesHeadersBodyAndConfirm(t *testing.T) {
	html := servedHTML(t)
	for _, fn := range []string{"runTest", "startDiscover"} {
		body := jsFunction(t, html, fn)
		for _, marker := range []string{"method:", "headers:", "body:", "allow_write:"} {
			assert.Contains(t, body, marker, "%s 的 payload 缺 %s", fn, marker)
		}
	}
}

// 快速測試的方法選單補 PATCH、HEAD;設定頁沒勾寫入確認時開跑鈕不能按。
func TestHomeInput_QuickTestMethodsAndGate(t *testing.T) {
	html := servedHTML(t)
	setup := html[strings.Index(html, `v-if="setupMode === 'url'"`):strings.Index(html, `v-else-if="setupMode === 'guided'"`)]
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"} {
		assert.Contains(t, setup, "<option>"+m+"</option>")
	}
	assert.Contains(t, setup, "quickNeedsConfirm && !form.allowWrite")
	assert.Contains(t, html, "discoverNeedsConfirm && !discoverForm.allowWrite")
}

// ── 第 5 段第 1 輪(審查 H1、M2、M3、L2) ──

// 審查 M2:從「其他方式」直接進快速測試/探測時,清掉上次帶入的 header/body 與確認。
func TestHomeInput_PickModeClearsCarriedCredentials(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "pickMode")
	assert.Contains(t, body, "clearCarried(form)")
	assert.Contains(t, body, "clearCarried(discoverForm)")
	clear := jsFunction(t, html, "clearCarried")
	for _, field := range []string{"headersText: ''", "body: ''", "allowWrite: false"} {
		assert.Contains(t, clear, field)
	}
}

// 審查 M2、L2:重新解析時勾選重設為 false;解析成功後清空輸入框(原始 curl 不留在畫面上)。
func TestHomeInput_ParseResetsConfirmAndClearsInput(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "parseHomeInput")
	assert.Contains(t, body, "allowWrite: false")
	okAt := strings.Index(body, "const d = await res.json()")
	clearAt := strings.Index(body, "homeInput.value = ''")
	require.GreaterOrEqual(t, okAt, 0)
	require.Greater(t, clearAt, okAt, "只在解析成功後才清空輸入框(失敗時保留讓使用者修改)")
}

// 審查 M2:header 原值(target.headersText)只出現在編輯區塊內,且沒有任何直接插值。
func TestHomeInput_RawHeadersOnlyInEditor(t *testing.T) {
	html := servedHTML(t)
	start := strings.Index(html, `<div v-if="target.editing" class="target-edit">`)
	require.GreaterOrEqual(t, start, 0)
	end := start + strings.Index(html[start:], "\n        </div>\n")
	editor := html[start:end]
	assert.Contains(t, editor, `v-model="target.headersText"`)
	assert.Equal(t, 1, strings.Count(html, `v-model="target.headersText"`), "header 原值的輸入框只能在編輯區塊")
	assert.NotContains(t, html, "{{ target.headersText", "不得直接把 header 原值插到畫面上")
	assert.NotContains(t, html, "{{ form.headersText")
	assert.NotContains(t, html, "{{ discoverForm.headersText")
}

// 審查 M3:改網址或方法時,勾選確認重設為 false(確認只對當下的目標有效)。
func TestHomeInput_ConfirmResetsWhenTargetChanges(t *testing.T) {
	html := servedHTML(t)
	for _, marker := range []string{
		"watch(() => [form.url, form.method], () => { form.allowWrite = false; })",
		"watch(() => [discoverForm.url, discoverForm.method], () => { discoverForm.allowWrite = false; })",
	} {
		assert.Contains(t, html, marker)
	}
	// 首頁帶入時,確認要在 watcher 觸發之後才寫入,否則會被重設掉
	body := jsFunction(t, html, "launchFromHome")
	assert.Contains(t, body, "await nextTick()")
	assert.Greater(t, strings.Index(body, "dst.allowWrite = target.allowWrite"), strings.Index(body, "await nextTick()"))
}

// 審查 H1:guided 精靈的方法是寫入型時也要勾選確認,送出時帶 allow_write。
func TestHomeInput_GuidedWriteConfirm(t *testing.T) {
	html := servedHTML(t)
	guided := html[strings.Index(html, `v-else-if="setupMode === 'guided'"`):strings.Index(html, `v-else-if="setupMode === 'discover'"`)]
	assert.Contains(t, guided, `v-if="guidedNeedsConfirm"`)
	assert.Contains(t, guided, `v-model="guided.allowWrite"`)
	assert.Contains(t, guided, "我了解這會對目標送出大量寫入請求，可能改動資料")
	assert.Contains(t, guided, `:disabled="submitting || (guidedNeedsConfirm && !guided.allowWrite)"`)
	body := jsFunction(t, html, "startGuided")
	assert.Contains(t, body, "allow_write: guided.allowWrite")
	assert.Contains(t, html, "watch(() => [guided.url, guided.method, guided.scenario_kind], () => { guided.allowWrite = false; })")
}

// ── 卡 G2b:預檢面板與調整參數再跑 ──

// 驗收 7:三處(首頁解析卡、快速測試、探測設定頁)都有預檢面板,且經 apiFetch 打 /api/preflight。
func TestPreflightUI_PanelOnThreePages(t *testing.T) {
	html := servedHTML(t)
	assert.Equal(t, 3, strings.Count(html, "<preflight-panel "), "首頁、快速測試、探測各一個")
	body := jsFunction(t, html, "runPreflight")
	assert.Contains(t, body, "apiFetch('/api/preflight'")
	assert.Contains(t, body, "allow_write:")
}

// 驗收 7:安全方法解析後自動預檢;寫入型不自動送出。
func TestPreflightUI_AutoOnlyForSafeMethods(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "parseHomeInput")
	assert.Contains(t, body, "if (!homeNeedsConfirm.value && !hasMethodQueryParam(target.url)) runPreflight('home')")
}

// 驗收 7:寫入型沒勾確認時預檢按鈕 disabled。
func TestPreflightUI_WriteNeedsConfirmBeforePreflight(t *testing.T) {
	html := servedHTML(t)
	body := jsFunction(t, html, "canPreflight")
	assert.Contains(t, body, "allowWrite")
	assert.Contains(t, html, ":disabled=\"!canRun || state.loading\"")
}

// 驗收 7:連不上時開跑要二次確認(按鈕變「仍要開跑」)。
func TestPreflightUI_UnreachableNeedsSecondClick(t *testing.T) {
	html := servedHTML(t)
	guard := jsFunction(t, html, "guardUnreachable")
	assert.Contains(t, guard, "'unreachable'")
	assert.Contains(t, jsFunction(t, html, "runTest"), "if (guardUnreachable('url')) return;")
	assert.Contains(t, jsFunction(t, html, "startDiscover"), "if (guardUnreachable('discover')) return;")
	assert.Contains(t, html, "仍要開跑")
}

// 驗收 6(前端):預檢面板只顯示遮罩網址,不顯示 header 與 body。
func TestPreflightUI_PanelShowsMaskedURLOnly(t *testing.T) {
	html := servedHTML(t)
	start := strings.Index(html, "PREFLIGHT_PANEL_TEMPLATE")
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(html[start:], "`;")
	require.Greater(t, end, 0)
	tpl := html[start : start+end]
	assert.Contains(t, tpl, "r.display_url")
	assert.NotContains(t, tpl, "r.url")
	assert.NotContains(t, tpl, "headers")
	assert.NotContains(t, tpl, "body")
}

// 驗收 8:三種結果頁都有「調整參數再跑」與「回首頁」,舊按鈕名稱移除。
func TestRerunUI_ButtonsOnResultPages(t *testing.T) {
	html := servedHTML(t)
	assert.Equal(t, 2, strings.Count(html, "調整參數再跑</button>"), "result(快速/情境)與 discover-result 各一個")
	assert.Equal(t, 2, strings.Count(html, "回首頁</button>"))
	assert.NotContains(t, html, "Run Again")
	assert.NotContains(t, html, "▶&nbsp; 重新探測")
	assert.Contains(t, html, "重新整理後無法帶回 header／body，請重新貼上")
}

// 驗收 8:開跑時記下參數,再跑時帶回對應設定頁且寫入確認重設。
func TestRerunUI_RestoresParamsAndResetsWriteConfirm(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, jsFunction(t, html, "runTest"), "lastRun.value = { kind: 'url'")
	assert.Contains(t, jsFunction(t, html, "startDiscover"), "lastRun.value = { kind: 'discover'")
	assert.Contains(t, jsFunction(t, html, "startScenario"), "lastRun.value = { kind: 'scenario'")
	assert.Contains(t, jsFunction(t, html, "startGuided"), "lastRun.value = null")

	body := jsFunction(t, html, "rerunWithParams")
	for _, marker := range []string{
		"Object.assign(form, run.form)",
		"Object.assign(discoverForm, run.form)",
		"urlMode.value = run.urlMode",
		"scenarioVUs.value = run.vus",
		"scenarioDuration.value = run.duration",
		"view.value = 'setup'",
		"await nextTick()",
		"form.allowWrite = false",
		"discoverForm.allowWrite = false",
	} {
		assert.Contains(t, body, marker)
	}
}

// 審查 M1:網址 query 帶 _method/method(不分大小寫)時,伺服器可能當寫入處理,不自動預檢。
func TestPreflightUI_NoAutoPreflightWithMethodQuery(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, jsFunction(t, html, "parseHomeInput"),
		"if (!homeNeedsConfirm.value && !hasMethodQueryParam(target.url)) runPreflight('home')")
	body := jsFunction(t, html, "hasMethodQueryParam")
	assert.Contains(t, body, "new URL(")
	assert.Contains(t, body, ".toLowerCase()")
	assert.Contains(t, body, "'_method'")
	assert.Contains(t, body, "'method'")
}

// 審查 L1:帶入首頁結果前先 resetPreflight(遞增 seq),目標表單上的舊預檢回來時才不會蓋掉。
func TestPreflightUI_LaunchResetsBeforeCarry(t *testing.T) {
	body := jsFunction(t, servedHTML(t), "launchFromHome")
	reset := strings.Index(body, "resetPreflight(dest)")
	carry := strings.Index(body, "Object.assign(pf[dest]")
	require.GreaterOrEqual(t, reset, 0, "要先 resetPreflight(dest)")
	require.GreaterOrEqual(t, carry, 0)
	assert.Less(t, reset, carry, "reset 要在帶入之前")
}

// 審查 L2:預檢進行中開跑按鈕 disabled,不能繞過「仍要開跑」。
func TestPreflightUI_RunDisabledWhilePreflightLoading(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, html, `:disabled="submitting || pf.url.loading || (quickNeedsConfirm && !form.allowWrite)"`)
	assert.Contains(t, html, `:disabled="submitting || pf.discover.loading || !discoverForm.url || (discoverNeedsConfirm && !discoverForm.allowWrite)"`)
}

// discoverResultSection 取出探測結果頁的模板。
func discoverResultSection(t *testing.T, html string) string {
	t.Helper()
	start := strings.Index(html, `v-else-if="view === 'discover-result'"`)
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(html[start:], `<div class="result-actions">`)
	require.Greater(t, end, 0)
	return html[start : start+end]
}

// 卡 G3 驗收 1、3:探測結果頁在完成、沒中斷、安全上限 > 0 時才有「下載情境檔」;
// 下載經 apiFetch POST,用 blob 存成伺服器給的檔名;下載後顯示跟 CLI 相同的說明。
func TestDiscoverScenarioUI_ButtonAndHint(t *testing.T) {
	html := servedHTML(t)
	section := discoverResultSection(t, html)
	assert.Contains(t, section, `@click="downloadScenario"`)
	assert.Contains(t, section, "下載情境檔")
	assert.Contains(t, html, "discoverResult.safe_limit > 0 && !discoverResult.interrupted")

	body := jsFunction(t, html, "downloadScenario")
	for _, marker := range []string{
		"apiFetch('/api/discover/scenario', { method: 'POST' })",
		"new Blob([",
		"a.download = data.filename",
		"savedScenario.value = data",
	} {
		assert.Contains(t, body, marker)
	}
	for _, marker := range []string{
		"savedScenario.ramp", "savedScenario.safe_limit", "savedScenario.hold",
		"savedScenario.p99_ms", "savedScenario.error_rate_pct",
		`v-for="name in savedScenario.env_names"`, "export {{ name }}=…",
		"這些環境變數沒設時會送出空值",
		"savedScenario.path_warning", "savedScenario.body_warning",
		"ramplio run --scenario {{ savedScenario.filename }}",
	} {
		assert.Contains(t, section, marker)
	}
	assert.Contains(t, jsFunction(t, html, "startDiscover"), "savedScenario.value = null", "新的探測要清掉上次的說明")
}

// 卡 G3 驗收 4、5:首頁有「最近紀錄」,每次回首頁重新讀取;有報告的才有「開報告」。
func TestHistoryUI_ListOnHome(t *testing.T) {
	html := servedHTML(t)
	home := html[strings.Index(html, `v-if="view === 'home'"`):strings.Index(html, `v-if="view === 'setup'"`)]
	for _, marker := range []string{
		"最近紀錄",
		`v-for="r in historyRuns"`,
		"這次啟動沒有開啟紀錄",
		`v-if="r.has_report"`,
		`@click="openHistoryReport(r.id)"`,
		"{{ r.target }}",
		"r.kind === 'discover' ? '探測' : '壓測'",
		"r.p95_ms", "r.rps", "r.error_rate_pct", "r.safe_limit",
	} {
		assert.Contains(t, home, marker)
	}

	load := jsFunction(t, html, "loadHistory")
	assert.Contains(t, load, "apiFetch('/api/history')")
	assert.Contains(t, load, "historyDisabled.value = ")
	open := jsFunction(t, html, "openHistoryReport")
	assert.Contains(t, open, "apiFetch('/api/history/report?id=' + encodeURIComponent(id))")
	assert.Contains(t, open, "new Blob(")
	assert.Contains(t, html, "watch(view, (v) => { if (v === 'home') loadHistory(); })")
	assert.Contains(t, html, "loadHistory();", "首次載入也要讀")
}

// 卡 G3 驗收 8:目標字串一律用文字插值顯示,整份前端不用 v-html。
func TestHistoryUI_NoVHTML(t *testing.T) {
	html := servedHTML(t)
	assert.NotContains(t, html, "v-html")
	assert.NotContains(t, html, "innerHTML")
}

// 首頁「其他方式」下的兩顆「進階」按鈕要包在有間距的容器裡,換行後不會黏在一起。
func TestHomeUI_AdvancedLinksHaveGap(t *testing.T) {
	html := servedHTML(t)

	start := strings.Index(html, `<div class="home-advanced-links">`)
	require.GreaterOrEqual(t, start, 0, "進階按鈕要包在 .home-advanced-links 容器裡")
	end := strings.Index(html[start:], "</div>")
	require.Greater(t, end, 0)
	block := html[start : start+end]

	assert.Contains(t, block, "pickMode('scenario')")
	assert.Contains(t, block, "pickMode('generate')")
	assert.Regexp(t, `\.home-advanced-links\s*\{[^}]*display:\s*flex;[^}]*gap:\s*\d+px`, html)
}

// 最近紀錄:目標網址獨占第一行的剩餘寬度,數字放到第二行,不會被數字和按鈕擠成「http://…」。
func TestHistoryUI_TargetNotSqueezedByNumbers(t *testing.T) {
	html := servedHTML(t)

	assert.Regexp(t, `\.history-row\s*\{[^}]*display:\s*grid;`, html)
	assert.Regexp(t, `\.history-row\s*\{[^}]*grid-template-areas:\s*"time kind target action"\s*"\. \. nums action"`, html)
	assert.Regexp(t, `\.history-target\s*\{[^}]*grid-area:\s*target;`, html)
	assert.Regexp(t, `\.history-nums\s*\{[^}]*grid-area:\s*nums;`, html)
}

// ── 卡 H1:首頁一屏 ──

// homeSection 取出首頁模板。
func homeSection(t *testing.T, html string) string {
	t.Helper()
	start := strings.Index(html, `v-if="view === 'home'"`)
	end := strings.Index(html, `v-if="view === 'setup'"`)
	require.GreaterOrEqual(t, start, 0)
	require.Greater(t, end, start)
	return html[start:end]
}

// 驗收 1:首頁最小高度扣掉 56px 的頂部標題列,空白首頁不會因此出現捲軸。
func TestHomeLayout_HomeViewHeightExcludesHeader(t *testing.T) {
	html := servedHTML(t)
	assert.Regexp(t, `\.header\s*\{[^}]*height:\s*56px;`, html, "頂部標題列高度改了要一起改首頁的扣除值")
	assert.Regexp(t, `\.home-view\s*\{[^}]*min-height:\s*calc\(100vh - 56px\);`, html)
	assert.NotRegexp(t, `\.home-view\s*\{[^}]*min-height:\s*100vh;`, html)
}

// 驗收 2:首頁不再有探測、快速測試大卡片;帶我設定是獨立橫幅,上傳與精靈是一列進階按鈕;
// 由上而下:輸入框 → 帶我設定 → 進階 → 最近紀錄。
func TestHomeLayout_EntriesConsolidated(t *testing.T) {
	home := homeSection(t, servedHTML(t))
	for _, gone := range []string{"pickMode('discover')", "pickMode('url')", `class="home-cards"`, "home-card--primary", "其他方式"} {
		assert.NotContains(t, home, gone)
	}
	assert.Contains(t, home, `<button class="home-guided-banner" @click="pickMode('guided')">`)
	assert.Contains(t, home, "不知道怎麼設定？")
	assert.Contains(t, home, "回答幾個問題，自動配好測試 →")
	assert.Contains(t, home, "進階：上傳 HAR／YAML 情境（多步驟、登入）")
	assert.Contains(t, home, "進階：用精靈產生情境檔（變動參數）")
	assert.Contains(t, home, "launchFromHome('url')")
	assert.Contains(t, home, "launchFromHome('discover')")

	order := []string{`v-model="homeInput"`, "pickMode('guided')", "pickMode('scenario')", "pickMode('generate')", "最近紀錄"}
	for i := 1; i < len(order); i++ {
		assert.Less(t, strings.Index(home, order[i-1]), strings.Index(home, order[i]), "%s 要在 %s 上方", order[i-1], order[i])
	}
	assert.Regexp(t, `\.home-advanced-links\s*\{[^}]*flex-direction:\s*row;`, servedHTML(t), "進階按鈕排成一列")
}

// 驗收 3:最近紀錄預設 3 筆,超過時標題列有「顯示全部 (N)」,展開後可收合;最多 10 筆。
func TestHistoryUI_CollapsedToThreeWithShowAll(t *testing.T) {
	html := servedHTML(t)
	home := homeSection(t, html)
	assert.Contains(t, html, "const HISTORY_COLLAPSED = 3;")
	assert.Contains(t, html, "const HISTORY_MAX = 10;")
	assert.Contains(t, html, "historyExpanded.value ? historyAll.value : historyAll.value.slice(0, HISTORY_COLLAPSED)")
	assert.Contains(t, jsFunction(t, html, "loadHistory"), "historyAll.value = (data.runs || []).slice(0, HISTORY_MAX)")

	start := strings.Index(home, `<div class="history-head">`)
	require.GreaterOrEqual(t, start, 0, "最近紀錄標題列要包在 .history-head")
	head := home[start:]
	end := strings.Index(head, "\n      </div>\n")
	require.Greater(t, end, 0)
	head = head[:end]
	assert.Contains(t, head, "最近紀錄")
	assert.Contains(t, head, `v-if="historyAll.length > HISTORY_COLLAPSED"`, "不到 4 筆不顯示按鈕")
	assert.Contains(t, head, `@click="historyExpanded = !historyExpanded"`)
	assert.Contains(t, head, "historyExpanded ? '收合' : '顯示全部 (' + historyAll.length + ')'")
}

// 驗收 4:輸入框按 Enter 等於按「下一步」;Shift+Enter 換行;輸入法組字中不送出。
func TestHomeInput_EnterSubmitsShiftEnterNewline(t *testing.T) {
	html := servedHTML(t)
	home := homeSection(t, html)
	assert.Contains(t, home, `@keydown.enter="onHomeInputEnter"`)
	assert.Contains(t, home, "{{ parsing ? '解析中…' : '下一步' }}")
	assert.Contains(t, home, "貼網址或 curl，GET 會先送 1 個預檢請求，再選擇測試方式")
	body := jsFunction(t, html, "onHomeInputEnter")
	guard := strings.Index(body, "if (e.shiftKey || e.isComposing")
	prevent := strings.Index(body, "e.preventDefault()")
	submit := strings.Index(body, "parseHomeInput()")
	require.GreaterOrEqual(t, guard, 0, "Shift 與組字中要先放行(換行/選字)")
	require.Greater(t, prevent, guard)
	require.Greater(t, submit, prevent)
	assert.Contains(t, body, "parsing.value || !homeInput.value.trim()", "跟按鈕一樣,解析中或空白時不送出")
}

// 驗收 4:輸入框預設 1 行,隨內容長高到 140px 為止,超過時框內捲動;清空後回到 1 行。
func TestHomeInput_AutoGrowCapped(t *testing.T) {
	html := servedHTML(t)
	home := homeSection(t, html)
	assert.Contains(t, home, `ref="homeInputEl"`)
	assert.Regexp(t, `<textarea v-model="homeInput" class="home-input" rows="1"`, home)
	assert.Contains(t, html, "const HOME_INPUT_MAX_HEIGHT = 140;")
	body := jsFunction(t, html, "autoGrowHomeInput")
	auto := strings.Index(body, "el.style.height = 'auto'")
	set := strings.Index(body, "Math.min(el.scrollHeight, HOME_INPUT_MAX_HEIGHT) + 'px'")
	require.GreaterOrEqual(t, auto, 0, "先設 auto 才量得到縮小後的 scrollHeight")
	require.Greater(t, set, auto)
	assert.Contains(t, body, "el.scrollHeight > HOME_INPUT_MAX_HEIGHT ? 'auto' : 'hidden'")
	assert.Contains(t, html, "watch(homeInput, () => nextTick(autoGrowHomeInput))", "程式清空(解析成功)時也要縮回")
}

// 驗收 5:預覽卡兩顆開跑按鈕外觀相同,各附一行白話說明。
func TestHomeInput_LaunchButtonsEqualWeight(t *testing.T) {
	home := homeSection(t, servedHTML(t))
	start := strings.Index(home, `<div class="target-actions">`)
	require.GreaterOrEqual(t, start, 0)
	actions := home[start:]
	end := strings.Index(actions, "\n        </div>\n")
	require.Greater(t, end, 0)
	actions = actions[:end]
	assert.NotContains(t, actions, "btn-secondary")

	classOf := func(mode string) string {
		m := regexp.MustCompile(`<button class="([^"]+)" @click="launchFromHome\('` + mode + `'\)"`).FindStringSubmatch(actions)
		require.Len(t, m, 2, "找不到 %s 按鈕", mode)
		return m[1]
	}
	assert.Equal(t, classOf("url"), classOf("discover"))
	assert.Contains(t, actions, "固定人數跑 30 秒，看穩不穩")
	assert.Contains(t, actions, "逐步加壓，找出最多撐幾人")
	assert.Less(t, strings.Index(actions, "launchFromHome('url')"), strings.Index(actions, "固定人數跑 30 秒"))
	assert.Less(t, strings.Index(actions, "launchFromHome('discover')"), strings.Index(actions, "逐步加壓"))
}

// ── 卡 H1 第 5 段第 1 輪(審查 M1、L3) ──

// 審查 M1:首頁用 v-if,離開再回來時 textarea 會重建;回到首頁(與首次掛載)也要重算高度,
// 否則留在框內的多行 curl 會縮成 1 行且捲不動。
func TestHomeInput_AutoGrowOnReturnHome(t *testing.T) {
	html := servedHTML(t)
	assert.Contains(t, html, "watch(view, (v) => { if (v === 'home') nextTick(autoGrowHomeInput); });")
	assert.Contains(t, html, "onMounted(autoGrowHomeInput);")
}

// 審查 L3:讀取紀錄失敗時清空清單,「顯示全部 (N)」不會依舊資料顯示。
func TestHistoryUI_ClearsListOnLoadError(t *testing.T) {
	body := jsFunction(t, servedHTML(t), "loadHistory")
	assert.Contains(t, body, "if (!res.ok) { historyAll.value = []; historyError.value =")
	catchAt := strings.Index(body, "} catch (err) {")
	require.GreaterOrEqual(t, catchAt, 0)
	assert.Contains(t, body[catchAt:], "historyAll.value = [];")
}

// Discover 拐點曲線圖:進行中(discover-live)與結果頁(discover-result)都掛上
// <discover-knee-chart>,門檻線消費後端回報並鎖存的 tolerance_ms(1x / 1.5x,與 prober.go 同源),
// 且只依 no_response 略過無回應點(不誤殺本機亞毫秒正常回應)。
func TestDiscoverKneeChart_MountedInLiveAndResult(t *testing.T) {
	html := servedHTML(t)
	liveIdx := strings.Index(html, `v-else-if="view === 'discover-live'"`)
	resIdx := strings.Index(html, `v-else-if="view === 'discover-result'"`)
	scriptIdx := strings.LastIndex(html, "<script>")
	require.Greater(t, liveIdx, 0)
	require.Greater(t, resIdx, liveIdx)
	require.Greater(t, scriptIdx, resIdx)

	liveSec := html[liveIdx:resIdx]
	resSec := html[resIdx:scriptIdx]
	for name, sec := range map[string]string{"discover-live": liveSec, "discover-result": resSec} {
		assert.Contains(t, sec, "<discover-knee-chart", "%s 應顯示拐點圖", name)
		for _, prop := range []string{`:probes="discoverProbes"`, `:seq="discoverProbeSeq"`, `:tolerance-ms="discoverToleranceMs"`} {
			assert.Contains(t, sec, prop, "%s 的 <discover-knee-chart> 缺少 %s", name, prop)
		}
	}
	assert.Contains(t, html, ".component('discover-knee-chart', DiscoverKneeChart)")

	compStart := strings.Index(html, "const DiscoverKneeChart = {")
	require.Greater(t, compStart, 0)
	compEnd := strings.Index(html[compStart:], "\ncreateApp({")
	require.Greater(t, compEnd, 0)
	compBody := html[compStart : compStart+compEnd]
	for _, marker := range []string{
		"Math.round(warnMs * 1.5)",
		"!p.no_response",
		"while (maxMs < needMax)",
	} {
		assert.Contains(t, compBody, marker, "DiscoverKneeChart 缺少 %q", marker)
	}

	tolStart := strings.Index(html, "const discoverToleranceMs = computed(")
	require.Greater(t, tolStart, 0)
	tolBody := html[tolStart : tolStart+450]
	for _, marker := range []string{
		"discoverResult.value?.tolerance_ms",
		"discoverCurrent.value?.tolerance_ms",
		"discoverTolerance.value",
		"parseGoDurationMs(",
	} {
		assert.Contains(t, tolBody, marker, "discoverToleranceMs 缺少 %q", marker)
	}
}
