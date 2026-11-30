package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/machiko/ramplio/v3/internal/reporter"
	"github.com/machiko/ramplio/v3/internal/scenarios"
)

// preflightTimeout caps the single probe request so a hung target can't stall
// startup for long. A variable only so tests can shorten it: tests overwrite
// it, so tests in this package must not run in parallel (no t.Parallel).
var preflightTimeout = 8 * time.Second

// preflightTarget decides what single request to probe before a full run.
// Returns ok=false when there's nothing safe to probe (e.g. the target URL is
// templated and can't be rendered without full run context).
func preflightTarget(scenarioFile, rawURL, method string) (probeURL, probeMethod string, ok bool) {
	if rawURL != "" {
		return rawURL, methodOrGet(method), true
	}
	if scenarioFile == "" {
		return "", "", false
	}
	sc, err := scenarios.ParseFile(scenarioFile)
	if err != nil || len(sc.Steps) == 0 {
		return "", "", false
	}
	first := sc.Steps[0]
	// Templated URLs (e.g. {{base}}/path) need the full variable context the
	// engine builds at runtime; probing the raw string would be a false alarm.
	if first.URL == "" || strings.Contains(first.URL, "{{") {
		return "", "", false
	}
	return first.URL, methodOrGet(first.Method), true
}

func methodOrGet(m string) string {
	if m == "" {
		return "GET"
	}
	return m
}

// runPreflight fires one probe request and, if it fails because the target is
// unreachable (DNS / connection refused / TLS), prints a plain-language
// explanation to w and returns a non-nil error so the caller can abort. Slow
// targets, timeouts and HTTP error codes do NOT abort — the service is reachable
// and the user may legitimately want to measure those.
//
// req is sent as-is (headers and body included) so a write-type probe gets the
// same auth / content-type as the real traffic instead of a misleading 401/415.
//
// Only `run` has --no-preflight, so only runPreflight offers it as a way out.
func runPreflight(ctx context.Context, w io.Writer, cfg protocols.HTTPConfig, req protocols.Request) error {
	_, err := preflightOnce(ctx, w, cfg, req, true)
	return err
}

// preflightOnce is runPreflight that also returns the raw result, so a caller
// can tell whether the request actually reached the target. offerSkip adds the
// --no-preflight hint; pass true only from commands that have that flag.
func preflightOnce(ctx context.Context, w io.Writer, cfg protocols.HTTPConfig, req protocols.Request, offerSkip bool) (protocols.Result, error) {
	rep, err := measurePreflight(ctx, cfg, req, preflightTimeout)
	if err != nil {
		return rep.Result, err
	}
	return rep.Result, printPreflightReport(w, rep, offerSkip)
}

// preflightOutcome classifies a single probe for both the CLI text and the GUI panel.
type preflightOutcome string

const (
	// preflightPass: the target answered with an HTTP status (any code).
	preflightPass preflightOutcome = "pass"
	// preflightNoResponse: reachable but silent (timeout / reset) — still runnable.
	preflightNoResponse preflightOutcome = "no_response"
	// preflightUnreachable: DNS / connection refused / TLS — the target can't be reached.
	preflightUnreachable preflightOutcome = "unreachable"
)

// preflightReport is the structured result of one probe. ProbeURL is already
// masked for display; the request itself was sent unmodified.
type preflightReport struct {
	Outcome  preflightOutcome
	ProbeURL string
	Kind     metrics.ErrorKind
	Timeout  time.Duration
	Result   protocols.Result
	Trace    protocols.Trace
}

// measurePreflight fires one probe request (headers and body included) and
// classifies it. It prints nothing. The only error is an interrupted ctx: the
// result then says nothing about the target.
func measurePreflight(ctx context.Context, cfg protocols.HTTPConfig, req protocols.Request, timeout time.Duration) (preflightReport, error) {
	cfg.RequestTimeout = timeout
	exec := protocols.NewHTTPExecutor(cfg)
	defer exec.CloseIdleConnections()

	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	rep := preflightReport{
		ProbeURL: maskURLForDisplay(req.URL), // display only; req is sent unmodified
		Timeout:  timeout,
	}
	rep.Result, rep.Trace = exec.ExecuteTraced(pctx, req)
	if ctxErr := ctx.Err(); ctxErr != nil {
		// Interrupted (Ctrl-C) while probing: the result says nothing about
		// the target, so stop instead of reporting it and carrying on.
		return rep, fmt.Errorf("預檢被中斷：%w", ctxErr)
	}
	rep.Kind = metrics.ClassifyError(rep.Result.Error, rep.Result.StatusCode)
	switch {
	case reporter.IsReachabilityFailure(rep.Kind):
		rep.Outcome = preflightUnreachable
	case rep.Result.StatusCode == 0:
		rep.Outcome = preflightNoResponse
	default:
		rep.Outcome = preflightPass
	}
	return rep, nil
}

