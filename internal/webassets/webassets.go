// Package webassets embeds the third-party front-end libraries used by the
// dashboard and the HTML report, so neither needs a CDN and both work fully
// offline. Each library is embedded exactly once and shared by both users to
// avoid growing the binary twice.
//
// Versions are pinned by SHA-256 in webassets_test.go; sources and licenses
// are listed in THIRD_PARTY_NOTICES.md at the repository root.
package webassets

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strings"
	"time"
)

// Pinned library versions. Change them only together with the embedded file,
// its SHA-256 in the tests and THIRD_PARTY_NOTICES.md.
const (
	VueVersion     = "3.5.46"
	ChartJSVersion = "4.4.0"
)

// URL paths the dashboard serves the libraries under.
const (
	VuePath     = "/assets/vue.global.prod.js"
	ChartJSPath = "/assets/chart.umd.min.js"
)

// VueJS is vue@3.5.46 dist/vue.global.prod.js, verbatim from npm.
//
//go:embed vue.global.prod.js
var VueJS string

// ChartJS is chart.js@4.4.0 dist/chart.umd.js (already minified upstream),
// verbatim from npm. It is inlined into HTML reports and must never contain
// a "</script" sequence; webassets_test.go guards that.
//
//go:embed chart.umd.min.js
var ChartJS string

// assetCacheControl makes the browser revalidate on every load. The URLs are
// not versioned, so a long max-age would keep a stale library after a binary
// upgrade; revalidation against the ETag is a cheap 304 on loopback.
const assetCacheControl = "no-cache"

type asset struct {
	content string
	etag    string
}

var assets = map[string]asset{
	VuePath:     newAsset(VueJS),
	ChartJSPath: newAsset(ChartJS),
}

// newAsset 由內容的 SHA-256 算出 ETag,檔案一換 ETag 就跟著變,不會跟內容脫鉤。
func newAsset(content string) asset {
	sum := sha256.Sum256([]byte(content))
	return asset{content: content, etag: `"` + hex.EncodeToString(sum[:16]) + `"`}
}

// Handler serves the embedded libraries at VuePath and ChartJSPath. Only GET
// and HEAD are allowed; any other path under it is 404. It requires no token:
// the SPA must load these scripts before it can read its token.
func Handler() http.Handler {
	return http.HandlerFunc(serveAsset)
}

func serveAsset(w http.ResponseWriter, r *http.Request) {
	a, ok := assets[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/javascript; charset=utf-8")
	h.Set("Cache-Control", assetCacheControl)
	h.Set("ETag", a.etag)
	h.Set("X-Content-Type-Options", "nosniff")
	// ServeContent 處理 If-None-Match(304)、HEAD 與 Range;strings.Reader 不複製本體。
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(a.content))
}
