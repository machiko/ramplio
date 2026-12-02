# Showcase Post 1: Show HN & Reddit (`r/golang` / `r/devops`) Launch Pack

> Ready-to-paste drafts written specifically for technical communities (no marketing fluff, concrete engineering trade-offs, honest caveats). Every command and measurement below is verified against Ramplio `v3.7.2`.

---

## Option A: Show HN

- **Title**: `Show HN: Ramplio – Paste a URL or cURL to find your API's safe RPS ceiling (Go)`
- **URL**: `https://github.com/machiko/ramplio` (or `https://machiko.github.io/ramplio/`)

### Founder Comment (post immediately after submitting)

Hi HN! I built Ramplio (`brew install machiko/tap/ramplio`), a single-binary HTTP/SSE/WebSocket load testing and capacity discovery tool in Go.

Most days before a release, I didn't want to write a k6 script or click through JMeter just to test an authenticated endpoint—but `hey`/`oha` made me guess concurrency and only dumped raw percentiles without telling me where the service actually started saturating.

So Ramplio focuses on four things:

1. **Zero-boilerplate entry to CI gate**: Run `ramplio https://...` or pipe Chrome DevTools "Copy as cURL" (`pbpaste | ramplio -`). It probes geometrically to find the safe RPS ceiling, blocks accidental write-method floods (`POST`/`PUT`/`DELETE` default to 1 pre-flight probe unless `--allow-write` is set), and exports a CI-ready YAML scenario (`--save-scenario`) with tokens rewritten to `{{env "RAMPLIO_H_..."}}`.
2. **Self-verifying accuracy (`ramplio verify`)**: Instead of claiming "our numbers match k6" (which fails silently if both suffer from the same flaw), `ramplio verify` spins up a local target with a deterministic latency distribution and asserts that measured HDR percentiles fall within tolerance—exiting `1` on undercut or drift. Rate mode (`--rps`) uses fixed-schedule dispatching and reports both server latency and Coordinated Omission–corrected user latency, plus generator health (dropped samples, GC pause share, schedule shortfall).
3. **Modern streaming & bottleneck attribution**: Native `stream: sse` measures TTFT (first body chunk, distinct from HTTP header TTFB) with `ttft_p95_ms` thresholds and CO correction. In rate mode, `--observe` queries Jaeger or Tempo to compare per-operation p95 between ramp and peak windows—explicitly reporting "insufficient data" or "uniform saturation" rather than guessing a culprit.
4. **Fully local, offline, zero telemetry**: The embedded Vue 3 + Chart.js live dashboard (`--dashboard`) binds `127.0.0.1` by default, bundles all JS/SVG assets in `embed.FS` under strict same-origin CSP (`connect-src 'self'`), and generates self-contained offline HTML reports.

**Honest caveats / what's missing today:**
- CLI terminal output and dashboard copy are currently in Traditional Chinese (`zh-TW`)—flags, YAML, JSON, and the English README/landing page are in English, and proper English CLI/UI i18n is next on my list.
- No gRPC support yet (HTTP, SSE, and persistent WebSockets only).
- YAML DSL is great for 80% of API flows (captures, `if` AST expressions, CSV data files, setup/teardown), but if you need custom crypto signing or complex state machines, k6/Locust are still better fits.

Would love feedback on the measurement methodology (`docs/accuracy.md`), the fixed-schedule CO model, or anything that feels missing for daily backend/SRE use.

---

## Option B: Reddit (`r/golang` or `r/devops`)

- **Title (`r/golang`)**: `I built Ramplio in Go: a single-binary, offline load tester that verifies its own latency math (HDR, Coordinated Omission, SSE TTFT)`
- **Title (`r/devops`)**: `Ramplio: Paste a URL or Copy-as-cURL to find your API's safe RPS ceiling and export a CI gate (Go, single offline binary)`

### Post Body

I've been building **Ramplio**, an open-source HTTP/SSE/WebSocket load testing and capacity discovery tool written in Go (`v3.7.2`, MIT):

- GitHub: https://github.com/machiko/ramplio
- Static overview page: https://machiko.github.io/ramplio/
- Install: `brew install machiko/tap/ramplio` or `go install github.com/machiko/ramplio/v3/cmd/ramplio@latest`

### What makes it different from `hey` / `oha` / `k6`

- **Paste cURL → find safe RPS → export CI scenario**:
  ```bash
  pbpaste | ramplio -                              # Probe safe ceiling directly from DevTools Copy as cURL
  ramplio discover --url https://api.example.com/me \
    -H "Authorization: Bearer $TOKEN" \
    --save-scenario smoke.yaml                     # Exports YAML with {{env "RAMPLIO_H_AUTHORIZATION"}}
  ```
  Write methods (`POST`/`PUT`/`PATCH`/`DELETE`, including implicit `--data-raw`) default to a single pre-flight probe unless `--allow-write` is passed.

- **Ground-truth self-verification (`ramplio verify`)**:
  Instead of benchmarking against another load tester, `ramplio verify` injects a known latency distribution into an in-process mock server and asserts HDR percentiles match:
  ```text
  Injected: fixed 50ms | Load: 10 VU × 3s | Tolerance: ±20ms
    p50  50ms -> 51ms ✓
    p90  50ms -> 52ms ✓
    p95  50ms -> 53ms ✓
    p99  50ms -> 64ms ✓
  ```
  An undercut (measured < injected) is treated as the most severe failure—it can only be a measurement bug.

- **Go concurrency & hot-path details that might interest `r/golang`**:
  - **Lock-free metrics hot path**: VU goroutines push `metrics.Sample` onto a buffered channel drained by a single aggregator goroutine owning the HDR histograms—no mutex contention distorting measured latencies.
  - **Fixed-schedule rate dispatcher**: Originally used a token bucket (`burst=1`), which silently delivered only 72–79% of target RPS at 2,000–4,000 RPS due to timer wake-up overshoot. Switching to fixed-schedule timestamps (`start + n * interval`) brought delivery to ~99%, while keeping queue delay visible via Coordinated Omission–corrected latency.
  - **Minimal binary bloat**: Hand-rolled OTLP/HTTP JSON export (+18 KB instead of pulling in the full OTel Go SDK) and `embed.FS` vendored Vue + Chart.js (SHA-256 pinned, zero external CDNs/fonts, strict same-origin CSP, fully offline).
  - **SSE TTFT & persistent WebSockets**: Native `stream: sse` records time to first body chunk (with `ttft_p95_ms` thresholds and cross-worker HDR merging); `ws_mode: persistent` keeps per-VU connections alive (~180µs → ~24µs per local exchange).

**Current limitations (being upfront):**
- Terminal and dashboard UI text is currently in Traditional Chinese (`zh-TW`); flags, YAML, JSON, README, and website are in English, and English CLI/UI i18n is planned next.
- No gRPC yet.

Happy to answer questions about the Go concurrency model, HDR histogram merging across distributed workers, or CO-corrected TTFT!

---

## Pre-Post Checklist

- [ ] Confirm `https://machiko.github.io/ramplio/` loads cleanly in an incognito browser (check both EN and zh-TW).
- [ ] Confirm `brew install machiko/tap/ramplio && ramplio --version` prints `3.7.2`.
- [ ] For Show HN: submit on a weekday morning US Pacific Time (e.g., 8:00–10:00 AM PT / 23:00–01:00 Taipei time) and stay online for 2–3 hours to answer technical comments.
