package dashboard_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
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
