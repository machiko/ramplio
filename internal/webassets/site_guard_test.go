package webassets_test

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/webassets/originscan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 介紹頁(site/,由 .github/workflows/pages.yml 部署)的守門測試:零外部 origin、
// 嚴格 CSP 不需要 unsafe-inline/unsafe-eval、不用 innerHTML 這類會解析 HTML 的 API。
const siteDir = "../../site"

func readSiteFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(siteDir + "/" + name)
	require.NoError(t, err)
	return string(b)
}

func TestSite_LoadsNoResourceFromExternalOrigin(t *testing.T) {
	site := os.DirFS(siteDir)
	scanned := 0

	err := fs.WalkDir(site, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		content, err := fs.ReadFile(site, path)
		if err != nil {
			return err
		}
		scanned++
		assert.Empty(t, originscan.ExternalRefs(string(content)), "%s 從外部 origin 載入資源", path)
		return nil
	})

	require.NoError(t, err)
	assert.GreaterOrEqual(t, scanned, 3, "site/ 至少要有 index.html、style.css、app.js")
}

func TestSite_DeclaresStrictCSP(t *testing.T) {
	html := readSiteFile(t, "index.html")
	m := regexp.MustCompile(`<meta http-equiv="Content-Security-Policy" content="([^"]+)">`).FindStringSubmatch(html)
	require.NotNil(t, m, "index.html 要有 meta CSP")

	// 逐字比對:用 Contains 的話 `script-src 'self' blob:` 之類的放寬也會過
	assert.Equal(t, "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
		"connect-src 'none'; font-src 'self'; object-src 'none'; base-uri 'self'", m[1])
	assert.Less(t, strings.Index(html, "Content-Security-Policy"), strings.Index(html, "<link"), "CSP 要在任何資源載入之前宣告")
}

// 嚴格 CSP 下內嵌程式碼與樣式都會被擋,所以頁面一律不能依賴它們。
func TestSite_HTMLHasNoInlineScriptStyleOrHandlers(t *testing.T) {
	html := readSiteFile(t, "index.html")

	for _, m := range regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`).FindAllStringSubmatch(html, -1) {
		assert.Contains(t, m[1], "src=", "script 一律外部檔案")
		assert.Empty(t, strings.TrimSpace(m[2]), "script 標籤內不得有程式碼")
	}
	assert.NotRegexp(t, `(?i)<style\b`, html)
	assert.NotRegexp(t, `(?i)\sstyle\s*=`, html)
	assert.NotRegexp(t, `(?i)\son[a-z]+\s*=`, html)
	assert.NotContains(t, strings.ToLower(html), "javascript:")
}

// 文字更新只用 textContent,不用任何會把字串當 HTML 或程式碼解析的 API。
func TestSite_ScriptAvoidsHTMLParsingAndEvalAPIs(t *testing.T) {
	js := readSiteFile(t, "app.js")

	for _, banned := range []string{
		"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write",
		"eval(", "new Function", "setTimeout('", `setTimeout("`, "createContextualFragment",
		"document.cookie", "localStorage", "sessionStorage", "fetch(", "XMLHttpRequest", "sendBeacon",
		"new WebSocket", "new Worker", "import(", "window.open",
		// 嚴格 style-src 下 setAttribute('style') 會被擋;樣式一律寫在 style.css
		"setAttribute('style'", `setAttribute("style"`, "cssText", "insertRule", "adoptedStyleSheets",
	} {
		assert.NotContains(t, js, banned)
	}
	assert.Contains(t, js, ".textContent")
}

// 外連一律帶 rel="noopener noreferrer",不洩漏來源頁也不讓對方取得 window.opener。
// 每個 <a> 都要用雙引號的 href,外連(含 //host 協定相對網址)才不會因寫法不同而漏檢。
func TestSite_ExternalLinksHaveNoopenerNoreferrer(t *testing.T) {
	html := readSiteFile(t, "index.html")
	anchors := regexp.MustCompile(`(?is)<a\b[^>]*>`).FindAllString(html, -1)
	hrefRe := regexp.MustCompile(`\shref="([^"]*)"`)
	relRe := regexp.MustCompile(`\srel="([^"]*)"`)

	external := 0
	for _, a := range anchors {
		href := hrefRe.FindStringSubmatch(a)
		require.NotNil(t, href, "<a> 的 href 要用雙引號:%s", a)
		target := strings.ToLower(strings.TrimSpace(href[1]))
		if !strings.HasPrefix(target, "http:") && !strings.HasPrefix(target, "https:") && !strings.HasPrefix(target, "//") {
			continue
		}
		external++
		rel := relRe.FindStringSubmatch(a)
		require.NotNil(t, rel, "外連缺 rel:%s", a)
		tokens := strings.Fields(rel[1])
		assert.Contains(t, tokens, "noopener", a)
		assert.Contains(t, tokens, "noreferrer", a)
	}
	assert.NotZero(t, external, "頁尾至少有 GitHub 與 Sponsors 外連")
}

