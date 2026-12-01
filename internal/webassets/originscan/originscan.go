// Package originscan finds resource loads that point at an external origin in
// HTML/CSS text. It backs the "no external origin" guard tests for the
// dashboard and the HTML report: both must work fully offline, so any
// script/stylesheet/image/font loaded from another origin is a regression.
//
// Inspected positions: URL-bearing attributes on any tag (src, href, srcset,
// action, xlink:href, …), <meta http-equiv=refresh>, CSS url(), @import and
// image-set(). Navigation links (<a>/<area> href), placeholder text and string
// literals inside scripts are deliberately ignored.
package originscan

import (
	"regexp"
	"strings"
)

var (
	// tag 切割會略過引號內的內容,屬性值裡出現 ">" 不會提早截斷。
	tagRe  = regexp.MustCompile(`<([a-zA-Z][\w:-]*)((?:[^>"']|"[^"]*"|'[^']*')*)>`)
	attrRe = regexp.MustCompile(`([\w:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

	cssURLRe = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s]*))\s*\)`)
	// @import url(...) 由 cssURLRe 處理,這裡只抓字串形式,避免重複計數。
	cssImportRe   = regexp.MustCompile(`(?i)@import\s+(?:"([^"]*)"|'([^']*)')`)
	cssImageSetRe = regexp.MustCompile(`(?i)image-set\(([^)]*)\)`)
	quotedRe      = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)
	refreshURLRe  = regexp.MustCompile(`(?i)url\s*=\s*['"]?([^'"\s;]+)`)
)

// 單一網址的屬性;href 對 <a>/<area> 是導覽,不算載入。
var urlAttrs = map[string]bool{
	"src": true, "href": true, "data": true, "poster": true,
	"action": true, "formaction": true, "xlink:href": true, "background": true,
}

// 逗號分隔、每段「網址 描述」的屬性。
var srcsetAttrs = map[string]bool{"srcset": true, "imagesrcset": true}

var navigationTags = map[string]bool{"a": true, "area": true}

// ExternalRefs returns every resource URL in src that targets an external
// origin (http:, https: or protocol-relative //), grouped by kind (tag
// attributes, then CSS url(), @import and image-set()).
func ExternalRefs(src string) []string {
	var refs []string
	add := func(u string) {
		if isExternal(u) {
			refs = append(refs, u)
		}
	}
	for _, tag := range tagRe.FindAllStringSubmatch(src, -1) {
		for _, u := range tagURLs(strings.ToLower(tag[1]), tag[2]) {
			add(u)
		}
	}
	for _, re := range []*regexp.Regexp{cssURLRe, cssImportRe} {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			add(firstNonEmpty(m[1:]))
		}
	}
	for _, m := range cssImageSetRe.FindAllStringSubmatch(src, -1) {
		for _, q := range quotedRe.FindAllStringSubmatch(m[1], -1) {
			add(firstNonEmpty(q[1:]))
		}
	}
	return refs
}

// tagURLs 回傳一個 tag 上所有會被瀏覽器拿去載入的網址。
func tagURLs(tagName, attrs string) []string {
	var urls []string
	parsed := attrRe.FindAllStringSubmatch(attrs, -1)
	isRefresh := false
	for _, a := range parsed {
		if strings.EqualFold(a[1], "http-equiv") && strings.EqualFold(strings.TrimSpace(firstNonEmpty(a[2:])), "refresh") {
			isRefresh = true
		}
	}
	for _, a := range parsed {
		name, value := strings.ToLower(a[1]), firstNonEmpty(a[2:])
		switch {
		case srcsetAttrs[name]:
			urls = append(urls, srcsetURLs(value)...)
		case urlAttrs[name] && (name != "href" || !navigationTags[tagName]):
			urls = append(urls, value)
		case name == "content" && tagName == "meta" && isRefresh:
			if m := refreshURLRe.FindStringSubmatch(value); m != nil {
				urls = append(urls, m[1])
			}
		}
	}
	return urls
}

func srcsetURLs(value string) []string {
	var urls []string
	for _, candidate := range strings.Split(value, ",") {
		if fields := strings.Fields(candidate); len(fields) > 0 {
			urls = append(urls, fields[0])
		}
	}
	return urls
}

func firstNonEmpty(groups []string) string {
	for _, g := range groups {
		if g != "" {
			return g
		}
	}
	return ""
}

func isExternal(u string) bool {
	u = strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(u, "http:") || strings.HasPrefix(u, "https:") || strings.HasPrefix(u, "//")
}
