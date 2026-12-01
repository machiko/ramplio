package dashboard_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 卡 G3:/api/discover/scenario、/api/history、/api/history/report 的傳輸面(路由與守門)。

// 驗收 8:三個新端點都要 token;帶對的 token 才進到 controller。
func TestHistory_API_RequiresToken(t *testing.T) {
	const token = "tok123"
	ctrl := &mockController{}
	srv, _ := newTestServerWithToken(t, ctrl, token)

	routes := []struct{ method, path string }{
		{http.MethodPost, "/api/discover/scenario"},
		{http.MethodGet, "/api/history"},
		{http.MethodGet, "/api/history/report?id=x.json"},
	}
	for _, r := range routes {
		resp := doRequest(t, srv, r.method, r.path, nil)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "%s %s 沒 token 應 401", r.method, r.path)
	}
	assert.Zero(t, ctrl.scenarioCalls, "沒 token 不得進到 controller")
	assert.Zero(t, ctrl.historyCalls)
	assert.Empty(t, ctrl.historyReportIDs)

	auth := map[string]string{"Authorization": "Bearer " + token}
	assert.Equal(t, http.StatusOK, doRequest(t, srv, http.MethodPost, "/api/discover/scenario", auth).StatusCode)
	assert.Equal(t, http.StatusOK, doRequest(t, srv, http.MethodGet, "/api/history", auth).StatusCode)
	// mock 找不到這個 id → 404(不是 401)
	assert.Equal(t, http.StatusNotFound, doRequest(t, srv, http.MethodGet, "/api/history/report?id=x.json", auth).StatusCode)
	assert.Equal(t, []string{"x.json"}, ctrl.historyReportIDs)
}

// 驗收 8:POST /api/discover/scenario 擋跨站請求(403),不進到 controller。
func TestDiscoverScenario_API_CrossOriginRejected(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)

	resp := doRequest(t, srv, http.MethodPost, "/api/discover/scenario", map[string]string{"Origin": "http://evil.example"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	resp = doRequest(t, srv, http.MethodPost, "/api/discover/scenario", map[string]string{"Sec-Fetch-Site": "cross-site"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Zero(t, ctrl.scenarioCalls)
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(raw)
}

// 審查 M1:/api/discover/scenario 的錯誤對應——ErrNotFound → 404,其他 → 409(訊息照傳),非 POST → 405。
func TestDiscoverScenario_API_ErrorMapping(t *testing.T) {
	notFound := &mockController{scenarioErr: fmt.Errorf("%w:還沒有完成的探測", dashboard.ErrNotFound)}
	srv, _ := newTestServer(t, notFound)
	resp, body := postJSON(t, srv, "/api/discover/scenario", "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, body)

	const cliMsg = "探測被中斷，結果不完整，未產生情境檔"
	conflict := &mockController{scenarioErr: errors.New(cliMsg)}
	srv, _ = newTestServer(t, conflict)
	resp, body = postJSON(t, srv, "/api/discover/scenario", "")
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Equal(t, cliMsg, strings.TrimSpace(body), "409 訊息要跟 CLI 相同")

	ok := &mockController{}
	srv, _ = newTestServer(t, ok)
	resp = doRequest(t, srv, http.MethodGet, "/api/discover/scenario", nil)
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
	assert.Zero(t, ok.scenarioCalls, "非 POST 不得進到 controller")
}

// 審查 M1、L4:/api/history 非 GET → 405;讀目錄失敗 → 500,回應是固定訊息、不含本機路徑。
func TestHistory_API_MethodAndReadErrorHidePath(t *testing.T) {
	const localPath = "/Users/someone/project/.ramplio"
	ctrl := &mockController{historyErr: fmt.Errorf("讀取紀錄目錄 %s 失敗: permission denied", localPath)}
	srv, _ := newTestServer(t, ctrl)

	resp := doRequest(t, srv, http.MethodPost, "/api/history", map[string]string{"Origin": "http://" + srv.Addr()})
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
	assert.Zero(t, ctrl.historyCalls)

	resp = doRequest(t, srv, http.MethodGet, "/api/history", nil)
	body := readBody(t, resp)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.NotContains(t, body, localPath)
	assert.NotContains(t, body, "permission denied")
	assert.Contains(t, body, "讀取紀錄失敗")
}

// 審查 L4:/api/history/report 非 ErrNotFound 的錯誤 → 500,同樣不回本機路徑。
func TestHistoryReport_API_ReadErrorHidesPath(t *testing.T) {
	const localPath = "/Users/someone/project/.ramplio"
	ctrl := &mockController{historyReportErr: fmt.Errorf("讀取紀錄目錄 %s 失敗: permission denied", localPath)}
	srv, _ := newTestServer(t, ctrl)

	resp := doRequest(t, srv, http.MethodGet, "/api/history/report?id=x.json", nil)
	body := readBody(t, resp)
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.NotContains(t, body, localPath)
	assert.Contains(t, body, "讀取紀錄失敗")
}
