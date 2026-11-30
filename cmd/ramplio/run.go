package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/machiko/ramplio/v3/internal/baseline"
	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/distributed"
	"github.com/machiko/ramplio/v3/internal/engine"
	"github.com/machiko/ramplio/v3/internal/history"
	"github.com/machiko/ramplio/v3/internal/metrics"
	"github.com/machiko/ramplio/v3/internal/observe"
	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/machiko/ramplio/v3/internal/reporter"
	"github.com/machiko/ramplio/v3/internal/scenarios"
	"github.com/spf13/cobra"
)

func newRunCmd() *cobra.Command {
	var (
		url            string
		method         string
		vus            int
		rps            int
		duration       string
		headers        []string
		body           string
		scenarioFile   string
		outputFile     string
		baselineFile   string
		reportFile     string
		sinkDSNs       []string
		dashboardOn    bool
		dashboardHost  string
		dashboardPort  int
		dashboardToken string
		dnsCache       bool
		traceContext   bool
		observeDSN     string
		strictTrust    bool
		prometheusAddr string
		requestTimeout string
		ignoreErrors   bool
		workers        []string
		workerSecret   string
		tlsCA          string
		tlsSkipVerify  bool
		pollInterval   string
		assignTimeout  string
		noTUI          bool
		noPreflight    bool
		noHistory      bool
	)

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run a load test",
		Example: `  ramplio run --url https://example.com --vus 10 --duration 30s
  ramplio run --scenario testdata/smoke.yaml --output results.json
  ramplio run --dashboard
  ramplio run --dashboard --url https://example.com --vus 50 --duration 2m`,
		RunE: func(cmd *cobra.Command, args []string) error {
			httpCfg := protocols.DefaultHTTPConfig()
			httpCfg.DNSCache = dnsCache
			httpCfg.TraceContext = traceContext
			if requestTimeout != "" {
				d, err := time.ParseDuration(requestTimeout)
				if err != nil {
					return fmt.Errorf("invalid --timeout %q: %w", requestTimeout, err)
				}
				httpCfg.RequestTimeout = d
			}

			if vus != 1 && rps != 0 {
				return fmt.Errorf("--vus and --rps are mutually exclusive")
			}

			// Distributed mode: --worker flags specify remote worker addresses.
			if len(workers) > 0 {
				if scenarioFile == "" {
					return fmt.Errorf("--scenario is required for distributed testing")
				}
				if url != "" {
					return fmt.Errorf("--url and --worker are mutually exclusive")
				}
				if workerSecret == "" {
					workerSecret = os.Getenv("RAMPLIO_WORKER_SECRET")
				}
				dopts, derr := buildDistOptions(workerSecret, tlsCA, tlsSkipVerify, pollInterval, assignTimeout)
				if derr != nil {
					return derr
				}
				dopts.noTUI = noTUI
				return runDistributed(scenarioFile, workers, prometheusAddr, httpCfg, dopts)
			}

			// Dashboard mode: browser handles test setup and control.
			if dashboardOn {
				return runDashboard(dashboardOptions{
					url: url, method: method, vus: vus, rps: rps, duration: duration,
					scenarioFile: scenarioFile, host: dashboardHost, port: dashboardPort, token: dashboardToken,
					httpCfg: httpCfg, observeDSN: observeDSN, noHistory: noHistory,
				})
			}

			// CLI mode: --url or --scenario required.
			if scenarioFile == "" && url == "" {
				printNextSteps(os.Stderr, "\n還沒指定測試目標。可以這樣開始：",
					nextStep{"測 1 個用戶 30 秒", "ramplio run --url https://example.com"},
					nextStep{"50 個同時用戶測 1 分鐘", "ramplio run --url https://example.com --vus 50 -d 1m"},
					nextStep{"執行 YAML 情境檔", "ramplio run --scenario my-test.yaml"},
					nextStep{"開視覺控制面板（最推薦）", "ramplio run --dashboard"},
				)
				fmt.Fprintln(os.Stderr, "\n  第一次用壓力測試？建議先跑：ramplio run --dashboard")
				return fmt.Errorf("--url or --scenario is required")
			}
			if scenarioFile != "" && url != "" {
				return fmt.Errorf("--url and --scenario are mutually exclusive")
			}

			// Pre-flight: one quick probe so a typo'd URL or down target fails
			// fast with a plain-language reason instead of after a full run.
			if !noPreflight {
				if pURL, pMethod, ok := preflightTarget(scenarioFile, url, method); ok {
					if pferr := runPreflight(cmd.Context(), os.Stderr, httpCfg, protocols.Request{Method: pMethod, URL: pURL}); pferr != nil {
						return pferr
					}
				}
			}

			// --observe 設定錯誤在開跑前攔截(fail fast),不浪費一輪壓測。
			observeSrc, obsCfgErr := validateObserveConfig(observeDSN, rps)
			if obsCfgErr != nil {
				return obsCfgErr
			}

			var (
				sum         metrics.Summary
				thresholds  *scenarios.Thresholds
				interrupted bool
				err         error
			)

			runStart := time.Now()
			switch {
			case scenarioFile != "":
				sum, thresholds, interrupted, err = runScenario(scenarioFile, prometheusAddr, httpCfg, noTUI)
			case rps > 0:
				sum, interrupted, err = runRPS(url, method, rps, duration, headers, body, httpCfg, noTUI)
			default:
				if !cmd.Flags().Changed("vus") {
					fmt.Println("提示：目前用 1 個虛擬用戶（預設）。加上 --vus 50 可模擬更多同時流量。")
				}
				sum, interrupted, err = runURL(url, method, vus, duration, headers, body, httpCfg, noTUI)
			}
			if err != nil {
				return err
			}

			reporter.PrintSummary(os.Stdout, sum)
			if interrupted {
				fmt.Fprintln(cmd.ErrOrStderr(), "\n已中斷：上面是中斷前的部分結果；不存執行紀錄、不做門檻判定。")
			}
			// 中斷的結果不完整,不做門檻判定:也不可以寫進 --output 的 JUnit。
			thresholdMsg := ""
			if !interrupted {
				thresholdMsg = checkThresholds(sum, thresholds)
			}

			// The name ends up in sinks, JUnit, baseline and history files, which
			// outlive the terminal: a URL fallback never carries credentials.
			scenarioName := strings.TrimSuffix(scenarioFile, filepath.Ext(scenarioFile))
			if scenarioName == "" {
				scenarioName = maskURLForDisplay(url)
			}
			for _, dsn := range sinkDSNs {
				shownDSN := maskSinkDSN(dsn)
				sink, sinkErr := reporter.ParseSink(dsn)
				if sinkErr != nil {
					fmt.Fprintf(os.Stderr, "warning: sink %q: %s\n", shownDSN, sinkParseErrorText(dsn, sinkErr))
					continue
				}
				var writeErr error
				if detailedSink, ok := sink.(reporter.DetailedSink); ok {
					writeErr = detailedSink.WriteDetailed(sum, scenarioName)
				} else {
					writeErr = sink.Write(sum, scenarioName)
				}
				if writeErr != nil {
					fmt.Fprintf(os.Stderr, "warning: sink %q write: %v\n", shownDSN, writeErr)
				}
				// CsvSink 的 close 是寫入側(檔案可能不完整),錯誤必須可見
				if cerr := sink.Close(); cerr != nil {
					fmt.Fprintf(os.Stderr, "warning: sink %q close: %v\n", shownDSN, cerr)
				}
			}

			if outputFile != "" {
				if saveErr := saveResults(outputFile, sum, scenarioName, thresholdMsg); saveErr != nil {
					fmt.Fprintf(os.Stderr, "warning: could not save results: %v\n", saveErr)
				} else {
					fmt.Printf("Results saved to %s\n", outputFile)
				}
			}

			if baselineFile != "" {
				b := baseline.FromSummary(sum, scenarioName)
				b.GitCommit = currentGitCommit()
				writeBaselineFile(os.Stdout, os.Stderr, baselineFile, b)
			}

			// Automatic record + comparison with the previous run of the same
			// target. Runs before the threshold exits below so a failing run is
			// recorded too; it never changes the exit code.
			// An interrupted run is partial: saving it would make the next
			// automatic comparison look like a big regression.
			if !noHistory && !interrupted {
				rep := reporter.SummaryToReport(sum)
				rec := history.Record{
					Baseline: baseline.FromSummary(sum, scenarioName),
					Kind:     history.KindRun,
					TargetKey: runTargetKey(runLoad{
						ScenarioFile: scenarioFile, Method: method, URL: url,
						VUs: vus, RPS: rps, Duration: duration,
						Headers: parseHeaders(headers), Body: body,
					}),
					Report: &rep,
				}
				rec.GitCommit = currentGitCommit()
				recordAndDiff(cmd.OutOrStdout(), cmd.ErrOrStderr(), historyDir(), rec)
			}

			// 觀測失敗預設只警告不中斷:trace 關聯是補充,不可污染 exit code。
			observeTrusted := false
			if observeSrc != nil && interrupted {
				fmt.Fprintln(os.Stderr, "warning: 測試被中斷，實際區間跟 -d 不符，略過觀測")
			} else if observeSrc != nil {
				if runDur, durErr := time.ParseDuration(duration); durErr == nil {
					rampDur, holdDur := rateProfile(runDur)
					observeTrusted = runObservation(os.Stdout, os.Stderr, observeSrc, runStart, rampDur, holdDur)
				} else {
					fmt.Fprintf(os.Stderr, "warning: duration 解析失敗,略過觀測: %v\n", durErr)
				}
			}

			if reportFile != "" {
				if f, createErr := os.Create(reportFile); createErr != nil {
					fmt.Fprintf(os.Stderr, "warning: could not create report file: %v\n", createErr)
				} else {
					writeErr := reporter.WriteHTML(f, sum)
					// 寫入側 close 錯誤 = 報告可能不完整,併入警告
					if cerr := f.Close(); writeErr == nil {
						writeErr = cerr
					}
					if writeErr != nil {
						fmt.Fprintf(os.Stderr, "warning: could not write report: %v\n", writeErr)
					} else {
						fmt.Printf("Report saved to %s\n", reportFile)
					}
				}
			}

			// 中斷的結果不完整:輸出產物照樣留下(可診斷),但不判門檻、一律失敗(D2/D3)。
			if interrupted {
				cmd.SilenceUsage = true
				return errRunInterrupted
			}

			// strict-trust 守門刻意放在所有輸出產物(sink/output/baseline/report)
			// 之後:CI 失敗時使用者仍拿得到完整產物去診斷,不可信 ≠ 不可看。
			if gateErr := strictTrustGateErr(strictTrust, observeSrc != nil, observeTrusted); gateErr != nil {
				return gateErr
			}

			if thresholdMsg != "" {
				fmt.Fprintf(os.Stderr, "\n✗ 未達標準：%s\n", thresholdMsg)
				fmt.Fprintln(os.Stderr, "\n  常見原因：伺服器過載、API 流量限制、認證過期、資料庫太慢")
				fmt.Fprintln(os.Stderr, "  可以試：降低 --vus　·　檢查伺服器日誌　·　加 --dashboard 即時觀察")
				if !ignoreErrors {
					os.Exit(1)
				}
			}
			if sum.ErrorRate() > 0 && thresholds == nil {
				fmt.Fprintf(os.Stderr, "\n警告：偵測到 %.1f%% 的錯誤率（共 %d 個錯誤）。\n", sum.ErrorRate(), sum.Errors)
				fmt.Fprintln(os.Stderr, "  想要自動判定通過/失敗，可在情境 YAML 設定 thresholds：ramplio run --scenario my.yaml")
				if !ignoreErrors {
					os.Exit(1)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&url, "url", "u", "", "Target URL")
	cmd.Flags().StringVar(&method, "method", "GET", "HTTP method")
	cmd.Flags().IntVar(&vus, "vus", 1, "Number of virtual users (mutually exclusive with --rps)")
	cmd.Flags().IntVar(&rps, "rps", 0, "Target requests per second — rate mode (mutually exclusive with --vus)")
	cmd.Flags().StringVar(&baselineFile, "save-baseline", "", "把本次結果存成 baseline 快照(供 ramplio compare 守門)")
	cmd.Flags().StringVarP(&duration, "duration", "d", "30s", "Test duration (e.g. 30s, 1m)")
	cmd.Flags().StringArrayVarP(&headers, "header", "H", nil, "HTTP header (repeatable)")
	cmd.Flags().StringVar(&body, "body", "", "Request body")
	cmd.Flags().StringVarP(&scenarioFile, "scenario", "s", "", "Path to scenario YAML file")
	cmd.Flags().StringVarP(&outputFile, "output", "o", "", "Save JSON results to file")
	cmd.Flags().StringVarP(&reportFile, "report", "r", "", "Save HTML report to file (e.g. report.html)")
	cmd.Flags().BoolVar(&dashboardOn, "dashboard", false, "Open live web dashboard (PM control panel)")
	cmd.Flags().StringVar(&dashboardHost, "dashboard-host", dashboard.DefaultHost, "Dashboard 綁定的位址；預設只有本機連得到，改成其他位址（如 0.0.0.0）必須同時加 --dashboard-token")
	cmd.Flags().IntVar(&dashboardPort, "dashboard-port", 9999, "Dashboard port")
	cmd.Flags().StringVar(&dashboardToken, "dashboard-token", "", "Bearer token to protect dashboard control endpoints (optional)")
	cmd.Flags().BoolVar(&dnsCache, "dns-cache", false, "Cache DNS lookups to reduce latency measurement noise")
	cmd.Flags().BoolVar(&traceContext, "trace-context", false, "對每個請求注入 W3C traceparent 供 APM 關聯壓測流量(每請求約 63ns 開銷,預設關閉)")
	cmd.Flags().StringVar(&observeDSN, "observe", "", "壓測後拉取目標系統 trace 做瓶頸關聯(例:jaeger://localhost:16686?service=checkout;僅 rate 模式)")
	cmd.Flags().BoolVar(&strictTrust, "strict-trust", false, "觀測結果不可信(拉取失敗/截斷/關聯不足)時視同失敗(CI 場景;需搭配 --observe)")
	cmd.Flags().StringVar(&prometheusAddr, "prometheus", "", "Expose Prometheus metrics on this address (e.g. :9100)")
	cmd.Flags().StringVar(&requestTimeout, "timeout", "", "Per-request timeout (e.g. 10s, 500ms); overrides scenario default")
	cmd.Flags().StringArrayVar(&sinkDSNs, "sink", nil, "Push results to an external sink (repeatable): csv:<file>  influxdb://host/bucket?token=T")
	cmd.Flags().BoolVar(&ignoreErrors, "ignore-errors", false, "Exit 0 even when errors or threshold violations occur (useful during debugging)")
	cmd.Flags().StringArrayVar(&workers, "worker", nil, "Worker address for distributed testing (repeatable, e.g. --worker localhost:7700 or --worker https://w1:7700)")
	cmd.Flags().StringVar(&workerSecret, "worker-secret", "", "Shared secret for authenticating with workers (or set RAMPLIO_WORKER_SECRET)")
	cmd.Flags().StringVar(&tlsCA, "tls-ca", "", "CA certificate file to verify https:// worker certs")
	cmd.Flags().BoolVar(&tlsSkipVerify, "tls-skip-verify", false, "Skip TLS verification for https:// workers (self-signed certs)")
	cmd.Flags().StringVar(&pollInterval, "poll-interval", "", "Live-metrics polling interval for distributed runs (e.g. 500ms, 2s; default 1s)")
	cmd.Flags().StringVar(&assignTimeout, "assign-timeout", "", "Timeout for broadcasting work to workers (e.g. 10s, 30s; default 10s)")
	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "Disable the live TUI (auto-enabled when output is not a terminal); --scenario and --worker print plain progress lines instead")
	cmd.Flags().BoolVar(&noPreflight, "no-preflight", false, "Skip the quick reachability check before the test (run even if the target looks unreachable)")
	cmd.Flags().BoolVar(&noHistory, "no-history", false, "不自動把這次結果存進 .ramplio/ 執行紀錄，也不跟上一次比較")

	return cmd
}

// dashboardOptions 是 runDashboard 的輸入:CLI 旗標原樣帶進來。
type dashboardOptions struct {
	url, method  string
	vus, rps     int
	duration     string
	scenarioFile string
	host         string
	port         int
	token        string
	httpCfg      protocols.HTTPConfig
	observeDSN   string
	noHistory    bool
}

// dashRecordDir 決定 GUI 跑完要不要自動留存:--no-history 時回空字串(不存也不比),
// 否則與 CLI 同一個 historyDir(),讓 CLI 與 GUI 的紀錄互通。
func dashRecordDir(noHistory bool) string {
	if noHistory {
		return ""
	}
	return historyDir()
}

// dashboardBrowserURL 是印出與自動開啟的網址:綁在未指定位址(0.0.0.0/::)時
// 改用 127.0.0.1,本機一定連得到;有 token 時帶 ?token=,前端讀進後會從網址列抹掉。
func dashboardBrowserURL(addr, token string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = addr, ""
	}
	// 綁 0.0.0.0／:: 時一律印 127.0.0.1::: 在雙堆疊下也接受 IPv4 連線,
	// 而且與預設綁定時印的網址一致,不會因綁定寫法不同而變成 [::1]。
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	u := neturl.URL{Scheme: "http", Host: host, Path: "/"}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	}
	if token != "" {
		u.RawQuery = neturl.Values{"token": {token}}.Encode()
	}
	return u.String()
}

