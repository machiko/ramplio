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
