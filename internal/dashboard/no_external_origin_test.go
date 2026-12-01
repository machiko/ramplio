package dashboard

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/webassets/originscan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 守門:儀表板要能完全離線使用,內嵌模板不得從任何外部 origin 載入資源
// (script src、link href、img src、CSS url()、@import)。新增模板也會自動納入。
func TestTemplates_LoadNoResourceFromExternalOrigin(t *testing.T) {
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

// 圖示改用內嵌 SVG,不得再依賴 Material Symbols 圖示字型。
func TestTemplates_DoNotUseIconFont(t *testing.T) {
	html := strings.ToLower(string(dashboardHTML))

	assert.NotContains(t, html, "material-symbols")
	assert.NotContains(t, html, "material symbols")
}
