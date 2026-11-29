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
}

// captureStderr collects everything written to os.Stderr while fn runs; the
// sink warnings are printed there directly.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, pipeErr := os.Pipe()
	require.NoError(t, pipeErr)
	old := os.Stderr
	os.Stderr = w
	var buf bytes.Buffer
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(copied)
	}()
	defer func() {
		os.Stderr = old
		_ = w.Close()
		<-copied
		_ = r.Close()
	}()
	fn()
	os.Stderr = old
	_ = w.Close()
	<-copied
	return buf.String()
}