// printPreflightReport writes the CLI text for rep and returns a non-nil error
// only when the target is unreachable (the caller aborts).
func printPreflightReport(w io.Writer, rep preflightReport, offerSkip bool) error {
	switch rep.Outcome {
	case preflightNoResponse:
		// Reachable but silent (timeout / reset): not a pass, and the
		// breakdown would be all "—", so say plainly what happened.
		printPreflightNoResponse(w, rep.ProbeURL, rep.Kind, rep.Timeout)
		return nil
	case preflightPass:
		// Reachable: surface where the single probe's time went, so the user can
		// see what the tool measures (DNS / 連線 / TLS / 首位元組) before the run.
		printPreflightBreakdown(w, rep.ProbeURL, rep.Result, rep.Trace)
		return nil
	}

	title, cause, action, ok := reporter.ExplainErrorKind(rep.Kind)
	if !ok {
		return nil
	}
	fmt.Fprintf(w, "\n✗ 預檢沒過：%s\n", title)
	fmt.Fprintf(w, "  目標：%s\n", rep.ProbeURL)
	fmt.Fprintf(w, "  %s\n", cause)
	fmt.Fprintf(w, "  → 建議：%s\n", action)
	if offerSkip {
		fmt.Fprintln(w, "  （確定要照跑可加 --no-preflight 略過這項檢查）")
	}
	return fmt.Errorf("預檢失敗：目標無法連線（%s）", rep.Kind)
}

// printPreflightNoResponse reports a probe that reached the target but got no
// HTTP response. The run still goes ahead: a slow service is worth measuring.
func printPreflightNoResponse(w io.Writer, probeURL string, kind metrics.ErrorKind, timeout time.Duration) {
	if kind == metrics.ErrKindTimeout {
		fmt.Fprintf(w, "\n⚠ 預檢逾時：%s 內沒有回應（目標：%s），照樣開始測試\n", timeout, probeURL)
		return
	}
	fmt.Fprintf(w, "\n⚠ 預檢沒有收到回應（%s，目標：%s），照樣開始測試\n", kind, probeURL)
}

// printPreflightBreakdown shows the single probe's latency split into connection
// phases — pure measurement transparency, computed from one diagnostic request
// (never the load hot path).
func printPreflightBreakdown(w io.Writer, probeURL string, res protocols.Result, tr protocols.Trace) {
	fmt.Fprintf(w, "\n✓ 預檢通過：%s（HTTP %d，總共 %s）\n", probeURL, res.StatusCode, fmtMs(tr.Total))
	if tr.Reused {
		fmt.Fprintln(w, "  連線分解：沿用既有連線（免去 DNS／連線／TLS）")
		fmt.Fprintf(w, "    首位元組（TTFB）：%s\n", fmtMs(tr.TTFB))
		return
	}
	fmt.Fprintln(w, "  連線分解（這一發請求的時間花在哪）：")
	fmt.Fprintf(w, "    DNS 解析：%s    連線：%s    TLS：%s    首位元組：%s\n",
		fmtMs(tr.DNS), fmtMs(tr.Connect), fmtMs(tr.TLS), fmtMs(tr.TTFB))
}

// fmtMs renders a duration in whole milliseconds, or "—" when not measured (0).
func fmtMs(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

// sensitiveQueryKeyParts: a query parameter whose name contains any of these
// (case-insensitive substring) has its value masked on screen and in saved
// files. Over-masking a harmless parameter is preferred to leaking a secret.
var sensitiveQueryKeyParts = []string{
	"token", "secret", "key", "sig", "auth", "pass", "credential", "session", "jwt", "code",
}

const maskedValue = "***"

// maskURLForDisplay hides credentials in a URL before it is printed or saved:
// the userinfo password (or the whole userinfo when there is no password), the
// values of secret-looking query parameters, and the whole fragment (OAuth
// implicit flows put access_token there). The request itself is unchanged.
func maskURLForDisplay(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "（無法解析的網址）"
	}
	userinfo := ""
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword {
			userinfo = u.User.Username() + ":" + maskedValue + "@"
		} else {
			userinfo = maskedValue + "@"
		}
		u.User = nil
	}
	hasFragment := u.Fragment != "" || u.RawFragment != "" || strings.Contains(raw, "#")
	u.Fragment, u.RawFragment = "", ""
	u.RawQuery = maskQuery(u.RawQuery)
	out := u.String()
	if userinfo != "" {
		out = strings.Replace(out, "//", "//"+userinfo, 1)
	}
	if hasFragment {
		out += "#" + maskedValue
	}
	return out
}

func isSensitiveQueryKey(name string) bool {
	lower := strings.ToLower(name)
	for _, part := range sensitiveQueryKeyParts {
		if strings.Contains(lower, part) {
			return true
		}
	}
	return false
}

func maskQuery(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	parts := strings.Split(rawQuery, "&")
	masked := make([]string, len(parts))
	for i, part := range parts {
		k, _, hasValue := strings.Cut(part, "=")
		name, err := url.QueryUnescape(k)
		if err != nil {
			name = k
		}
		if hasValue && isSensitiveQueryKey(name) {
			masked[i] = k + "=" + maskedValue
			continue
		}
		masked[i] = part
	}
	return strings.Join(masked, "&")
}

// preflightOutcomeMessage tells the user honestly what the blocked preflight
// did: a response means the server processed it (a write happened once); a
// timeout or mid-flight reset means it may have; anything else means the
// request never reached the target.
func preflightOutcomeMessage(method string, res protocols.Result) string {
	if res.StatusCode > 0 {
		return fmt.Sprintf("已送出 1 發真實 %s 預檢（伺服器已實際處理這一發，若是寫入就已經寫入一次）。", method)
	}
	switch metrics.ClassifyError(res.Error, res.StatusCode) {
	case metrics.ErrKindTimeout, metrics.ErrKindConnReset:
		return fmt.Sprintf("1 發 %s 預檢已送出但沒有收到回應（逾時或連線中斷），無法確定伺服器是否已處理（可能已寫入一次）。", method)
	}
	return "預檢沒有送達目標，沒有寫入。"
}
