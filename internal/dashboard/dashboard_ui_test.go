package dashboard_test

import (
	"fmt"
	"io"
	"net/http"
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

// 卡 G2a 驗收 1、2:首頁最上方一個輸入框,貼網址或 curl 按「解析」,經 apiFetch 呼叫
// /api/parse-target;原本的入口保留在「其他方式」。
func TestHomeInput_ParseBoxOnHome(t *testing.T) {
	html := servedHTML(t)
	home := html[strings.Index(html, `v-if="view === 'home'"`):strings.Index(html, `v-if="view === 'setup'"`)]
	assert.Contains(t, home, `v-model="homeInput"`)
	assert.Contains(t, home, `@click="parseHomeInput"`)
	assert.Contains(t, home, "其他方式")
	for _, mode := range []string{"discover", "guided", "url", "scenario", "generate"} {
		assert.Contains(t, home, "pickMode('"+mode+"')", "原本的入口 %s 要保留", mode)
	}
	assert.Less(t, strings.Index(home, `v-model="homeInput"`), strings.Index(home, "其他方式"), "輸入框要在其他方式上方")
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
