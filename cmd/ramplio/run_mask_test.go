package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	maskTestPassword = "pw"
	maskTestSecret   = "SECRET"
)

// maskTestURL starts a local server and returns a URL that carries
// credentials (userinfo + token) next to a harmless query value.
func maskTestURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "http://", "http://user:"+maskTestPassword+"@", 1) +
		"/x?token=" + maskTestSecret + "&page=2"
}

// runLeaksCredential reports whether text contains the password or token from
// maskTestURL. The password is checked as ":pw@" because "pw" alone could
// appear in unrelated words.
func runLeaksCredential(text string) bool {
	return strings.Contains(text, maskTestSecret) || strings.Contains(text, ":"+maskTestPassword+"@")
}

// 驗收情境 1：JUnit --output 的 testsuite 名稱不帶網址秘密。
func TestRunURLMasksJUnitName(t *testing.T) {
	useHistoryDir(t)
	target := maskTestURL(t)
	out := filepath.Join(t.TempDir(), "out.xml")

	captureStdout(t, func() {
		_, _, runErr := execRun(t, "--url", target, "-d", "200ms", "--output", out, "--no-tui")
		require.NoError(t, runErr)
	})

	raw, readErr := os.ReadFile(out)
	require.NoError(t, readErr)
	assert.False(t, runLeaksCredential(string(raw)), "JUnit 不可含帳密或 token：%s", raw)
	assert.Contains(t, string(raw), "page=2", "非敏感 query 應保留")
}

// 驗收情境 2：--sink 寫出的 scenario 名稱不帶網址秘密。
func TestRunURLMasksSinkName(t *testing.T) {
	useHistoryDir(t)
	target := maskTestURL(t)
	csvPath := filepath.Join(t.TempDir(), "out.csv")

	captureStdout(t, func() {
		_, _, runErr := execRun(t, "--url", target, "-d", "200ms", "--sink", "csv:"+csvPath, "--no-tui")
		require.NoError(t, runErr)
	})

	raw, readErr := os.ReadFile(csvPath)
	require.NoError(t, readErr)
	assert.NotEmpty(t, raw)
	assert.False(t, runLeaksCredential(string(raw)), "CSV 不可含帳密或 token：%s", raw)
}

// 驗收情境 3（--url）：Running 行不帶網址秘密。
func TestRunURLMasksRunningLine(t *testing.T) {
	useHistoryDir(t)
	target := maskTestURL(t)

	stdout := captureStdout(t, func() {
		_, _, runErr := execRun(t, "--url", target, "-d", "200ms", "--no-tui")
		require.NoError(t, runErr)
	})

	assert.Contains(t, stdout, "Running ")
	assert.False(t, runLeaksCredential(stdout), "stdout 不可含帳密或 token：%s", stdout)
	assert.Contains(t, stdout, "page=2", "非敏感 query 應保留")
}

// 驗收情境 3（--rps）：rate mode 的 Running 行不帶網址秘密。
func TestRunRPSMasksRunningLine(t *testing.T) {
	useHistoryDir(t)
	target := maskTestURL(t)

	stdout := captureStdout(t, func() {
		_, _, runErr := execRun(t, "--url", target, "--rps", "5", "-d", "400ms", "--no-tui")
		require.NoError(t, runErr)
	})

	assert.Contains(t, stdout, "Running rate mode")
	assert.False(t, runLeaksCredential(stdout), "stdout 不可含帳密或 token：%s", stdout)
	assert.Contains(t, stdout, "page=2", "非敏感 query 應保留")
}

// 驗收情境 4：sink 失敗的警告不印出 DSN 裡的 token。
func TestRunSinkWarningMasksDSN(t *testing.T) {
	useHistoryDir(t)
	target := maskTestURL(t)
	dsn := "influxdb://127.0.0.1:1/b?token=" + maskTestSecret

	stderr := captureStderr(t, func() {
		captureStdout(t, func() {
			_, _, runErr := execRun(t, "--url", target, "-d", "200ms", "--sink", dsn, "--no-tui")
			require.NoError(t, runErr)
		})
	})

	assert.Contains(t, stderr, "warning: sink")
	assert.NotContains(t, stderr, maskTestSecret, "警告不可含 DSN token：%s", stderr)
	assert.Contains(t, stderr, "token=***", "警告應顯示遮罩後的 DSN")
}

// 第 5 段 MEDIUM-1：ParseSink 失敗時，錯誤文字本身帶原始 DSN，不可印出。
func TestRunSinkParseErrorMasksDSN(t *testing.T) {
	cases := map[string]string{
		"大寫 scheme": "InfluxDB://127.0.0.1:1/b?token=" + maskTestSecret,
		"少了 //":     "influxdb:h?token=" + maskTestSecret,
	}
	for name, dsn := range cases {
		t.Run(name, func(t *testing.T) {
			useHistoryDir(t)
			target := maskTestURL(t)

			stderr := captureStderr(t, func() {
				captureStdout(t, func() {
					_, _, runErr := execRun(t, "--url", target, "-d", "200ms", "--sink", dsn, "--no-tui")
					require.NoError(t, runErr)
				})
			})

			assert.Contains(t, stderr, "warning: sink")
			assert.NotContains(t, stderr, maskTestSecret, "警告不可含 DSN token：%s", stderr)
			assert.Contains(t, stderr, "token=***", "警告應顯示遮罩後的 DSN")
		})
	}
}

// csv: 的路徑不是秘密，開檔失敗時保留原因，使用者才知道要修哪裡。
func TestRunSinkCSVErrorKeepsReason(t *testing.T) {
	useHistoryDir(t)
	target := maskTestURL(t)
	dsn := "csv:" + filepath.Join(t.TempDir(), "missing-dir", "out.csv")

	stderr := captureStderr(t, func() {
		captureStdout(t, func() {
			_, _, runErr := execRun(t, "--url", target, "-d", "200ms", "--sink", dsn, "--no-tui")
			require.NoError(t, runErr)
		})
	})

	assert.Contains(t, stderr, "no such file or directory")
}

// 第 5 段第 2 項：只有 csv: 原樣顯示，其餘一律遮罩（含少了 // 的 DSN）。
func TestMaskSinkDSNMasksAllButCSV(t *testing.T) {
	cases := []struct {
		dsn  string
		want string
	}{
		{"csv:/tmp/out.csv", "csv:/tmp/out.csv"},
		{"influxdb:h?token=" + maskTestSecret, "influxdb:h?token=***"},
		{"InfluxDB://h/b?token=" + maskTestSecret, "influxdb://h/b?token=***"},
		{"loki://u:" + maskTestPassword + "@h:3100", "loki://u:***@h:3100"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, maskSinkDSN(tc.dsn), tc.dsn)
	}
}

// captureStderr collects everything written to os.Stderr while fn runs; the
// sink warnings are printed there directly.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, pipeErr := os.Pipe()
	require.NoError(t, pipeErr)
	old := os.Stderr
	os.Stderr = w
	// Buffered so the reader never blocks if fn stops the test before <-copied.
	copied := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		_ = r.Close()
		copied <- buf.String()
	}()
	func() {
		// Restore and close exactly once, even if fn stops the test early.
		defer func() {
			os.Stderr = old
			_ = w.Close()
		}()
		fn()
	}()
	return <-copied
}
