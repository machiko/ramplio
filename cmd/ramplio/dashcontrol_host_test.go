package main

import (
	"strings"
	"testing"
)

// 驗收 2:--dashboard-host 0.0.0.0 沒給 token → 啟動前就拒絕,提示 --dashboard-token。
func TestDashboardHost_RefusesNonLoopbackWithoutToken(t *testing.T) {
	err := runDashboard(dashboardOptions{host: "0.0.0.0", port: 0})
	if err == nil {
		t.Fatal("非 loopback 又沒 token 應拒絕啟動")
	}
	if !strings.Contains(err.Error(), "--dashboard-token") {
		t.Errorf("錯誤訊息應提示 --dashboard-token: %v", err)
	}
}

// 預設綁 127.0.0.1。
func TestDashboardHost_FlagDefaultLoopback(t *testing.T) {
	f := newRunCmd().Flags().Lookup("dashboard-host")
	if f == nil {
		t.Fatal("缺少 --dashboard-host")
	}
	if f.DefValue != "127.0.0.1" {
		t.Errorf("預設應為 127.0.0.1,得到 %q", f.DefValue)
	}
}

// 驗收 1、3:印出/開啟的網址一律可從本機連;有 token 時帶 ?token=。
func TestDashboardHost_BrowserURL(t *testing.T) {
	cases := []struct{ addr, token, want string }{
		{"127.0.0.1:9999", "", "http://127.0.0.1:9999/"},
		{"0.0.0.0:9999", "a b&c", "http://127.0.0.1:9999/?token=a+b%26c"},
		{"[::]:9999", "", "http://127.0.0.1:9999/"},
		{"192.168.1.5:9999", "t", "http://192.168.1.5:9999/?token=t"},
	}
	for _, c := range cases {
		if got := dashboardBrowserURL(c.addr, c.token); got != c.want {
			t.Errorf("dashboardBrowserURL(%q,%q) = %q, want %q", c.addr, c.token, got, c.want)
		}
	}
}
