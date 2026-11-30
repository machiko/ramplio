package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/machiko/ramplio/v3/internal/scenarios"
)

// 情境 1–3：短爬升 min(dur/10, 5s) 後維持 N；任何 dur 都不可出現 ≤0 的 stage，
// 總和必須等於 dur、最後一段停在 N（不可退回整段線性爬升）。
func TestVUStagesShortRampThenHold(t *testing.T) {
	tests := []struct {
		name string
		vus  int
		dur  time.Duration
		want []scenarios.Stage
	}{
		{
			name: "30s 爬升 3s 後維持 27s",
			vus:  50,
			dur:  30 * time.Second,
			want: []scenarios.Stage{{Duration: 3 * time.Second, Target: 50}, {Duration: 27 * time.Second, Target: 50}},
		},
		{
			name: "100s 爬升上限 5s",
			vus:  20,
			dur:  100 * time.Second,
			want: []scenarios.Stage{{Duration: 5 * time.Second, Target: 20}, {Duration: 95 * time.Second, Target: 20}},
		},
		{
			name: "1s 爬升 100ms",
			vus:  10,
			dur:  time.Second,
			want: []scenarios.Stage{{Duration: 100 * time.Millisecond, Target: 10}, {Duration: 900 * time.Millisecond, Target: 10}},
		},
		{
			name: "10ms 爬升 1ms",
			vus:  10,
			dur:  10 * time.Millisecond,
			want: []scenarios.Stage{{Duration: time.Millisecond, Target: 10}, {Duration: 9 * time.Millisecond, Target: 10}},
		},
		{
			name: "短到爬升段為 0 時只給單一維持段",
			vus:  10,
			dur:  5 * time.Nanosecond,
			want: []scenarios.Stage{{Duration: 5 * time.Nanosecond, Target: 10}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := vuStages(tt.vus, tt.dur)
			assert.Equal(t, tt.want, got)

			var total time.Duration
			for i, s := range got {
				assert.Positive(t, s.Duration, "stage[%d] 時長必須 > 0", i)
				total += s.Duration
			}
			assert.Equal(t, tt.dur, total, "各段時長總和必須等於 dur")
			require.NotEmpty(t, got)
			assert.Equal(t, tt.vus, got[len(got)-1].Target, "最後一段必須停在 N")
		})
	}
}

// inflightServer 記錄「從第一個請求起算 [from, to) 時間窗內」同時在途請求數的最大值。
// 每個請求在伺服器端停留 hold，因此 VU 迴圈時在途數 ≈ 引擎當下的 active VU 數。
type inflightServer struct {
	*httptest.Server
	startNs  atomic.Int64
	inflight atomic.Int64
	maxInWin atomic.Int64
}

func newInflightServer(t *testing.T, from, to, hold time.Duration) *inflightServer {
	t.Helper()
	s := &inflightServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		now := time.Now().UnixNano()
		s.startNs.CompareAndSwap(0, now)
		n := s.inflight.Add(1)
		defer s.inflight.Add(-1)
		elapsed := time.Duration(now - s.startNs.Load())
		if elapsed >= from && elapsed < to {
			storeMax(&s.maxInWin, n)
		}
		time.Sleep(hold)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(s.Close)
	return s
}

// storeMax raises m to n if n is larger (lock-free).
func storeMax(m *atomic.Int64, n int64) {
	for {
		cur := m.Load()
		if n <= cur || m.CompareAndSwap(cur, n) {
			return
		}
	}
}

// 情境 4：run --url --vus 10 -d 2s 在前半段（爬升結束後、時間過半前）就已維持 10 個 VU。
// 修前整段線性爬升，到時間過半才約 5 個。取樣用時間窗內的最大在途數，
// 不賭單一時間點，詳見 CARD Decisions。
func TestRunURLHoldsTargetVUs(t *testing.T) {
	const (
		vus      = 10
		dur      = 2 * time.Second
		winFrom  = 600 * time.Millisecond // 爬升 200ms 之後留足餘裕
		winTo    = dur / 2                // 時間過半
		holdTime = 20 * time.Millisecond
	)
	useHistoryDir(t)
	useFakeLive(t, false, nil)
	srv := newInflightServer(t, winFrom, winTo, holdTime)

	var err error
	captureStdout(t, func() {
		_, _, err = execRun(t, "--url", srv.URL, "--vus", "10", "-d", dur.String(), "--no-preflight")
	})
	require.NoError(t, err)

	assert.EqualValues(t, vus, srv.maxInWin.Load(),
		"時間過半前的時間窗內應已同時有 %d 個 VU 在送請求", vus)
}

// 情境 5：run --url --vus 開跑時印出負載輪廓（數字正確）。
func TestRunURLPrintsVUProfile(t *testing.T) {
	assert.Equal(t, "負載輪廓:爬升 3s(0→50 VU)→ 維持 27s(50 VU)", vuProfileLine(50, 30*time.Second))
	assert.Equal(t, "負載輪廓:維持 5ns(10 VU)", vuProfileLine(10, 5*time.Nanosecond),
		"沒有爬升段時不可顯示 0s 爬升")

	useHistoryDir(t)
	useFakeLive(t, false, nil)
	srv := newDelayServer(t)

	var err error
	out := captureStdout(t, func() {
		_, _, err = execRun(t, "--url", srv.URL, "--vus", "2", "-d", quickRun, "--no-preflight")
	})
	require.NoError(t, err)
	assert.Contains(t, out, "負載輪廓:爬升 30ms(0→2 VU)→ 維持 270ms(2 VU)")
}

// 情境 6：verify 與 run --url 用同一組 stages。
func TestVerifyUsesVUStages(t *testing.T) {
	cfg := verifyRampConfig("http://127.0.0.1:1/", 10, 3*time.Second)
	assert.Equal(t, []scenarios.Stage{
		{Duration: 300 * time.Millisecond, Target: 10},
		{Duration: 2700 * time.Millisecond, Target: 10},
	}, cfg.Stages)
	assert.Equal(t, vuStages(10, 3*time.Second), cfg.Stages)
}
