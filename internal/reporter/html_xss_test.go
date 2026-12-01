package reporter_test

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/reporter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	scriptBreakout = `</script><script>alert(1)</script>`
	imgOnerror     = `<img src=x onerror=alert(1)>`
	// 放進 class 屬性的值:試圖關掉屬性並加上事件處理器。
	classBreakout = `x" onmouseover="alert(1)`
)

// 報告的文字全部可能來自外部:step 名稱取自情境檔/HAR,`ramplio report` 也會讀
// 使用者給的 JSON 結果檔。任何欄位都不得原樣輸出成 HTML 或跳出 <script>。
func xssReport() reporter.Report {
	payload := scriptBreakout + imgOnerror
	return reporter.Report{
		Total: 10,
		Steps: []reporter.StepReport{
			{Name: payload, Total: 5, P50Ms: 1, P90Ms: 2, P99Ms: 3},
			{Name: `GET /api?q="中文"&x='1'`, Total: 5, P50Ms: 1, P90Ms: 2, P99Ms: 4},
		},
		Verdict: reporter.Interpretation{
			Level:      classBreakout,
			Bottleneck: payload,
			OneLiner:   payload,
			Diagnosis: []reporter.Finding{{
				Severity: classBreakout, Icon: "ℹ",
				Title: payload, Cause: payload, Evidence: payload, Action: payload,
			}},
		},
	}
}

func renderXSSReport(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, reporter.WriteHTMLFromReport(&buf, xssReport()))
	return buf.String()
}

// step 名稱與報告文字中的 HTML 一律跳脫,不得產生可執行的標籤。
func TestWriteHTML_EscapesInjectedMarkupInText(t *testing.T) {
	out := renderXSSReport(t)

	assert.NotContains(t, out, scriptBreakout, "</script> 原樣輸出會跳出腳本區塊")
	assert.NotContains(t, out, imgOnerror, "<img onerror> 原樣輸出會直接執行")
	assert.NotContains(t, out, "<script>alert(1)")
	assert.Contains(t, out, "&lt;img src=x onerror=alert(1)&gt;", "文字應以跳脫後的形式顯示")
}

// class 屬性裡的值(結論等級、診斷嚴重度)不得跳出引號、多出事件屬性。
func TestWriteHTML_EscapesInjectedValueInClassAttribute(t *testing.T) {
	out := renderXSSReport(t)

	assert.NotContains(t, out, `" onmouseover="alert(1)`)
	assert.Contains(t, out, `class="verdict x&#34; onmouseover=&#34;alert(1)"`)
}

// 注入內容不得多開或提早關掉 <script>:只能有 Chart.js 本體與報告腳本兩段。
func TestWriteHTML_InjectedNameDoesNotAddScriptTags(t *testing.T) {
	lower := strings.ToLower(renderXSSReport(t))

	assert.Equal(t, 2, strings.Count(lower, "<script"))
	assert.Equal(t, 2, strings.Count(lower, "</script"))
}

var stepNameLiteralRe = regexp.MustCompile(`name:\s*("(?:[^"\\]|\\.)*")`)

// 腳本裡的 step 名稱要是安全的 JS 字串字面值,而且解碼後等於原始名稱:
// 不能被二次跳脫成帶引號的字串,也不能遺失字元(圖表標籤要顯示原文)。
func TestWriteHTML_StepNamesRoundTripAsSafeJSStrings(t *testing.T) {
	out := renderXSSReport(t)
	want := xssReport().Steps

	literals := stepNameLiteralRe.FindAllStringSubmatch(out, -1)

	require.Len(t, literals, len(want))
	for i, m := range literals {
		var got string
		require.NoError(t, json.Unmarshal([]byte(m[1]), &got), "不是合法的字串字面值:%s", m[1])
		assert.Equal(t, want[i].Name, got)
		assert.NotContains(t, m[1], "<", "字面值內不得出現原始的 <")
	}
}
