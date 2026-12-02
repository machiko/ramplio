# Showcase Post 2: Deep-Dive Technical Article (Dev.to / Hashnode / Medium / Blog)

> Ready-to-publish technical deep dive. Designed to demonstrate engineering depth and drive organic search + developer trust back to https://github.com/machiko/ramplio and https://machiko.github.io/ramplio/.

---

# Why I Built a Load Tester That Verifies Its Own Math (Coordinated Omission, Ground-Truth Testing, and SSE TTFT in Go)

Every backend engineer has had this moment right before a launch:

> *"How many requests per second can this API actually handle before p99 blows past 1 second?"*

When I reached for existing tools, I kept bouncing between two extremes:

- **Micro-benchmarkers** (`hey`, `oha`, `Vegeta`) are fast and zero-friction, but you have to guess concurrency up front, and they dump raw histograms without answering *"where is my safe ceiling?"* or *"did yesterday's PR regress?"*.
- **Full scripting suites** (`k6`, `JMeter`, `Locust`) can model anything, but writing JavaScript or wrangling XML just to stress-test an authenticated endpoint from Chrome DevTools adds enough friction that teams skip load testing until production melts.

So I built **[Ramplio](https://github.com/machiko/ramplio)** in Go—a single offline binary that sits right in the daily engineering sweet spot. Along the way, building a load tester forced me to confront four surprisingly tricky measurement bugs that silently ruin load test results.

---

## 1. "Our numbers match k6" is the weakest possible proof

When people build a new load tester, the usual validation step is running it next to `k6` or `JMeter` and declaring victory when the numbers look similar.

That's a trap. Your credibility becomes parasitic on another tool's behavior—and if both tools share the same methodological flaw (for instance, Coordinated Omission in closed-loop VU mode), they will agree **and both be wrong**.

Instead, Ramplio treats measurement accuracy as a ground-truth math problem:

1. Spin up a deterministic local target that injects an exact, known latency distribution (fixed delay or bimodal fast/slow tail).
2. Drive load against it.
3. Assert that measured HDR histogram percentiles land inside `[injected, injected + tolerance]`.

Because loopback networking can only *add* overhead, a measured percentile **lower than the injected delay (an undercut)** is mathematically impossible unless the load tester has a bug.

In Ramplio, this isn't just an internal unit test—it's a first-class command you can run on your own machine or in CI:

```bash
$ brew install machiko/tap/ramplio
$ ramplio verify
```

Real output from `v3.7.1` on Apple Silicon:

```text
  Injected: fixed 50ms | Load: 10 VU × 3s | Tolerance: ±20ms
    p50   50ms → 51ms   ✓
    p90   50ms → 52ms   ✓
    p95   50ms → 53ms   ✓
    p99   50ms → 64ms   ✓
```

If you want to verify tail-latency separation yourself, you can run the built-in `mock-server` with a bimodal distribution (90% fast at 10ms, 10% slow at 200ms) and confirm `p50 ≈ 10ms` while `p95/p99 ≈ 200ms`:

```bash
ramplio mock-server --latency-fast 10ms --latency-slow 200ms --slow-pct 10 &
ramplio run --url http://localhost:8080 --rps 200 --duration 30s
```

---

## 2. The hidden bugs in rate-mode load generators

When a server freezes for 5 seconds, a closed-loop VU worker simply stops sending requests until that response returns. The requests that *would* have arrived during those 5 seconds are never sent and never recorded. That's **Coordinated Omission (CO)**—the classic reason load tests report a rosy 80ms p99 while real users stare at a spinner for 6 seconds.

Ramplio's open-loop rate mode (`--rps` / `target_rps`) uses a single dispatcher that stamps every job with its **scheduled send time**, then feeds a grow-on-demand worker pool:

```text
[Fixed-Schedule Dispatcher] ──(ScheduledAt)──► [Worker Pool] ──► chan metrics.Sample ──► [Single Aggregator]
                                                                                          ├─ service HDR histogram
                                                                                          └─ corrected HDR histogram
```

Two hard lessons came out of testing this in Go:

### Lesson A: `token bucket (burst=1)` silently under-delivers at high RPS
Early on, Ramplio scheduled rate traffic with a `burst=1` token bucket (`Reserve` + `time.Sleep`). Every OS timer wake-up overshoots by tens of microseconds—and in a token bucket with `burst=1`, every microsecond of overshoot permanently destroys throughput quota.

When we measured against a zero-latency local mock server:
- At **200 RPS**, it delivered **95%**.
- At **2,000 RPS**, it delivered **79%**.
- At **4,000 RPS**, it delivered **72%**—silently!

Switching to a **fixed-schedule clock** (`scheduled_n = start + n * interval`, catching up immediately after GC pauses without sliding the schedule) raised real delivery across 200–6,000 RPS to **99%**, while keeping any generator lag visible on `ScheduledAt` so Coordinated Omission accounts for it honestly. And if actual dispatched requests ever fall below 95% of scheduled volume, the report downgrades measurement confidence and prints exact scheduled vs. sent counts.

### Lesson B: Don't put a mutex on the VU hot path
If 500 VU goroutines lock a shared histogram mutex after every HTTP response, lock contention leaks into your measurements (and kills throughput). Ramplio writes `metrics.Sample` structs to a buffered channel drained by a single aggregator goroutine—zero mutex on the hot path, and a full channel is counted explicitly as `droppedSamples` in the final trust rating.

---

## 3. Load testing LLM / RAG streaming APIs: TTFT ≠ TTFB

If you're load testing an AI chat or RAG endpoint that streams Server-Sent Events (SSE), **total response duration is almost meaningless**—a 400-token answer naturally takes 8 seconds even when the service is healthy. What determines whether users feel lag is **TTFT (Time To First Token)**.

And watch out for a subtle trap: **TTFT is not TTFB**. Many HTTP gateways flush `200 OK` headers immediately (fast TTFB) and then block for 2 seconds waiting for the model prefill before sending the first SSE `data:` chunk.

In Ramplio, marking a step `stream: sse` switches the executor to streaming reads, records the arrival of the **first non-empty body chunk** into a dedicated HDR histogram (with CO correction in rate mode and exact HDR merging in distributed mode), and lets you gate CI directly on `ttft_p95_ms`:

```yaml
name: RAG chat stream
stages:
  - duration: 30s
    target_rps: 20
  - duration: 2m
    target_rps: 20

steps:
  - name: POST /v1/chat
    method: POST
    url: https://api.example.com/v1/chat
    stream: sse
    headers:
      Content-Type: application/json
      Authorization: 'Bearer {{env "API_TOKEN"}}'
    body: '{"prompt": "{{data.question}}"}'

thresholds:
  ttft_p95_ms: 800
  error_rate_pct: 1.0
```

Setting `ttft_p95_ms` without any `stream: sse` step fails loudly at parse time—a threshold should never silently pass because nothing populated it.

---

## 4. From Chrome DevTools to a CI regression gate in 30 seconds

All the math in the world doesn't help if nobody actually runs load tests. Here's the workflow I use before shipping an endpoint:

```bash
# 1. Right-click a request in Chrome DevTools -> "Copy as cURL", then pipe straight in:
pbpaste | ramplio -
```

Ramplio parses the cURL command, runs a single pre-flight probe (printing DNS / TCP / TLS / TTFB breakdown), and geometrically probes RPS until latency or error rate crosses tolerance—giving a plain-language safe ceiling.

A few guardrails make this safe to run every day:
- **Write safety gate**: `POST`/`PUT`/`PATCH`/`DELETE` (even implicit Chrome `--data-raw` POSTs) only send **1 pre-flight probe** and stop unless you explicitly pass `--allow-write`.
- **No leaked tokens**: Auth headers and sensitive query params are masked as `***` on screen and in history files.
- **One-step CI export**: Add `--save-scenario smoke.yaml` to turn the discovered ceiling into a runnable YAML scenario where credentials are rewritten as `{{env "RAMPLIO_H_..."}}`—safe to commit to Git.
- **Automatic regression comparison**: Every run saves a masked snapshot to `.ramplio/runs/`, so `ramplio compare` immediately tells you whether your latest change regressed p99 or throughput (exiting `1` in CI on regression).
- **Trace bottleneck attribution (`--observe`)**: Point `--observe` at Jaeger or Tempo in rate mode, and Ramplio compares per-operation p95 between ramp and peak windows—naming the degrading span when statistically clear, or honestly reporting *"insufficient samples"* / *"uniform saturation"* instead of fabricating a guess.

---

## 5. Catching our own privacy leak: making the local dashboard 100% offline

While auditing Ramplio for `v3.7.0`, I realized something embarrassing: our local `--dashboard` (and even our "self-contained" HTML reports!) were still loading Vue from `unpkg.com`, Chart.js from `jsDelivr`, and Google Fonts.

That meant:
1. Every local test leaked user IPs to CDNs and Google.
2. An unpinned CDN script running on a page holding `--dashboard-token` was a textbook supply-chain XSS risk.

So in `v3.7`, we vendored pinned Vue and Chart.js (verified by SHA-256) into a shared `embed.FS` package (adding only ~430 KB to the release binary), replaced icon fonts with inline SVGs, enforced strict same-origin CSP (`connect-src 'self'`), migrated HTML reports from `text/template` to `html/template` to eliminate report XSS, and added automated `fs.WalkDir` guard tests so **no external origin can ever sneak back into an embedded template**.

---

## Honest limitations & what's next

Ramplio isn't trying to replace `k6` or `JMeter` for massive enterprise test harnesses:
- **Language**: The CLI terminal output and web dashboard UI are currently in Traditional Chinese (`zh-TW`), while flags, YAML, JSON, README, and the website are in English. Full English CLI/UI i18n is a top priority for the next major update.
- **Protocols**: HTTP, SSE, and persistent WebSockets are supported today; gRPC is not yet implemented.
- **Scripting**: YAML covers ~80% of API testing cleanly, but complex stateful logic or custom request signing is still easier in code-driven tools.

If you want to try it:

```bash
brew install machiko/tap/ramplio
ramplio verify
```

- GitHub: https://github.com/machiko/ramplio
- Interactive overview page: https://machiko.github.io/ramplio/
- Measurement methodology: `docs/accuracy.md`