// 英文與繁中字典的 key 集合要完全相同,且 HTML 與 JS 用到的每個 key 都要有定義,
// 否則切換語言會漏字,或 t() 回傳 undefined 把 "undefined" 寫進畫面。
func TestSite_EveryI18nKeyHasBothTranslations(t *testing.T) {
	html := readSiteFile(t, "index.html")
	js := readSiteFile(t, "app.js")
	en, zh := i18nDictKeys(t, js)

	assert.Equal(t, en, zh, "en 與 zh-TW 的 key 集合要相同")

	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`data-i18n(?:-aria)?="([^"]+)"`).FindAllStringSubmatch(html, -1) {
		used[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`\bt\('([a-z0-9.]+)'\s*[,)]`).FindAllStringSubmatch(js, -1) {
		used[m[1]] = true
	}
	// 以字串串接組出的 key(status.<狀態>、btn.<播放狀態>)要逐一列出
	for _, k := range []string{"status.probing", "status.pass", "status.warn", "status.fail", "btn.play", "btn.pause"} {
		used[k] = true
	}
	require.NotEmpty(t, used)
	for k := range used {
		assert.True(t, en[k], "key %s 沒有定義", k)
	}
	for k := range en {
		assert.True(t, used[k], "key %s 沒有任何地方使用(孤兒 key)", k)
	}
}

// 安裝分頁只提供目前就裝得到的方式:直接下載執行檔(預設)、go install,Homebrew 標示即將推出。
func TestSite_InstallTabsAreBinaryGoAndHomebrew(t *testing.T) {
	html := readSiteFile(t, "index.html")
	tabs := regexp.MustCompile(`(?s)<button[^>]*role="tab"[^>]*\bid="([^"]+)"[^>]*aria-selected="(true|false)"`).FindAllStringSubmatch(html, -1)

	ids := make([]string, 0, len(tabs))
	var selected []string
	for _, m := range tabs {
		ids = append(ids, m[1])
		if m[2] == "true" {
			selected = append(selected, m[1])
		}
	}
	assert.Equal(t, []string{"tab-dl", "tab-go", "tab-brew"}, ids)
	assert.Equal(t, []string{"tab-dl"}, selected, "預設選取直接下載")
	assert.Regexp(t, `id="panel-dl" aria-labelledby="tab-dl">`, html, "預設分頁的面板不得 hidden")
	assert.Regexp(t, `id="panel-go" aria-labelledby="tab-go" hidden>`, html)
	assert.Regexp(t, `id="panel-brew" aria-labelledby="tab-brew" hidden>`, html)
}

// 不提供 Docker 映像,介紹頁不得出現任何 Docker 安裝方式或字眼。
func TestSite_HasNoDockerReferences(t *testing.T) {
	for _, name := range []string{"index.html", "style.css", "app.js"} {
		assert.NotContains(t, strings.ToLower(readSiteFile(t, name)), "docker", name)
	}
}

// i18nDictKeys 取出 app.js 裡 I18N 的 en 與 'zh-TW' 兩個區塊各自定義的 key;同一區塊內重複定義直接判失敗。
func i18nDictKeys(t *testing.T, js string) (map[string]bool, map[string]bool) {
	t.Helper()
	enStart := strings.Index(js, "\n    en: {")
	zhStart := strings.Index(js, "\n    'zh-TW': {")
	end := strings.Index(js, "\n  };")
	require.True(t, enStart >= 0 && enStart < zhStart && zhStart < end, "找不到 I18N 的 en 與 zh-TW 區塊")

	keyRe := regexp.MustCompile(`(?m)^\s+'([a-z0-9.]+)':`)
	collect := func(block string) map[string]bool {
		keys := map[string]bool{}
		for _, m := range keyRe.FindAllStringSubmatch(block, -1) {
			assert.False(t, keys[m[1]], "key %s 重複定義", m[1])
			keys[m[1]] = true
		}
		return keys
	}
	return collect(js[enStart:zhStart]), collect(js[zhStart:end])
}
