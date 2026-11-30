package dashboard

import (
	"net/http/httptest"
	"testing"
)

// H1:非 loopback 綁定(必定有 token)不做 Host 白名單——使用者會用區網 IP 或
// 主機名稱連進來,白名單只會擋到正常使用;授權靠 token。這裡不實際綁 0.0.0.0,
// 避免測試在開發機上對外開 port。
func TestOrigin_NonLoopbackBindSkipsHostAllowlist(t *testing.T) {
	s := New(nil, "0.0.0.0", 0, "tok")
	r := httptest.NewRequest("GET", "/api/status", nil)
	r.Host = "build-box.lan:9999"
	if !s.hostAllowed(r) {
		t.Error("非 loopback 綁定不應以 Host 白名單拒絕")
	}

	loop := New(nil, "127.0.0.1", 0, "")
	if loop.hostAllowed(r) {
		t.Error("loopback 綁定時,非本機 Host 應被拒絕")
	}
}
