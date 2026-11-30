package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/protocols"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// closedURL returns a URL whose port was just released, so nothing listens on
// it and a request gets "connection refused".
func closedURL(t *testing.T) string {
	t.Helper()
	ln, listenErr := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, listenErr)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return "http://" + addr + "/"
}

// execMain drives the real root command through execute (what main does) and
// returns everything printed — cobra output, the final error line and the
// preflight text run writes to os.Stderr — plus the exit code.
func execMain(t *testing.T, args ...string) (combined string, code int) {
	t.Helper()
	root := newRootCmd()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	stderr := captureStderr(t, func() {
		code = execute(root, &errOut)
	})
	return out.String() + errOut.String() + stderr, code
}

// 驗收情境 1：執行期錯誤只印一次，不附整頁 Usage。
func TestRunPreflightErrorPrintedOnce(t *testing.T) {
	useHistoryDir(t)

	out, code := execMain(t, "run", "--url", closedURL(t), "-d", "1s", "--no-tui")

	assert.NotEqual(t, 0, code, "連不上應 exit 非 0")
	assert.Equal(t, 1, strings.Count(out, "預檢失敗"), "錯誤只能印一次：\n%s", out)
	assert.NotContains(t, out, "Usage:", "執行期錯誤不附 Usage")
}

// 驗收情境 2（防退步）：旗標用錯仍附 Usage；缺必填旗標也是。
func TestUnknownFlagStillShowsUsage(t *testing.T) {
	cases := map[string][]string{
		"未知旗標":  {"run", "--nonexistent-flag"},
		"缺必填旗標": {"validate"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			out, code := execMain(t, args...)

			assert.NotEqual(t, 0, code)
			assert.Contains(t, out, "Usage:")
		})
	}
}

// 驗收情境 3：--no-preflight 提示只出現在有這個旗標的 run。
func TestNoPreflightHintOnlyOnRun(t *testing.T) {
	useHistoryDir(t)
	target := closedURL(t)

	t.Run("discover 寫入型", func(t *testing.T) {
		out, _ := execMain(t, "discover", "--url", target, "--method", "POST")
		assert.Contains(t, out, "預檢沒過")
		assert.NotContains(t, out, "--no-preflight")
	})
	t.Run("單一入口寫入型", func(t *testing.T) {
		out, _ := runEntry(t, "", "curl -X POST "+target)
		assert.Contains(t, out, "預檢沒過")
		assert.NotContains(t, out, "--no-preflight")
	})
	t.Run("run 仍有提示", func(t *testing.T) {
		out, _ := execMain(t, "run", "--url", target, "-d", "1s", "--no-tui")
		assert.Contains(t, out, "--no-preflight")
	})
}

// 驗收情境 4：discover 對連不上的目標先預檢擋下，不探測、不存紀錄與 baseline。
func TestDiscoverAbortsWhenUnreachable(t *testing.T) {
	dir := useHistoryDir(t)
	baselinePath := filepath.Join(t.TempDir(), "base.json")

	out, err := execDiscover(t, "", "--url", closedURL(t), "--probe-duration", "1s", "--max-rps", "5",
		"--save-baseline", baselinePath)

	require.Error(t, err, "連不上應 exit 非 0")
	assertAbortedBeforeProbe(t, out, dir)
	_, statErr := os.Stat(baselinePath)
	assert.True(t, os.IsNotExist(statErr), "不該寫出 baseline")
}

// 驗收情境 4：單一入口 ramplio <url> 同樣擋下。
func TestSmartEntryAbortsWhenUnreachable(t *testing.T) {
	dir := useHistoryDir(t)

	out, err := runEntry(t, "", closedURL(t))

	require.Error(t, err, "連不上應 exit 非 0")
	assertAbortedBeforeProbe(t, out, dir)
}

func assertAbortedBeforeProbe(t *testing.T, out, historyDir string) {
	t.Helper()
	assert.Contains(t, out, "預檢沒過", "要說明連不上的原因")
	assert.NotContains(t, out, "吃力")
	assert.NotContains(t, out, "容量報告")
	assert.NotContains(t, out, "--no-preflight", "discover 沒有這個旗標")
	assert.Empty(t, historyFiles(t, historyDir), "不該產生歷史紀錄")
}

// 驗收情境 7：預檢逾時不能說成通過。
func TestPreflightTimeoutNotReportedAsPass(t *testing.T) {
	old := preflightTimeout
	preflightTimeout = 300 * time.Millisecond
	t.Cleanup(func() { preflightTimeout = old })
	target := silentServerURL(t)

	var buf bytes.Buffer
	err := runPreflight(context.Background(), &buf, protocols.DefaultHTTPConfig(), protocols.Request{Method: "GET", URL: target})

	require.NoError(t, err, "逾時代表連得上，照樣繼續")
	out := buf.String()
	assert.NotContains(t, out, "預檢通過")
	assert.NotContains(t, out, "✓")
	assert.Contains(t, out, "逾時")
	assert.NotContains(t, out, "連線分解", "沒有回應就不印全是「—」的分解")
}

// silentServerURL accepts TCP connections but never answers, so a request
// times out instead of being refused.
func silentServerURL(t *testing.T) string {
	t.Helper()
	ln, listenErr := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, listenErr)
	done := make(chan struct{})
	go func() {
		var conns []net.Conn
		defer func() {
			for _, c := range conns {
				_ = c.Close()
			}
			close(done)
		}()
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
	})
	return "http://" + ln.Addr().String() + "/"
}

