package originscan_test

import (
	"testing"

	"github.com/machiko/ramplio/v3/internal/webassets/originscan"
	"github.com/stretchr/testify/assert"
)

// 每一種資源載入寫法都要被抓到,含大小寫混用與協定相對網址。
func TestExternalRefs_FlagsEveryResourceLoadingForm(t *testing.T) {
	cases := map[string]string{
		"script src":        `<script src="https://unpkg.com/vue@3.5/dist/vue.global.prod.js"></script>`,
		"link href":         `<link href="https://fonts.googleapis.com/css2?family=Roboto" rel="stylesheet">`,
		"link preconnect":   `<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>`,
		"img src":           `<img alt="x" src='http://example.com/a.png'>`,
		"protocol relative": `<script src=//cdn.example.com/x.js></script>`,
		"uppercase scheme":  `<SCRIPT SRC="HTTPS://cdn.example.com/x.js"></SCRIPT>`,
		"css url":           `.a { background: url("https://example.com/bg.png"); }`,
		"css url unquoted":  `.a { background: url(//example.com/bg.png); }`,
		"css import string": `@import "https://fonts.googleapis.com/css2?family=Roboto";`,
		"css import url":    `@import url(https://fonts.googleapis.com/css2?family=Roboto);`,
		"iframe src":        `<iframe src="https://ads.example.com/"></iframe>`,
		"source src":        `<video><source src="https://example.com/v.mp4"></video>`,
		"base href":         `<base href="https://evil.example.com/">`,
		"slash separator":   `<img/src="https://example.com/a.png">`,
		"img srcset":        `<img src="/a.png" srcset="/a.png 1x, https://example.com/a@2x.png 2x">`,
		"link imagesrcset":  `<link rel="preload" as="image" imagesrcset="https://example.com/a.png 1x">`,
		"svg use href":      `<svg><use href="https://example.com/sprite.svg#i"></use></svg>`,
		"svg image xlink":   `<svg><image xlink:href="//example.com/a.png"/></svg>`,
		"form action":       `<form action="https://example.com/collect" method="post"></form>`,
		"meta refresh":      `<meta http-equiv="refresh" content="0; url=https://example.com/">`,
		"gt inside value":   `<img alt="a > b" src="https://example.com/a.png">`,
		"css image-set":     `.a { background: image-set("https://example.com/a.png" 1x); }`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			refs := originscan.ExternalRefs(src)

			assert.Len(t, refs, 1, "應抓到 1 個外部載入:%s", src)
		})
	}
}

// 同源路徑、data: URI、導覽連結與輸入框範例文字都不是資源載入,不得誤報。
func TestExternalRefs_IgnoresSameOriginAndNonLoadingText(t *testing.T) {
	src := `
<script src="/assets/vue.global.prod.js"></script>
<link rel="icon" href="data:image/svg+xml,%3Csvg%3E%3C/svg%3E">
<img src="data:image/png;base64,AAAA">
<a href="https://github.com/machiko/ramplio">GitHub</a>
<input placeholder="https://example.com/api/health">
<svg viewBox="0 -960 960 960"><path d="M0 0"/></svg>
<style>.a { background: url(data:image/svg+xml;base64,AAAA); } .b { mask: url('#m'); }</style>
<script>const u = 'https://example.com/'; fetch('/api/run');</script>
`
	refs := originscan.ExternalRefs(src)

	assert.Empty(t, refs)
}

// 回報內容要帶出外部網址本身,失敗訊息才看得出是哪一行。
func TestExternalRefs_ReportsTheOffendingURL(t *testing.T) {
	refs := originscan.ExternalRefs(`<script src="https://cdn.jsdelivr.net/npm/chart.js@4.4.0/dist/chart.umd.min.js"></script>`)

	assert.Equal(t, []string{"https://cdn.jsdelivr.net/npm/chart.js@4.4.0/dist/chart.umd.min.js"}, refs)
}
