# Ramplio

**English** · [繁體中文](README.zh-TW.md) · [Website](https://machiko.github.io/ramplio/) · [Releases](https://github.com/machiko/ramplio/releases)

**Paste a URL or cURL. Find out how many users your service can actually handle.**

Ramplio is a developer-first HTTP/SSE/WebSocket load testing and capacity discovery tool written in Go. It ships as a **single offline binary** with zero runtime dependencies, zero telemetry, an embedded live web dashboard, and built-in ground-truth accuracy verification (`ramplio verify`).

```bash
ramplio https://example.com      # Automatically probe capacity and report the safe RPS ceiling
pbpaste | ramplio -              # Paste Chrome DevTools "Copy as cURL" (headers & body included)
ramplio verify                   # Verify Ramplio's own latency math against a known delay distribution
```

> **UI Language Note**: CLI output and the embedded web dashboard currently render copy in Traditional Chinese (`zh-TW`); all CLI flags, YAML scenario fields, JSON outputs, and core docs work identically across locales, and English CLI/UI i18n is planned for a future release.

---

## Quick Navigation

- [Why Ramplio](#why-ramplio)
- [Installation](#installation)
- [30-Second Quickstart](#30-second-quickstart)
- [Capacity Discovery & cURL Entry](#capacity-discovery--curl-entry)
- [Measurement Credibility](#measurement-credibility)
- [YAML Scenarios, SSE TTFT & WebSocket](#yaml-scenarios-sse-ttft--websocket)
- [Regression Gating & Bottleneck Attribution](#regression-gating--bottleneck-attribution)
- [Offline Live Web Dashboard](#offline-live-web-dashboard)
- [Distributed Mode & Observability](#distributed-mode--observability)
- [Architecture & Docs](#architecture--docs)

---

## Why Ramplio

Most load testers sit at two extremes: simple single-URL benchmarkers (`hey`, `oha`, `Vegeta`) that make you guess concurrency and dump raw histograms, or heavy scripting suites (`k6`, `JMeter`) that make you write JavaScript or configure XML just to test an authenticated endpoint.

Ramplio targets the daily engineering workflow between them:

- **30 seconds from URL/cURL to CI gate**: Paste a URL or Chrome DevTools `Copy as cURL` → auto-discover the safe RPS ceiling → export a credential-safe YAML scenario with `--save-scenario` → fail CI on regressions.
- **Verifiable accuracy, not "benchmarks vs k6"**: `ramplio verify` injects a deterministic latency distribution and asserts that measured HDR percentiles match mathematically. Rate mode reports both **server latency** and **Coordinated Omission–corrected user latency**.
- **Built for modern streaming APIs**: Native `stream: sse` **TTFT (Time To First Token)** measurement with `ttft_p95_ms` thresholds and CO correction, plus persistent per-VU WebSocket sessions (`ws_mode: persistent`).
- **Answers "did it regress?" and "what broke?"**: Automatic run history (`.ramplio/runs/`) with `ramplio compare` dual-threshold gating, plus `--observe` Jaeger/Tempo trace correlation that points to the degrading operation (and honestly reports "insufficient data" instead of guessing).
- **100% local, offline, and zero telemetry**: Single Go binary. Both the live web dashboard (Vue 3 + Chart.js vendored in `embed.FS` with strict same-origin CSP) and downloaded HTML reports load **zero external CDNs, fonts, or scripts**.

---

## Installation

**Homebrew (macOS & Linux, recommended):**

```bash
brew install machiko/tap/ramplio
```

**Prebuilt Binaries:** Download the single static binary for macOS (`arm64`/`amd64`), Linux (`amd64`/`arm64`), or Windows (`amd64`) from [GitHub Releases](https://github.com/machiko/ramplio/releases). Unzip and run—no runtime dependencies.

**Go Install (requires Go 1.25+):**

```bash
go install github.com/machiko/ramplio/v3/cmd/ramplio@latest
```

**Build from Source:**

```bash
git clone https://github.com/machiko/ramplio.git
cd ramplio
make install         # Builds and installs to ~/.local/bin/ramplio
```

---

## 30-Second Quickstart

```bash
# 1. Verify Ramplio's measurement accuracy on your machine
ramplio verify

# 2. Discover an endpoint's safe RPS ceiling (no VU/RPS guesswork)
ramplio https://api.example.com/health

# 3. Fixed-VU or fixed-RPS one-liner
ramplio run --url https://api.example.com/health --vus 20 --duration 30s
ramplio run --url https://api.example.com/health --rps 200 --duration 30s

# 4. Launch the fully offline local Web Dashboard (binds 127.0.0.1:9999 by default)
ramplio run --dashboard
```

---

## Capacity Discovery & cURL Entry

Pass a URL or a full `Copy as cURL` command directly—no subcommand required:

```bash
ramplio https://example.com
pbpaste | ramplio -
```

For fine-grained control, use `ramplio discover`:

```bash
ramplio discover --url https://api.example.com/me \
  -H "Authorization: Bearer $TOKEN" \
  --tolerance 500ms \
  --max-rps 1000 \
  --save-scenario smoke.yaml
```

**Built-in safety & credential hygiene:**

- **Write-method gate**: `POST`, `PUT`, `PATCH`, `DELETE` (including implicit Chrome `--data-raw` POSTs) default to firing **1 pre-flight probe only**. To actually load-test a write endpoint, pass `--allow-write` explicitly.
- **Secrets never hit disk or terminal**: Tokens, cookies, and sensitive query parameters (`token`, `secret`, `key`, `auth`, `sig`, etc.) are masked as `***` in terminal output, logs, and history files.
- **One-step CI scenario export (`--save-scenario`)**: Generates a runnable `scenario.yaml` targeting the discovered safe RPS ceiling with p99 ≤ `--tolerance` and error rate ≤ 1%. Sensitive headers and query params are automatically rewritten to `{{env "RAMPLIO_H_..."}}` / `{{env "RAMPLIO_Q_..."}}` so credentials are never committed to Git.

---

## Measurement Credibility

A load tester is useless if its numbers are wrong. Ramplio treats accuracy as a verifiable property rather than an appeal to authority. Full methodology: [docs/accuracy.md](docs/accuracy.md).

### 1. Ground-Truth Self-Verification (`ramplio verify`)

Measured percentiles can be slightly higher than an injected delay (local loopback overhead), never lower—an undercut guarantees a measurement bug. Run `ramplio verify` anytime (or in CI; exits `1` on drift):

```bash
$ ramplio verify
  Injected: fixed 50ms | Load: 10 VU × 3s | Tolerance: ±20ms
    p50   50ms → 51ms  ✓
    p90   50ms → 52ms  ✓
    p95   50ms → 53ms  ✓
    p99   50ms → 64ms  ✓
```

You can also run the built-in deterministic `mock-server` to test bimodal tail distributions yourself:

```bash
# 90% fast (10ms), 10% slow (200ms) -> verify p50 ≈ 10ms and p95/p99 ≈ 200ms
ramplio mock-server --latency-fast 10ms --latency-slow 200ms --slow-pct 10 &
ramplio run --url http://localhost:8080 --rps 200 --duration 30s
```

### 2. Coordinated Omission Correction (`--rps` / `target_rps`)

Closed-loop (VU) load generators naturally slow down when a server stalls, silently omitting the slowest requests from the histogram. Ramplio's fixed-schedule rate dispatcher timestamps each request at its **scheduled send time** and reports both metrics side by side:

| Metric | Measured From | Meaning |
|---|---|---|
| **Service latency** | Actual send time | How long the server took to process the request |
| **Corrected latency** | Scheduled send time | What the user actually waited under load |

Overall verdicts use **corrected p99** in rate mode. If actual dispatched volume drops below 95% of scheduled requests, Ramplio explicitly lowers measurement confidence and discloses the shortfall.

### 3. Transparency & `--strict-trust`

- **Pre-flight connection breakdown**: A single `httptrace` probe before the run splits DNS / TCP / TLS / TTFB without adding any overhead to the load hot path.
- **Generator self-health**: Every summary evaluates dropped samples, GC pause ratio, and worker cap saturation. Pass `--strict-trust` in CI so untrustworthy measurements fail the build instead of producing false greens.

---

## YAML Scenarios, SSE TTFT & WebSocket

### Multi-Stage Scenario with Captures, Conditions & Thresholds

```yaml
name: Checkout flow
stages:
  - duration: 30s
    target: 50
  - duration: 2m
    target: 50
  - duration: 30s
    target: 0

steps:
  - name: POST /auth/login
    method: POST
    url: https://staging.example.com/auth/login
    headers:
      Content-Type: application/json
    body: '{"email":"loadtest@example.com","password":"{{env "TEST_PASS"}}"}'
    assertions:
      status: 200
    capture:
      jwt: "$.access_token"

  - name: GET /orders
    method: GET
    url: https://staging.example.com/orders
    auth:
      bearer: "{{capture.jwt}}"
    if: 'capture.jwt != ""'
    assertions:
      status: 200

thresholds:
  error_rate_pct: 1.0
  p99_ms: 800
```

```bash
ramplio validate --scenario checkout.yaml
ramplio run --scenario checkout.yaml
```

You can also generate scenarios without writing YAML by hand:
- **HAR Import**: `ramplio import recording.har -o scenario.yaml` (filters static assets, auto-detects login steps, injects bearer captures).
- **Interactive Wizard**: `ramplio init` (or the Web Dashboard wizard) with CSV parameterized data (`vars_from` + `{{data.field}}`).

### Streaming SSE TTFT (LLM / RAG APIs)

Measure **Time To First Token (first non-empty body chunk, distinct from HTTP header TTFB)** alongside full response latency, and gate CI on `ttft_p95_ms`:

```yaml
steps:
  - name: RAG chat completion
    method: POST
    url: https://api.example.com/v1/chat
    stream: sse
    body: '{"prompt": "{{data.question}}"}'

thresholds:
  ttft_p95_ms: 800
```

### Persistent WebSocket Sessions

Reuse one WebSocket connection per VU (`ws_mode: persistent`) to eliminate per-exchange handshake overhead and prevent ephemeral port exhaustion:

```yaml
steps:
  - name: WS echo
    protocol: websocket
    url: ws://localhost:8080/echo
    ws_mode: persistent
    ws_message: ping
    ws_expect: pong
```

See [docs/scenario-schema.md](docs/scenario-schema.md) for the complete schema (setup/teardown hooks, groups, retry, circuit breaker, CSV/JSON data files, AND/OR/NOT conditions).

---

## Regression Gating & Bottleneck Attribution

### Auto-History & Baseline Comparison

Every completed `run` and `discover` saves a masked snapshot to `.ramplio/runs/` (up to 50 runs, auto-`.gitignore`d) and compares against the previous run for the same target:

```bash
ramplio compare                         # Compare latest run vs previous run (exits 1 on regression)
ramplio compare base.json current.json  # Explicit baseline comparison (dual relative + absolute tolerance)
ramplio report                          # Render self-contained offline report.html from latest run
```

### Trace-Based Bottleneck Attribution (`--observe`)

In rate mode (`--rps`), Ramplio can query **Jaeger** or **Grafana Tempo** after the run, comparing per-operation p95 latency between the low-load ramp window and the peak hold window:

```bash
ramplio run --url https://api.example.com/checkout --rps 200 -d 60s \
  --observe "jaeger://localhost:16686?service=checkout" \
  --trace-context \
  --strict-trust

# Tempo backend (use tempos:// for HTTPS)
ramplio run --url https://api.example.com/checkout --rps 200 -d 60s \
  --observe "tempo://localhost:3200?service=checkout"
```

Ramplio enforces honest three-state attribution: it identifies a culprit only when statistical thresholds are met, reports **resource saturation** when all operations slow uniformly, lists excluded low-sample operations, and explicitly flags truncated trace fetches rather than guessing.

---

## Offline Live Web Dashboard

```bash
# Local loopback only (default: 127.0.0.1:9999)
ramplio run --dashboard

# Expose on LAN (fail-closed: --dashboard-token is mandatory for non-loopback hosts)
ramplio run --dashboard --dashboard-host 0.0.0.0 --dashboard-token "$(openssl rand -hex 16)"
```

- Paste a URL or `Copy as cURL`, pre-flight check, run quick load tests or Capacity Discovery, generate scenarios, inspect history, compare baselines, and download self-contained offline HTML reports.
- **Security by default**: Binds `127.0.0.1`, blocks DNS rebinding (`Host` validation), enforces same-origin checks (`Sec-Fetch-Site` + `Origin`), requires explicit write confirmation, and serves all frontend libraries (Vue 3.5.46 + Chart.js 4.4.0) from `embed.FS` under strict same-origin CSP (`connect-src 'self'`).

---

## Distributed Mode & Observability

### Coordinator–Worker Distributed Load

```bash
# Start workers (supports TLS via --tls-cert/--tls-key and Bearer auth via --secret)
ramplio worker --addr :7700 --secret "$WORKER_SECRET"
ramplio worker --addr :7701 --secret "$WORKER_SECRET"

# Coordinator splits VU and RPS stages accurately across workers and merges HDR histograms
ramplio run --scenario smoke.yaml \
  --worker localhost:7700 \
  --worker localhost:7701 \
  --secret "$WORKER_SECRET"
```

Setup and teardown run once on the coordinator (seeding captured variables to all workers); HDR histograms and TTFT histograms merge mathematically across workers.

### Metrics Export & Sinks

- **Prometheus**: `--prometheus :9100` exposes `/metrics`.
- **OpenTelemetry (OTLP/HTTP JSON)**: `--sink otel://localhost:4318` (zero heavy SDK bloat; optional `--trace-context` W3C `traceparent` injection).
- **InfluxDB v2 / Grafana Loki / CSV / JUnit XML**: `--sink influxdb://...`, `--sink loki://...`, `--sink csv:out.csv`, `--output junit.xml`.

---

## Architecture & Docs

```text
ramplio/
├── cmd/ramplio/           # Cobra CLI commands & dashboard lifecycle controller
├── internal/
│   ├── engine/            # VU pool, fixed-schedule rate dispatcher, ramp, circuit breaker
│   ├── protocols/         # HTTP/SSE executor, persistent WebSocket, DNS cache, httptrace
│   ├── metrics/           # Lock-free channel collector, HDR histograms, CO & TTFT math
│   ├── discover/          # Capacity Discovery geometric prober
│   ├── baseline/          # Snapshot persistence & dual-threshold regression comparison
│   ├── observe/           # Jaeger & Tempo trace fetch + 3-state bottleneck attribution
│   ├── scenarios/         # YAML parser, validator, AST condition evaluator, CSV/JSON data
│   ├── scenariogen/       # Shared scenario + parameterized CSV generator (CLI & Dashboard)
│   ├── importer/          # Chrome/Firefox HAR -> YAML converter
│   ├── curlparse/         # DevTools Copy as cURL parser + credential masking
│   ├── distributed/       # Coordinator & Worker HTTP/TLS protocol
│   ├── dashboard/         # Offline HTTP/WebSocket dashboard server
│   ├── webassets/         # Vendored Vue + Chart.js (SHA-256 pinned) + external-origin scanner
│   └── reporter/          # Terminal, TUI, JSON, JUnit, offline HTML, Prometheus, OTel/Loki/Influx
└── site/                  # Static GitHub Pages site (zero external origins)
```

### Documentation

| Document | Description |
|---|---|
| [README.zh-TW.md](README.zh-TW.md) | Complete Traditional Chinese documentation |
| [docs/getting-started.md](docs/getting-started.md) | Hands-on getting started guide |
| [docs/scenario-schema.md](docs/scenario-schema.md) | Full YAML scenario specification |
| [docs/accuracy.md](docs/accuracy.md) | Measurement credibility, ground-truth math, and Coordinated Omission |
| [docs/tech-decisions.md](docs/tech-decisions.md) | Architecture and engineering decision records |
| [docs/releasing.md](docs/releasing.md) | Release, Homebrew Tap, and GitHub Pages guide |
| [CHANGELOG.md](CHANGELOG.md) | Full release history |
| [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) | Licenses for embedded frontend assets |

### Development

```bash
go build ./...
go test -race ./...
golangci-lint run
```

---

## License

MIT
