package main

// dashController 的預檢面:GUI 開跑前對目標送 1 個真實請求。
// 量測與 CLI 共用 measurePreflight;驗證與寫入守門與 Start/StartDiscover 同一套。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/machiko/ramplio/v3/internal/curlparse"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/machiko/ramplio/v3/internal/reporter"
)

// Preflight 驗證輸入、套用寫入守門後送出 1 個請求(header 與 body 照實帶上)。
// 不讀寫 controller 的執行狀態,壓測進行中也能呼叫;httpCfg 建構後不再變動。
// ctx 通常是 HTTP 請求的 context:瀏覽器斷線就提前結束;逾時上限從它衍生。
func (c *dashController) Preflight(ctx context.Context, req dashboard.PreflightRequest) (dashboard.PreflightReport, error) {
	target := strings.TrimSpace(req.URL)
	if target == "" {
		return dashboard.PreflightReport{}, invalidf("請填入目標網址")
	}
	if urlErr := checkHTTPURL(target); urlErr != nil {
		return dashboard.PreflightReport{}, invalidf("網址無法使用:%v", urlErr)
	}
	if err := validateHeaders(req.Headers); err != nil {
		return dashboard.PreflightReport{}, err
	}
	method := resolveDashMethod(req.Method, req.Body)
	if err := checkWriteAllowed(method, req.Headers, req.AllowWrite); err != nil {
		return dashboard.PreflightReport{}, err
	}

	probe := protocols.Request{
		Method:  method,
		URL:     target,
		Headers: curlparse.MergeHeaders(nil, req.Headers),
		Body:    bodyBytes(req.Body),
	}
	// measurePreflight 從 ctx 衍生 preflightTimeout 上限;ctx 被取消時回錯,不回報成結果。
	rep, err := measurePreflight(ctx, c.httpCfg, probe, preflightTimeout)
	if err != nil {
		return dashboard.PreflightReport{}, fmt.Errorf("預檢沒有完成:%w", err)
	}
	return toDashPreflightReport(method, rep), nil
}

// toDashPreflightReport 只搬遮罩網址、量測數字與白話說明;不帶 header、body,
// 也不帶 rep.Result.Error(Go 的錯誤字串會含完整網址與憑證)。
func toDashPreflightReport(method string, rep preflightReport) dashboard.PreflightReport {
	out := dashboard.PreflightReport{
		Outcome:    string(rep.Outcome),
		Method:     method,
		DisplayURL: rep.ProbeURL,
		StatusCode: rep.Result.StatusCode,
		TotalMs:    durationMs(rep.Trace.Total),
		DNSMs:      durationMs(rep.Trace.DNS),
		ConnectMs:  durationMs(rep.Trace.Connect),
		TLSMs:      durationMs(rep.Trace.TLS),
		TTFBMs:     durationMs(rep.Trace.TTFB),
		Reused:     rep.Trace.Reused,
		ErrorKind:  string(rep.Kind),
		TimeoutMs:  rep.Timeout.Milliseconds(),
	}
	if rep.Outcome == preflightUnreachable {
		if title, cause, action, ok := reporter.ExplainErrorKind(rep.Kind); ok {
			out.Title, out.Cause, out.Action = title, cause, action
		}
	}
	return out
}

// durationMs 換成毫秒;有量到但不足 1ms 時回 1,避免畫面把「有量到」顯示成「沒量到」。
func durationMs(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	if ms := d.Milliseconds(); ms > 0 {
		return ms
	}
	return 1
}
