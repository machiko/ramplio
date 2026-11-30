package main

import (
	"fmt"
	"time"

	"github.com/machiko/ramplio/v3/internal/scenarios"
)

const (
	// vuRampFraction:--vus 的爬升段佔總時長的比例(1/10)。
	vuRampFraction = 10
	// vuRampMax:爬升段上限;長時間測試也只花幾秒爬到 N。
	vuRampMax = 5 * time.Second
)

// vuStages 組裝 run --url --vus 與 verify 共用的 VU 輪廓:
// 爬升 min(dur/10, 5s) 到 N,其餘時間維持 N,不收尾。
// 引擎從 0 線性內插到 stage.Target,單一 stage 會讓整段都在爬升、平均只有約 N/2。
// dur 短到爬升段為 0 時只給單一維持段(引擎在 stage 結束時強制到 N),
// 保證不產生 ≤0 時長的 stage。
func vuStages(vus int, dur time.Duration) []scenarios.Stage {
	ramp := min(dur/vuRampFraction, vuRampMax)
	if ramp <= 0 {
		return []scenarios.Stage{{Duration: dur, Target: vus}}
	}
	return []scenarios.Stage{
		{Duration: ramp, Target: vus},
		{Duration: dur - ramp, Target: vus},
	}
}

// vuProfileLine 描述 --vus 模式的負載輪廓,數字直接取自 vuStages,
// 印出來的永遠是引擎實際收到的輪廓。
func vuProfileLine(vus int, dur time.Duration) string {
	stages := vuStages(vus, dur)
	if len(stages) == 1 {
		return fmt.Sprintf("負載輪廓:維持 %s(%d VU)", stages[0].Duration, vus)
	}
	return fmt.Sprintf("負載輪廓:爬升 %s(0→%d VU)→ 維持 %s(%d VU)",
		stages[0].Duration, vus, stages[1].Duration, vus)
}