// runDashboard starts the web control panel and blocks until Ctrl+C.
// If scenarioFile is set, the scenario is loaded and displayed in the browser (user clicks Run).
// If url is set (and no scenario), the test auto-starts immediately.
// observeDSN 在啟動時 fail-fast 解析;rate/VU 的取捨延到每次 run 才知道
// (由瀏覽器決定),VU 模式該次不觀測,不在此攔截。
func runDashboard(o dashboardOptions) error {
	// 非 loopback 又沒 token:在任何副作用(綁 port、開瀏覽器)之前拒絕。
	if err := dashboard.CheckBind(o.host, o.token); err != nil {
		return err
	}
	var observeSrc observe.TraceSource
	if o.observeDSN != "" {
		src, err := parseObserveDSN(o.observeDSN)
		if err != nil {
			return err
		}
		observeSrc = src
	}
	ctrl := newDashController(o.httpCfg, observeSrc)
	ctrl.recordDir = dashRecordDir(o.noHistory)
	srv := dashboard.New(ctrl, o.host, o.port, o.token)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	go func() {
		<-sigs
		signal.Stop(sigs) // a second Ctrl-C now kills the process (skipping cleanup)
		cancel()
	}()

	if err := srv.Start(ctx); err != nil {
		return fmt.Errorf("dashboard: %w", err)
	}

	dashURL := dashboardBrowserURL(srv.Addr(), o.token)
	fmt.Printf("Dashboard → %s\n", dashURL)
	fmt.Println("\nPress Ctrl+C to exit.")
	openBrowser(dashURL)

	switch {
	case o.scenarioFile != "":
		yamlBytes, err := os.ReadFile(o.scenarioFile)
		if err != nil {
			return fmt.Errorf("reading scenario: %w", err)
		}
		if err := ctrl.LoadScenario(yamlBytes, filepath.Dir(o.scenarioFile)); err != nil {
			return err
		}
		meta := ctrl.ScenarioInfo()
		fmt.Printf("Scenario loaded: %q — %d step(s), %d stage(s), %d max VUs\n",
			meta.Name, len(meta.StepNames), meta.StageCount, meta.MaxVUs)
		fmt.Println("Open the dashboard and click Run to start.")

	case o.url != "":
		req := dashboard.RunRequest{
			URL:      o.url,
			Method:   o.method,
			VUs:      o.vus,
			RPS:      o.rps,
			Duration: o.duration,
		}
		if err := ctrl.Start(req); err != nil {
			return err
		}
		if o.rps > 0 {
			fmt.Printf("\nTest auto-started: %d req/s for %s → %s\n", o.rps, o.duration, o.url)
		} else {
			fmt.Printf("\nTest auto-started: %d VUs for %s → %s\n", o.vus, o.duration, o.url)
		}
	}

	<-ctx.Done()
	shutdownDashboard(os.Stderr, ctrl, engine.CancelledTeardownTimeout+5*time.Second)
	return nil
}

