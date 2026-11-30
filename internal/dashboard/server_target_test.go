package dashboard_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 卡 G2a:/api/parse-target、request body 上限、驗證錯誤 400 與執行中 409 的對應。

func postJSON(t *testing.T, srv *dashboard.Server, path, body string) (*http.Response, string) {
	t.Helper()
	resp, err := postSameOrigin(srv, path, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(raw)
}

// 驗收 2:貼 curl → 回傳解析結果(方法、原始 header 供編輯、遮罩網址、body 位元組數)。
func TestParseTarget_API_ReturnsPreview(t *testing.T) {
	ctrl := &mockController{parsePreview: dashboard.TargetPreview{
		Method: "POST", URL: "http://t/api", DisplayURL: "http://t/api",
		Headers: map[string]string{"Authorization": "Bearer SECRET"}, Body: `{"a":1}`, BodyBytes: 7, IsWrite: true,
	}}
	srv, _ := newTestServer(t, ctrl)

	input := `curl -H 'Authorization: Bearer SECRET' -d '{"a":1}' http://t/api`
	payload, err := json.Marshal(map[string]string{"input": input})
	require.NoError(t, err)
	resp, body := postJSON(t, srv, "/api/parse-target", string(payload))

	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.Equal(t, []string{input}, ctrl.parseInputs)
	var got dashboard.TargetPreview
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, "POST", got.Method)
	assert.Equal(t, 7, got.BodyBytes)
	assert.True(t, got.IsWrite)
}

// 驗收 8:不是網址也不是 curl → 400 並附中文說明。
func TestParseTarget_API_InvalidInputIs400(t *testing.T) {
	ctrl := &mockController{parseErr: fmt.Errorf("%w: 請貼上 http(s) 網址或 curl 指令", dashboard.ErrInvalidRequest)}
	srv, _ := newTestServer(t, ctrl)

	resp, body := postJSON(t, srv, "/api/parse-target", `{"input":"hello world"}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, body, "請貼上 http(s) 網址或 curl 指令")
}

func TestParseTarget_API_MalformedJSONIs400(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)
	resp, _ := postJSON(t, srv, "/api/parse-target", `not json`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Empty(t, ctrl.parseInputs)
}

func TestParseTarget_API_RejectsGet(t *testing.T) {
	srv, _ := newTestServer(t, &mockController{})
	resp := doRequest(t, srv, http.MethodGet, "/api/parse-target", nil)
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
}

// 資安檢查點:跨站 Origin → 403;設 token 時沒帶 → 401。
func TestParseTarget_API_CrossOriginRejected(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServer(t, ctrl)
	resp := doRequest(t, srv, http.MethodPost, "/api/parse-target", map[string]string{"Origin": "http://evil.example"})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, ctrl.parseInputs)
}

func TestParseTarget_API_RequiresToken(t *testing.T) {
	ctrl := &mockController{}
	srv, _ := newTestServerWithToken(t, ctrl, "secret123")
	resp := doRequest(t, srv, http.MethodPost, "/api/parse-target", map[string]string{"Origin": "http://" + srv.Addr()})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Empty(t, ctrl.parseInputs)
}

// 驗收 8:三個端點的 request body 超過 1 MiB → 413,controller 不被呼叫。
func TestRequestLimit_OversizedBodyRejected(t *testing.T) {
	huge := `{"input":"` + strings.Repeat("a", 1<<20) + `"}`
	hugeRun := `{"url":"http://t/","vus":1,"duration":"5s","body":"` + strings.Repeat("a", 1<<20) + `"}`
	cases := []struct{ path, body string }{
		{"/api/parse-target", huge},
		{"/api/run", hugeRun},
		{"/api/discover", hugeRun},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			ctrl := &mockController{state: dashboard.StateIdle}
			srv, _ := newTestServer(t, ctrl)
			resp, _ := postJSON(t, srv, tc.path, tc.body)
			assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
			assert.Empty(t, ctrl.parseInputs)
			assert.Empty(t, ctrl.startCalled)
			assert.Empty(t, ctrl.discoverCalled)
		})
	}
}

// 剛好在上限內的 body 照常處理(上限不能誤擋正常的大 body)。
func TestRequestLimit_BodyUnderLimitAccepted(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)
	body := `{"url":"http://t/","vus":1,"duration":"5s","body":"` + strings.Repeat("a", 1<<19) + `"}`
	resp, _ := postJSON(t, srv, "/api/run", body)
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Len(t, ctrl.startCalled, 1)
	assert.Len(t, ctrl.startCalled[0].Body, 1<<19)
}

// 驗收 4、8:controller 回 ErrInvalidRequest(寫入守門、驗證錯誤)→ 400;
// 其他錯誤(已在執行中)→ 仍 409。
func TestWriteGuard_API_InvalidRequestIs400(t *testing.T) {
	guardErr := fmt.Errorf("%w: 寫入型請求需要勾選確認", dashboard.ErrInvalidRequest)
	t.Run("run", func(t *testing.T) {
		srv, _ := newTestServer(t, &mockController{startErr: guardErr})
		resp, body := postJSON(t, srv, "/api/run", `{"url":"http://t/","method":"POST","vus":1,"duration":"5s"}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		assert.Contains(t, body, "寫入型請求需要勾選確認")
	})
	t.Run("discover", func(t *testing.T) {
		srv, _ := newTestServer(t, &mockController{discoverErr: guardErr})
		resp, _ := postJSON(t, srv, "/api/discover", `{"url":"http://t/","method":"DELETE"}`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
}

func TestRequestLimit_AlreadyRunningStill409(t *testing.T) {
	busy := fmt.Errorf("a test is already running; stop it first")
	t.Run("run", func(t *testing.T) {
		srv, _ := newTestServer(t, &mockController{startErr: busy})
		resp, _ := postJSON(t, srv, "/api/run", `{"url":"http://t/","vus":1,"duration":"5s"}`)
		assert.Equal(t, http.StatusConflict, resp.StatusCode)
	})
	t.Run("discover", func(t *testing.T) {
		srv, _ := newTestServer(t, &mockController{discoverErr: busy})
		resp, _ := postJSON(t, srv, "/api/discover", `{"url":"http://t/"}`)
		assert.Equal(t, http.StatusConflict, resp.StatusCode)
	})
}

// 驗收 3、5:header/body/allow_write/method 從 JSON 原樣交給 controller。
func TestWriteGuard_API_PassesHeadersBodyAndAllowWrite(t *testing.T) {
	ctrl := &mockController{state: dashboard.StateIdle}
	srv, _ := newTestServer(t, ctrl)

	resp, _ := postJSON(t, srv, "/api/run",
		`{"url":"http://t/","method":"POST","vus":1,"duration":"5s","headers":{"Authorization":"Bearer X"},"body":"{}","allow_write":true}`)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Len(t, ctrl.startCalled, 1)
	got := ctrl.startCalled[0]
	assert.Equal(t, "Bearer X", got.Headers["Authorization"])
	assert.Equal(t, "{}", got.Body)
	assert.True(t, got.AllowWrite)

	resp, _ = postJSON(t, srv, "/api/discover",
		`{"url":"http://t/","method":"PUT","headers":{"X-A":"1"},"body":"b","allow_write":true}`)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Len(t, ctrl.discoverCalled, 1)
	d := ctrl.discoverCalled[0]
	assert.Equal(t, "PUT", d.Method)
	assert.Equal(t, "1", d.Headers["X-A"])
	assert.Equal(t, "b", d.Body)
	assert.True(t, d.AllowWrite)
}
