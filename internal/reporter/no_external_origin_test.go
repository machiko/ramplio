package reporter

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/webassets/originscan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 守門:HTML 報告自稱 self-contained,內嵌模板不得從任何外部 origin 載入資源。
func TestReportTemplates_LoadNoResourceFromExternalOrigin(t *testing.T) {
	scanned := 0

	err := fs.WalkDir(templateFS, "templates", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		content, err := fs.ReadFile(templateFS, path)
		if err != nil {
			return err
		}
		scanned++
		assert.Empty(t, originscan.ExternalRefs(string(content)), "%s 從外部 origin 載入資源", path)
		return nil
	})

	require.NoError(t, err)
	require.Positive(t, scanned, "沒有掃到任何模板,守門形同虛設")
}

func renderReport(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, WriteHTML(&buf, metrics.Summary{Total: 100, WallTime: 10 * time.Second, P99: 50 * time.Millisecond}))
	return buf.String()
}

// 產出的報告離線打開也要畫得出圖:Chart.js 必須整份內嵌,且沒有任何外部 CDN/字型。
func TestWriteHTML_EmbedsChartJSAndHasNoExternalOrigin(t *testing.T) {
	out := renderReport(t)

	assert.Contains(t, out, "Chart.js v4.4.0", "報告要內嵌 Chart.js 本體")
	assert.Greater(t, len(out), 200_000, "內嵌 Chart.js 後報告應大於 200 KB")
	assert.Empty(t, originscan.ExternalRefs(out))
	for _, host := range []string{"fonts.googleapis.com", "fonts.gstatic.com", "cdn.jsdelivr.net", "unpkg.com"} {
		assert.NotContains(t, out, host)
	}
}

// 內嵌的 JS 若含 </script 會提早關掉標籤,後面的程式碼變成頁面文字。
// 開標籤與關標籤數量必須一致,且只有預期的兩段(Chart.js 本體與報告自己的腳本)。
func TestWriteHTML_InlineScriptsAreNotTruncated(t *testing.T) {
	lower := strings.ToLower(renderReport(t))

	opens := strings.Count(lower, "<script")
	closes := strings.Count(lower, "</script")

	assert.Equal(t, 2, opens)
	assert.Equal(t, opens, closes)
}