// shutdownDashboard stops a test still running when the dashboard process is
// interrupted and waits, bounded, for it to finish — otherwise the run and its
// teardown (log out, delete test data) die with the process.
func shutdownDashboard(w io.Writer, ctrl *dashController, timeout time.Duration) {
	if ctrl.State() != dashboard.StateRunning {
		return
	}
	_, _ = fmt.Fprintf(w, "正在停止進行中的測試並執行 teardown 清理(teardown 最長 %s;再按一次 Ctrl-C 會略過清理強制結束)…\n",
		engine.CancelledTeardownTimeout)
	ctrl.Stop()
	deadline := time.Now().Add(timeout)
	for ctrl.State() == dashboard.StateRunning && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
}

// rampProvider supplies live metrics snapshots from a running scenario (TUI / Prometheus path).
type rampProvider struct {
	col       *metrics.Collector
	ramp      *engine.RampEngine
	startedAt time.Time
	// hideSteps drops the per-step table: a single-request run has one row
	// that only repeats the totals.
	hideSteps bool
}

func (p *rampProvider) Snapshot() reporter.LiveSnapshot {
	sum := p.col.LiveSummary()
	p50, p90, p95, p99 := p.col.LivePercentiles()
	cur, total, pct := p.ramp.StageInfo()
	var steps []metrics.StepSummary
	if !p.hideSteps {
		steps = p.col.LiveStepMetrics()
	}
	return reporter.LiveSnapshot{
		Total:        sum.Total,
		Errors:       sum.Errors,
		RPS:          sum.RPS(),
		MeanLatency:  sum.MeanLatency(),
		P50:          p50,
		P90:          p90,
		P95:          p95,
		P99:          p99,
		ActiveVUs:    p.ramp.ActiveVUs(),
		StageCurrent: cur,
		StageTotal:   total,
		StagePct:     pct,
		Elapsed:      time.Since(p.startedAt),
		StepMetrics:  steps,
	}
}

