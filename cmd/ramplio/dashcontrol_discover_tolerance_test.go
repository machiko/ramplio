package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/machiko/ramplio/v3/internal/dashboard"
	"github.com/machiko/ramplio/v3/internal/protocols"
)

// Discover 拐點圖的警告／失敗門檻線要反映實際執行的 tolerance(含重新整理後),
// 不能寫死 2s/3s;進行中(DiscoverCurrentSnap)與結果(DiscoverResultSnap)都要帶 tolerance_ms,
// 且正常回傳的亞毫秒探測不得標成 no_response。
func TestDiscoverProgress_ReportsToleranceMsOnCurrentAndResult(t *testing.T) {
	// 用 channel 閘門卡住第一個 probe 請求,確保測試必然觀測到進行中的 DiscoverCurrentSnap。
	var once sync.Once
	entered := make(chan struct{})
	release := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		target.Close()
	}()

	c := newDashController(protocols.DefaultHTTPConfig(), nil)
	if err := c.StartDiscover(dashboard.DiscoverRequest{
		URL:           target.URL,
		Tolerance:     "500ms",
		MaxRPS:        5,
		ProbeDuration: "200ms",
	}); err != nil {
		t.Fatalf("StartDiscover: %v", err)
	}

	select {
	case <-entered:
	case <-time.After(dashHistoryWait):
		t.Fatalf("逾時未收到第一個 probe 請求")
	}

	// 閘門尚未放行時,進行中的 probe 必須看得到 DiscoverCurrentSnap 與正確的 ToleranceMs。
	deadline := time.Now().Add(dashHistoryWait)
	var sawCurrent bool
	for time.Now().Before(deadline) {
		_, _, cur, seq, active := c.DiscoverProgress()
		if !active {
			t.Fatalf("進行中 discoverActive 應為 true")
		}
		if len(seq) == 0 {
			t.Fatalf("StartDiscover 返回後 probeSeq 應立即就緒")
		}
		if cur != nil {
			sawCurrent = true
			if cur.ToleranceMs != 500 {
				t.Fatalf("進行中 DiscoverCurrentSnap.ToleranceMs 應為 500,得到 %d", cur.ToleranceMs)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawCurrent {
		t.Fatalf("進行中必須觀測到 DiscoverCurrentSnap")
	}

	close(release)
	waitDashDone(t, c, dashHistoryWait)

	probes, res, _, _, _ := c.DiscoverProgress()
	if res == nil {
		t.Fatalf("完成後預期有 DiscoverResultSnap")
	}
	if res.ToleranceMs != 500 {
		t.Fatalf("完成後 DiscoverResultSnap.ToleranceMs 應為 500,得到 %d", res.ToleranceMs)
	}
	if len(probes) == 0 {
		t.Fatalf("預期至少 1 筆探測結果")
	}
	if probes[0].NoResponse {
		t.Fatalf("有收到 HTTP 回應的探測不應標成 NoResponse: %+v", probes[0])
	}
}

func TestDiscoverProgress_DefaultsToleranceMsTo2000(t *testing.T) {
	target := okTarget(t)
	c := newDashController(protocols.DefaultHTTPConfig(), nil)

	if err := c.StartDiscover(dashboard.DiscoverRequest{
		URL:           target.URL,
		MaxRPS:        5,
		ProbeDuration: "200ms",
	}); err != nil {
		t.Fatalf("StartDiscover: %v", err)
	}
	waitDashDone(t, c, dashHistoryWait)

	probes, res, _, _, _ := c.DiscoverProgress()
	if res == nil {
		t.Fatalf("預期有 DiscoverResultSnap")
	}
	if res.ToleranceMs != 2000 {
		t.Fatalf("預設 ToleranceMs 應為 2000,得到 %d", res.ToleranceMs)
	}
	if len(probes) > 0 && probes[0].NoResponse {
		t.Fatalf("本機亞毫秒正常回應不應被標成 NoResponse: %+v", probes[0])
	}
}

// tolerance <= 0 或小於 1ms 必須在開跑前拒絕(400),避免後端 fallback 與圖表門檻脫節。
func TestStartDiscover_RejectsNonPositiveOrSubMsTolerance(t *testing.T) {
	target := okTarget(t)
	for _, bad := range []string{"0s", "-1s", "500us"} {
		t.Run(bad, func(t *testing.T) {
			c := newDashController(protocols.DefaultHTTPConfig(), nil)
			err := c.StartDiscover(dashboard.DiscoverRequest{
				URL:       target.URL,
				Tolerance: bad,
				MaxRPS:    5,
			})
			if !errors.Is(err, dashboard.ErrInvalidRequest) {
				t.Fatalf("tolerance=%q 應回 ErrInvalidRequest,得到 %v", bad, err)
			}
		})
	}
}
