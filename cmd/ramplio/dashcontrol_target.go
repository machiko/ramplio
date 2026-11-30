package main

// dashController 的目標解析面:首頁輸入框的網址/curl 解析與寫入守門。
// 解析與寫入判定和 CLI 同一套(curlparse、targetFromCurl、isSafeMethod)。

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/machiko/ramplio/v3/internal/curlparse"
	"github.com/machiko/ramplio/v3/internal/dashboard"
)

// invalidf 產生包住 dashboard.ErrInvalidRequest 的錯誤(handler 對應 400)。
// 訊息給使用者看,呼叫端不得把 header 值或 body 放進去。
func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", dashboard.ErrInvalidRequest, fmt.Sprintf(format, args...))
}

// ParseTarget 解析首頁貼上的網址或整段 curl。
func (c *dashController) ParseTarget(input string) (dashboard.TargetPreview, error) {
	text := strings.TrimSpace(input)
	if text == "" {
		return dashboard.TargetPreview{}, invalidf("請貼上網址或 curl 指令")
	}
	if !looksLikeCurl(text) {
		if urlErr := checkHTTPURL(text); urlErr != nil {
			return dashboard.TargetPreview{}, invalidf("看不懂這段輸入:請貼上 http(s) 網址或 curl 指令(%v)", urlErr)
		}
		return newTargetPreview(http.MethodGet, text, nil, nil, nil, false), nil
	}

	parsed, err := curlparse.Parse(text)
	if err != nil {
		return dashboard.TargetPreview{}, invalidf("解析 curl 失敗:%v", err)
	}
	target := targetFromCurl(parsed)
	req := target.Request
	if urlErr := checkHTTPURL(req.URL); urlErr != nil {
		return dashboard.TargetPreview{}, invalidf("curl 裡的網址無法使用:%v", urlErr)
	}
	return newTargetPreview(req.Method, req.URL, req.Headers, req.Body, target.Warnings, target.Uncertain), nil
}

func newTargetPreview(method, rawURL string, headers map[string]string, body []byte, warnings []string, uncertain bool) dashboard.TargetPreview {
	return dashboard.TargetPreview{
		Method:     method,
		URL:        rawURL,
		DisplayURL: maskURLForDisplay(rawURL),
		Headers:    headers,
		Body:       string(body),
		BodyBytes:  len(body),
		Warnings:   warnings,
		IsWrite:    isWriteRequest(method, headers),
		Uncertain:  uncertain,
	}
}

// looksLikeCurl 判斷輸入的第一個字是不是 curl(大小寫不拘)。
func looksLikeCurl(text string) bool {
	first, _, _ := strings.Cut(text, " ")
	first, _, _ = strings.Cut(first, "\n")
	first, _, _ = strings.Cut(first, "\t")
	return strings.EqualFold(first, "curl")
}

// checkHTTPURL 只接受帶主機的 http/https 網址。錯誤訊息不含網址本身(可能帶憑證)。
func checkHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("網址格式不對")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("只支援 http:// 或 https:// 開頭的網址")
	}
	if u.Host == "" {
		return errors.New("網址缺少主機名稱")
	}
	return nil
}

// isWriteRequest 是 GUI 的寫入判定,與 CLI 相同:方法不是 GET/HEAD/OPTIONS,
// 或 header 帶方法覆寫(例如 GET + X-HTTP-Method-Override: DELETE)。
func isWriteRequest(method string, headers map[string]string) bool {
	return !isSafeMethod(method) || curlparse.HasMethodOverride(headers)
}

// resolveDashMethod 把 GUI 送來的方法正規化:空白時與 CLI 相同,
// 有 body 預設 POST、否則 GET。
func resolveDashMethod(method, body string) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	switch {
	case m != "":
		return m
	case body != "":
		return http.MethodPost
	}
	return http.MethodGet
}

// checkWriteAllowed 是後端的寫入守門:寫入型請求沒有使用者勾選確認(allowWrite)
// 就拒絕,且呼叫端必須在送出任何請求之前呼叫。
func checkWriteAllowed(method string, headers map[string]string, allowWrite bool) error {
	if allowWrite || !isWriteRequest(method, headers) {
		return nil
	}
	if !isSafeMethod(method) {
		return invalidf("%s 可能會改動資料:請勾選「我了解這會對目標送出大量寫入請求」後再開跑", method)
	}
	return invalidf("header 帶有方法覆寫(%s),伺服器可能當成寫入處理:請勾選確認後再開跑",
		strings.Join(curlparse.MethodOverrideHeaderNames(headers), "、"))
}

// validateHeaders 檢查 GUI 送來的 header:名稱是 RFC 9110 token、值不含控制字元
// (tab 除外,與 golang.org/x/net/http/httpguts 的規則相同;go.mod 沒有 x/net,
// 不為此新增相依),且名稱不分大小寫不得重複。錯誤訊息只寫名稱,不寫值。
func validateHeaders(headers map[string]string) error {
	seen := make(map[string]string, len(headers))
	for _, name := range sortedHeaderNames(headers) {
		if !isHeaderToken(name) {
			return invalidf("header 名稱 %q 格式不對:只能用英數與 !#$%%&'*+-.^_`|~,不能有空白或冒號", name)
		}
		if !isHeaderValue(headers[name]) {
			return invalidf("header %s 的值含換行或控制字元", name)
		}
		lower := strings.ToLower(name)
		if prev, dup := seen[lower]; dup {
			return invalidf("header %s 與 %s 重複(名稱不分大小寫)", prev, name)
		}
		seen[lower] = name
	}
	return nil
}

func sortedHeaderNames(headers map[string]string) []string {
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// isHeaderToken:非空,且每個字元都是 RFC 9110 的 tchar。
func isHeaderToken(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isTokenChar(name[i]) {
			return false
		}
	}
	return true
}

func isTokenChar(b byte) bool {
	switch {
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", b) >= 0
}

// isHeaderValue:不含 CTL(0x00–0x1F、0x7F),水平 tab 例外;obs-text(>=0x80)允許。
func isHeaderValue(v string) bool {
	for i := 0; i < len(v); i++ {
		b := v[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return false
		}
	}
	return true
}