func runScenario(path, promAddr string, httpCfg protocols.HTTPConfig, noTUI bool) (metrics.Summary, *scenarios.Thresholds, bool, error) {
	sc, err := scenarios.ParseFile(path)
	if err != nil {
		return metrics.Summary{}, nil, false, fmt.Errorf("loading scenario: %w", err)
	}

	if h := sc.HTTP; h != nil {
		if h.MaxIdleConns != nil {
			httpCfg.MaxIdleConns = *h.MaxIdleConns
		}
		if h.MaxIdleConnsPerHost != nil {
			httpCfg.MaxIdleConnsPerHost = *h.MaxIdleConnsPerHost
		}
		if h.RequestTimeoutMs != nil {
			httpCfg.RequestTimeout = time.Duration(*h.RequestTimeoutMs) * time.Millisecond
		}
	}

	steps := engine.StepsFromScenario(sc.Steps)
	setupSteps := engine.StepsFromScenario(sc.Setup)
	teardownSteps := engine.StepsFromScenario(sc.Teardown)

	var dataRows []map[string]string
	var dataMode string
	if sc.VarsFrom != nil && sc.VarsFrom.File != "" {
		dataFile := sc.VarsFrom.File
		if !filepath.IsAbs(dataFile) {
			dataFile = filepath.Join(filepath.Dir(path), dataFile)
		}
		rows, err := scenarios.LoadDataFile(dataFile)
		if err != nil {
			return metrics.Summary{}, nil, false, fmt.Errorf("loading data file: %w", err)
		}
		dataRows = rows
		dataMode = sc.VarsFrom.Mode
		fmt.Printf("Data file: %s (%d rows, mode=%s)\n", sc.VarsFrom.File, len(rows), dataMode)
	}

	col := metrics.NewCollector(engine.CollectorCapacity(sc.Stages))
	eng := engine.NewRamp(engine.RampConfig{
		Stages:         sc.Stages,
		Steps:          steps,
		SetupSteps:     setupSteps,
		TeardownSteps:  teardownSteps,
		Vars:           sc.Vars,
		DataRows:       dataRows,
		DataMode:       dataMode,
		Executor:       protocols.NewHTTPExecutor(httpCfg),
		WSExecutor:     protocols.NewWSExecutor(),
		CircuitBreaker: sc.CircuitBreaker,
	}, col)

	fmt.Printf("Running scenario %q  (%d stages, %d step(s))\n\n", sc.Name, len(sc.Stages), len(sc.Steps))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var sum metrics.Summary

	go func() {
		defer close(done)
		sum = eng.Run(ctx)
	}()

	provider := &rampProvider{col: col, ramp: eng, startedAt: time.Now()}

	if promAddr != "" {
		prom := reporter.NewPrometheusServer(provider, promAddr)
		if promErr := prom.Start(ctx); promErr != nil {
			fmt.Fprintf(os.Stderr, "warning: prometheus unavailable: %v\n", promErr)
		} else {
			fmt.Printf("Prometheus → http://%s/metrics\n\n", promAddr)
		}
	}

	// TUI 需要真終端;CI/pipe(或 --no-tui)下改印進度行,
	// 否則 TUI 立即退出並 cancel,壓測提早結束(與分散式同一修法)。
	interrupted := watchRun(newLiveEnv(), watchOpts{noTUI: noTUI, progress: true}, provider, cancel, done)
	cancel()
	if len(sc.Teardown) > 0 {
		waitForCleanup(os.Stderr, done, fmt.Sprintf(
			"正在執行 teardown 清理(最長 %s;再按一次 Ctrl-C 會略過清理強制結束)…", engine.CancelledTeardownTimeout))
	}
	<-done

	return sum, sc.Thresholds, interrupted, nil
}