// 第 5 段 M1：預檢期間已中斷（Ctrl-C）不能說「照樣開始測試」，要回傳錯誤。
func TestPreflightCanceledReturnsError(t *testing.T) {
	srv := newCapturingServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var buf bytes.Buffer
	err := runPreflight(ctx, &buf, protocols.DefaultHTTPConfig(), protocols.Request{Method: "GET", URL: srv.URL})

	require.Error(t, err, "中斷要回傳錯誤")
	assert.NotContains(t, buf.String(), "照樣開始")
}

// 第 5 段 M1：discover 預檢時已中斷，直接返回，不探測、不寫 baseline／情境檔／歷史。
func TestDiscoverCanceledDuringPreflightWritesNothing(t *testing.T) {
	dir := useHistoryDir(t)
	srv := newCapturingServer(t)
	tmp := t.TempDir()
	baselinePath := filepath.Join(tmp, "base.json")
	scenarioFile := filepath.Join(tmp, "scenario.yaml")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out bytes.Buffer
	err := runDiscover(ctx, &out, &out, discoverOptions{
		Request:       protocols.Request{Method: "GET", URL: srv.URL},
		Tolerance:     2 * time.Second,
		MaxRPS:        5,
		ProbeDuration: time.Second,
		BaselineFile:  baselinePath,
		ScenarioFile:  scenarioFile,
	})

	require.Error(t, err)
	text := out.String()
	assert.NotContains(t, text, "照樣開始")
	assert.NotContains(t, text, "正在探測")
	assertNoFile(t, baselinePath)
	assertNoFile(t, scenarioFile)
	assert.Empty(t, historyFiles(t, dir), "不該產生歷史紀錄")
}

// 第 5 段 M2(a)：discover 的第一發（預檢）帶完整 header 與 body，之後仍有探測流量。
func TestDiscoverPreflightSendsHeadersThenProbes(t *testing.T) {
	useHistoryDir(t)
	srv := newCapturingServer(t)

	out, err := execDiscover(t, "", "--url", srv.URL, "-H", "X-Token: abc", "--body", `{"a":1}`,
		"--allow-write", "--probe-duration", "1500ms", "--max-rps", "5")

	require.NoError(t, err)
	assert.Contains(t, out, "容量報告")
	// The first request must be the preflight, not just the probe's own first
	// request carrying the same headers.
	passAt, probeAt := strings.Index(out, "預檢通過"), strings.Index(out, "正在探測")
	require.GreaterOrEqual(t, passAt, 0, "要先印預檢結果：\n%s", out)
	require.GreaterOrEqual(t, probeAt, 0, "要有探測：\n%s", out)
	assert.Less(t, passAt, probeAt, "預檢要在探測之前")
	reqs := srv.requests()
	require.GreaterOrEqual(t, len(reqs), 2, "預檢 1 發之後要有探測流量")
	first := reqs[0]
	assert.Equal(t, "POST", first.method)
	assert.Equal(t, "abc", first.header.Get("X-Token"))
	assert.Equal(t, `{"a":1}`, first.body)
}

// 第 5 段 M2(b)：--save-scenario 目標檔已存在時在預檢前就擋下，server 收到 0 發。
func TestDiscoverExistingScenarioFileSendsNothing(t *testing.T) {
	useHistoryDir(t)
	srv := newCapturingServer(t)
	existing := filepath.Join(t.TempDir(), "exists.yaml")
	require.NoError(t, os.WriteFile(existing, []byte("keep"), 0o600))

	_, err := execDiscover(t, "", "--url", srv.URL, "--save-scenario", existing,
		"--probe-duration", "1s", "--max-rps", "5")

	require.Error(t, err)
	assert.Empty(t, srv.requests(), "server 不該收到任何請求")
}

// 第 5 段 M3：--allow-write 的寫入型對連不上的目標同樣被預檢擋下。
func TestDiscoverAllowWriteAbortsWhenUnreachable(t *testing.T) {
	dir := useHistoryDir(t)

	out, err := execDiscover(t, "", "--url", closedURL(t), "--method", "POST", "--allow-write",
		"--probe-duration", "1s", "--max-rps", "5")

	require.Error(t, err, "連不上應 exit 非 0")
	assertAbortedBeforeProbe(t, out, dir)
	assert.NotContains(t, out, "正在探測")
}

// 第 5 段 L1：cobra 只跑最近一層的 PersistentPreRun；子指令若自訂，root 的
// SilenceUsage 設定就不會執行，執行期錯誤又會附上整頁 Usage。
func TestNoSubcommandOverridesPersistentPreRun(t *testing.T) {
	root := newRootCmd()
	require.NotNil(t, root.PersistentPreRun, "root 要負責設定 SilenceUsage")
	var walk func(cmds []*cobra.Command)
	walk = func(cmds []*cobra.Command) {
		for _, c := range cmds {
			assert.Nil(t, c.PersistentPreRun, "%s 不可自訂 PersistentPreRun", c.CommandPath())
			assert.Nil(t, c.PersistentPreRunE, "%s 不可自訂 PersistentPreRunE", c.CommandPath())
			walk(c.Commands())
		}
	}
	walk(root.Commands())
}