// distOptions carries the authentication, TLS and timing knobs for a
// distributed run, assembled from CLI flags.
type distOptions struct {
	secret        string
	client        *http.Client
	pollInterval  time.Duration
	assignTimeout time.Duration
	noTUI         bool
}

// buildDistOptions validates and assembles distributed-run options from flags.
func buildDistOptions(secret, tlsCA string, tlsSkipVerify bool, pollInterval, assignTimeout string) (distOptions, error) {
	opts := distOptions{secret: secret}

	if tlsCA != "" || tlsSkipVerify {
		tlsCfg := &tls.Config{InsecureSkipVerify: tlsSkipVerify} //nolint:gosec // opt-in for self-signed workers
		if tlsCA != "" {
			pem, err := os.ReadFile(tlsCA)
			if err != nil {
				return opts, fmt.Errorf("reading --tls-ca: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return opts, fmt.Errorf("--tls-ca %q contains no valid certificates", tlsCA)
			}
			tlsCfg.RootCAs = pool
		}
		opts.client = &http.Client{Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	}

	if pollInterval != "" {
		d, err := time.ParseDuration(pollInterval)
		if err != nil {
			return opts, fmt.Errorf("invalid --poll-interval %q: %w", pollInterval, err)
		}
		opts.pollInterval = d
	}
	if assignTimeout != "" {
		d, err := time.ParseDuration(assignTimeout)
		if err != nil {
			return opts, fmt.Errorf("invalid --assign-timeout %q: %w", assignTimeout, err)
		}
		opts.assignTimeout = d
	}
	return opts, nil
}

// runDistributed orchestrates a distributed load test across multiple worker processes.
func runDistributed(scenarioFile string, workerAddrs []string, promAddr string, httpCfg protocols.HTTPConfig, opts distOptions) error {
	sc, err := scenarios.ParseFile(scenarioFile)
	if err != nil {
		return fmt.Errorf("loading scenario: %w", err)
	}

	yamlBytes, err := os.ReadFile(scenarioFile)
	if err != nil {
		return fmt.Errorf("reading scenario: %w", err)
	}

	coordinator := distributed.NewCoordinator(workerAddrs, yamlBytes, sc, httpCfg)
	coordinator.SetSecret(opts.secret)
	coordinator.SetHTTPClient(opts.client)
	coordinator.SetTiming(opts.pollInterval, opts.assignTimeout)

	fmt.Printf("Running scenario %q on %d worker(s)  (%d stages, %d step(s))\n\n", sc.Name, len(workerAddrs), len(sc.Stages), len(sc.Steps))
	for i, addr := range workerAddrs {
		fmt.Printf("  Worker %d: %s\n", i+1, addr)
	}
	fmt.Println()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var sum metrics.Summary

	go func() {
		defer close(done)
		sum, err = coordinator.Run(ctx)
	}()

	// Create a live provider that wraps the coordinator's snapshot method
	provider := &coordinatorProvider{coordinator: coordinator, startedAt: time.Now()}

	if promAddr != "" {
		prom := reporter.NewPrometheusServer(provider, promAddr)
		if promErr := prom.Start(ctx); promErr != nil {
			fmt.Fprintf(os.Stderr, "warning: prometheus unavailable: %v\n", promErr)
		} else {
			fmt.Printf("Prometheus → http://%s/metrics\n\n", promAddr)
		}
	}

	// The TUI needs a real terminal. In CI/piped output (or with --no-tui),
	// fall back to plain progress lines so the run completes instead of the
	// TUI exiting immediately and cancelling the test.
	// Distributed keeps its exit code on interruption (out of scope for card 2b).
	_ = watchRun(newLiveEnv(), watchOpts{noTUI: opts.noTUI, progress: true, interval: opts.pollInterval}, provider, cancel, done)
	cancel()
	cleanup := "正在停止 worker"
	if len(sc.Teardown) > 0 {
		cleanup += fmt.Sprintf(" 並執行 teardown 清理(teardown 最長 %s)", engine.CancelledTeardownTimeout)
	}
	waitForCleanup(os.Stderr, done, cleanup+"…再按一次 Ctrl-C 會強制結束:略過清理,且尚未收到停止指令的 worker 會繼續跑完負載。")

	if err != nil {
		return err
	}

	reporter.PrintSummary(os.Stdout, sum)
	return nil
}

// coordinatorProvider supplies live metrics snapshots from the coordinator (for TUI).
type coordinatorProvider struct {
	coordinator *distributed.Coordinator
	startedAt   time.Time
}

func (p *coordinatorProvider) Snapshot() reporter.LiveSnapshot {
	snap := p.coordinator.LiveSnapshot()
	snap.Elapsed = time.Since(p.startedAt)
	return snap
}

func runURL(url, method string, vus int, duration string, headers []string, body string, httpCfg protocols.HTTPConfig, noTUI bool) (metrics.Summary, bool, error) {
	dur, err := time.ParseDuration(duration)
	if err != nil {
		return metrics.Summary{}, false, fmt.Errorf("invalid duration %q: %w", duration, err)
	}

	req := protocols.Request{
		Method:  strings.ToUpper(method),
		URL:     url,
		Headers: parseHeaders(headers),
	}
	if body != "" {
		req.Body = []byte(body)
	}

	col := metrics.NewCollector(vus)
	eng := engine.NewRamp(engine.RampConfig{
		Stages: vuStages(vus, dur),
		// The step name ends up in saved reports, so it never carries URL credentials.
		Steps:    []engine.RampStep{{Name: req.Method + " " + maskURLForDisplay(req.URL), Request: req}},
		Executor: protocols.NewHTTPExecutor(httpCfg),
	}, col)

	fmt.Printf("Running %d VUs for %s → %s %s\n", vus, duration, req.Method, maskURLForDisplay(url))
	fmt.Printf("%s\n\n", vuProfileLine(vus, dur))
	sum, interrupted := watchRamp(eng, col, noTUI)
	return sum, interrupted, nil
}

const (
	csvSinkPrefix = "csv:"
	// sinkParseErrorMsg replaces reporter.ParseSink's error text for non-CSV
	// sinks: that text quotes the raw DSN, token included.
	sinkParseErrorMsg = "無法辨識或格式錯誤的 sink，支援 csv:<路徑>、influxdb(s)://、loki(s)://、otel(s)://"
)

// maskSinkDSN hides credentials in sink DSNs for warnings. Only a csv:<path>
// DSN is shown unchanged (a local path is not a secret); everything else —
// including malformed DSNs such as "influxdb:h?token=…" — is masked as a URL.
func maskSinkDSN(dsn string) string {
	if strings.HasPrefix(dsn, csvSinkPrefix) {
		return dsn
	}
	return maskURLForDisplay(dsn)
}

// sinkParseErrorText is what a ParseSink failure prints. A CSV error only
// carries the file path and the OS reason, so it is kept; any other error may
// quote the raw DSN and becomes a fixed message.
func sinkParseErrorText(dsn string, parseErr error) string {
	if strings.HasPrefix(dsn, csvSinkPrefix) {
		return parseErr.Error()
	}
	return sinkParseErrorMsg
}

// runRPS drives a rate-mode load test (fixed RPS via token bucket).
// Stages: ramp-up 25% → hold 50% → ramp-down 25%.
func runRPS(url, method string, targetRPS int, duration string, headers []string, body string, httpCfg protocols.HTTPConfig, noTUI bool) (metrics.Summary, bool, error) {
	dur, err := time.ParseDuration(duration)
	if err != nil {
		return metrics.Summary{}, false, fmt.Errorf("invalid duration %q: %w", duration, err)
	}

	req := protocols.Request{
		Method:  strings.ToUpper(method),
		URL:     url,
		Headers: parseHeaders(headers),
	}
	if body != "" {
		req.Body = []byte(body)
	}

	rampDur, holdDur := rateProfile(dur)
	stgs := rateStages(targetRPS, dur)
	steps := []engine.RampStep{{Request: req}}

	col := metrics.NewCollector(engine.CollectorCapacity(stgs))
	eng := engine.NewRamp(engine.RampConfig{
		Stages:   stgs,
		Steps:    steps,
		Executor: protocols.NewHTTPExecutor(httpCfg),
	}, col)

	fmt.Printf("Running rate mode: %d req/s for %s → %s %s\n", targetRPS, duration, req.Method, maskURLForDisplay(url))
	fmt.Printf("%s\n\n", rateProfileLine(targetRPS, rampDur, holdDur))
	sum, interrupted := watchRamp(eng, col, noTUI)
	return sum, interrupted, nil
}

// watchRamp runs a single-request load test in the background and shows it
// live (TUI on a terminal; nothing extra otherwise, so piped output is
// unchanged). It reports whether Ctrl-C / SIGTERM stopped it early.
func watchRamp(eng *engine.RampEngine, col *metrics.Collector, noTUI bool) (metrics.Summary, bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var sum metrics.Summary
	go func() {
		defer close(done)
		sum = eng.Run(ctx)
	}()

	provider := &rampProvider{col: col, ramp: eng, startedAt: time.Now(), hideSteps: true}
	interrupted := watchRun(newLiveEnv(), watchOpts{noTUI: noTUI}, provider, cancel, done)
	cancel()
	<-done
	return sum, interrupted
}

// saveResults writes results to path. Uses JUnit XML format for .xml files,
// JSON for all other extensions.
func saveResults(path string, sum metrics.Summary, scenarioName, thresholdMsg string) (err error) {
	f, createErr := os.Create(path)
	if createErr != nil {
		return createErr
	}
	// 寫入側 close 錯誤 = 結果檔可能不完整,必須傳回而非吞掉
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("關閉結果檔失敗(內容可能不完整): %w", cerr)
		}
	}()
	if filepath.Ext(path) == ".xml" {
		return reporter.WriteJUnit(f, sum, scenarioName, thresholdMsg)
	}
	return reporter.WriteJSON(f, sum)
}

func checkThresholds(sum metrics.Summary, t *scenarios.Thresholds) string {
	if t == nil {
		return ""
	}
	if t.ErrorRatePct != nil && sum.ErrorRate() > *t.ErrorRatePct {
		return fmt.Sprintf("error_rate %.2f%% > %.2f%%", sum.ErrorRate(), *t.ErrorRatePct)
	}
	if t.P50Ms != nil && float64(sum.P50.Milliseconds()) > *t.P50Ms {
		return fmt.Sprintf("p50 %dms > %.0fms", sum.P50.Milliseconds(), *t.P50Ms)
	}
	if t.P90Ms != nil && float64(sum.P90.Milliseconds()) > *t.P90Ms {
		return fmt.Sprintf("p90 %dms > %.0fms", sum.P90.Milliseconds(), *t.P90Ms)
	}
	if t.P95Ms != nil && float64(sum.P95.Milliseconds()) > *t.P95Ms {
		return fmt.Sprintf("p95 %dms > %.0fms", sum.P95.Milliseconds(), *t.P95Ms)
	}
	if t.P99Ms != nil && float64(sum.P99.Milliseconds()) > *t.P99Ms {
		return fmt.Sprintf("p99 %dms > %.0fms", sum.P99.Milliseconds(), *t.P99Ms)
	}
	if t.MaxMs != nil && float64(sum.MaxLatency.Milliseconds()) > *t.MaxMs {
		return fmt.Sprintf("max %dms > %.0fms", sum.MaxLatency.Milliseconds(), *t.MaxMs)
	}
	if t.TTFTP95Ms != nil {
		// 設了 TTFT 門檻但沒有 stream 樣本 = 設定錯誤:靜默通過是
		// 危險的假陰性(門檻形同虛設),大聲失敗。
		if !sum.HasTTFT {
			return "ttft_p95_ms 門檻已設定,但場景沒有 stream 步驟(無 TTFT 樣本可判定)"
		}
		if float64(sum.TTFTP95.Milliseconds()) > *t.TTFTP95Ms {
			return fmt.Sprintf("ttft_p95 %dms > %.0fms", sum.TTFTP95.Milliseconds(), *t.TTFTP95Ms)
		}
	}
	if t.ThroughputRps != nil && sum.RPS() < *t.ThroughputRps {
		return fmt.Sprintf("throughput %.2f rps < %.2f rps", sum.RPS(), *t.ThroughputRps)
	}
	for stepName, st := range t.Steps {
		for _, ss := range sum.Steps {
			if ss.Name != stepName {
				continue
			}
			if st.P95Ms != nil && float64(ss.P95.Milliseconds()) > *st.P95Ms {
				return fmt.Sprintf("step %q p95 %dms > %.0fms", stepName, ss.P95.Milliseconds(), *st.P95Ms)
			}
			if st.P99Ms != nil && float64(ss.P99.Milliseconds()) > *st.P99Ms {
				return fmt.Sprintf("step %q p99 %dms > %.0fms", stepName, ss.P99.Milliseconds(), *st.P99Ms)
			}
			if st.ErrorRatePct != nil && ss.Total > 0 {
				errRate := float64(ss.Errors) / float64(ss.Total) * 100
				if errRate > *st.ErrorRatePct {
					return fmt.Sprintf("step %q error_rate %.2f%% > %.2f%%", stepName, errRate, *st.ErrorRatePct)
				}
			}
		}
	}
	return ""
}

func parseHeaders(raw []string) map[string]string {
	headers := make(map[string]string, len(raw))
	for _, h := range raw {
		parts := strings.SplitN(h, ":", 2)
		if len(parts) == 2 {
			headers[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	return headers
}

// waitForCleanup prints msg if the run is still winding down after being
// stopped — teardown may keep sending requests for a while after a cancel —
// so the CLI does not look hung. It returns once the run has finished.
func waitForCleanup(w io.Writer, done <-chan struct{}, msg string) {
	select {
	case <-done:
		return
	default:
	}
	_, _ = fmt.Fprintln(w, msg)
	<-done
}

// isTerminal reports whether stdout is an interactive terminal. When false
// (CI, pipes, file redirection), the live TUI cannot run.
func isTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// openBrowser opens url in the default system browser. Failures are silently
// ignored — the URL is already printed so the user can open it manually.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func maxTarget(stages []scenarios.Stage) int {
	max := 1
	for _, s := range stages {
		if s.Target > max {
			max = s.Target
		}
	}
	return max
}
