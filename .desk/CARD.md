# CARD：run --url --vus N 改為短爬升後維持 N 個 VU

- 分支：`fix/vus-hold`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/vus-hold`）
- 基準：`main` @ 78e3d6f
- 規模：一般
- 狀態：第 6 段 CI 全綠，待使用者合併

## 規格

### Context

`cmd/ramplio/run.go:694` 的 `runURL` 只給引擎一個 stage `{Duration: dur, Target: vus}`；`internal/engine/vu.go:60-90` 從 `prevTarget := 0` 線性內插到 stage.Target，所以整段時間都在爬升，平均只有約 N/2 個 VU，直到最後一刻才到 N。使用者以為「30 秒 50 VU」，實際平均約 25。`cmd/ramplio/verify.go:243` 是同一寫法。對照：`--rps`（`rateprofile.go` 的 `rateStages`）與 dashboard（`dashcontrol.go` 的 `buildOverrideStages`）都有明確的多段輪廓，並且 `--rps` 會印「負載輪廓」說明。

### 目標

1. 新增共用函式（例如 `vuStages(vus int, dur time.Duration) []scenarios.Stage`，放 `rateprofile.go` 旁或新檔）：
   - 爬升時間 `ramp = min(dur/10, 5s)`；stages = `[{ramp, N}, {dur-ramp, N}]`（不收尾）。
   - `dur` 極短時不可產生 0 或負時長的 stage（例如 ramp 下限或 dur 太短時只給單一 hold stage——請選一種並寫進 Decisions；不可退回「整段線性爬升」）。
2. `runURL` 與 `verify` 都改用此函式。
3. `runURL` 開跑時印一行輪廓說明，例如「負載輪廓：爬升 3s（0→50 VU）→ 維持 27s（50 VU）」，風格對齊 `rateProfileLine`。
4. CHANGELOG [Unreleased]「修正」：說明舊行為（整段線性爬升、平均約 N/2）、新行為；並註明升級後第一次 `run --url --vus` 的自動比較（卡 2a 的 history）會因負載變重而出現明顯差異，屬預期。

### 非目標

- 不改 `--rps`、scenario stages 語意、dashboard、引擎內插邏輯。
- 不改 history 的同目標判定 key。

### 驗收情境（給定／當／則／對應測試）

1. `vuStages(50, 30s)` → 兩段，第 1 段 3s／50，第 2 段 27s／50，總和 = 30s。→ `TestVUStagesShortRampThenHold`
2. `vuStages(N, 100s)` → 爬升上限 5s。→ 同上表格驅動
3. 極短 `dur`（例如 1s、10ms）→ 沒有 ≤0 的 stage、總和 = dur、最後一段 Target = N。→ 同上
4. 實際跑：本機 httptest 上 `run --url --vus 10 -d 2s`（或直接驅動引擎），在時間過半時取樣 `ActiveVUs()` == 10（修前約 5，必須紅）。→ `TestRunURLHoldsTargetVUs`
5. `run --url --vus 50 -d 30s` 的輸出含輪廓說明行（數字正確）。→ `TestRunURLPrintsVUProfile`
6. `verify` 使用相同 stages（可用函式層級斷言或抽出建構函式測試）。→ `TestVerifyUsesVUStages`

1、4、5 修前必須紅。

### 實作計畫（檔案）

- `cmd/ramplio/rateprofile.go`（或新增 `cmd/ramplio/vuprofile.go`）：`vuStages`、`vuProfileLine`。
- `cmd/ramplio/run.go`：`runURL` 改用、印輪廓。
- `cmd/ramplio/verify.go`：改用。
- 測試：新增 `cmd/ramplio/vuprofile_test.go`（或併入 `rateprofile_test.go`）。
- `CHANGELOG.md`：[Unreleased]「修正」一條，不動歷史區塊。

先讀：`internal/engine/vu.go` 的內插與 stage 切換、`rateprofile.go` 與其測試、`run.go` 的 `runURL`／`watchRamp`、`verify.go`。

### 完成檢查

`go test ./cmd/ramplio/... -run 'VUStages|HoldsTargetVUs|PrintsVUProfile|VerifyUsesVUStages'`（修前紅、修後綠），接著 `go test -race ./...`、`go build ./...`、`go vet ./...`、`gofmt -l .`；golangci-lint 本機沒裝 → 待 CI 確認 ✅ PR #7 CI lint pass（避免 gocritic sloppyReassign、govet shadow）。

## Decisions

- 2026-11-30 爬升方式：短爬升（min(D×10%, 5s)）後維持 N、不收尾（使用者選定）。理由：避免 N 大時一瞬間建大量連線造成假尖峰，又讓幾乎整段都在 N。
- 2026-11-30 極短 dur：`ramp = min(dur/10, 5s)` 算出 0（dur < 10ns）時只給單一維持段 `{dur, N}`，不另設爬升下限。理由：引擎在 stage 結束時 `setVUs(stage.Target)` 強制到 N，單段維持不會退回整段線性爬升的平均 N/2；1ms 級的爬升段也無害（比 100ms tick 短時直接在邊界補到 N）。`dur ≤ 0` 不在本卡範圍，維持舊行為（單段原值）。
- 2026-11-30 情境 4 防 flaky：`runURL` 不外露引擎，改從 httptest 伺服器端量「從第一個請求起算 [600ms, 1s) 窗內同時在途請求數的最大值」（每個請求停 20ms，VU 迴圈時在途數 ≈ active VU），斷言 == 10。不賭單一時間點；窗口起點離爬升結束（200ms）留 400ms 餘裕；加 `--no-preflight` 讓第一個請求就是引擎流量。修前窗內最大 6（約 N/2），修後 10；`-race -count=8` 連跑全綠。
- 2026-11-30 情境 5 不真的跑 30s：`vuProfileLine(50, 30s)` 斷言完整字串，再實跑 `--vus 2 -d 300ms` 斷言 stdout 含對應輪廓行，證明 runURL 有印且數字來自同一函式。
- 2026-11-30 情境 6：從 verify 抽出 `verifyRampConfig(url, vus, dur)`（verify.go 內，屬計畫檔案）以便函式層級斷言 stages。
- 2026-11-30 輪廓行標點：規格例句用全形「：（）」，實作改用與 `rateProfileLine` 相同的半形「:()」，讓 `--vus` 與 `--rps` 兩種輪廓行一致（規格寫「風格對齊 rateProfileLine」）。
- 2026-11-30 第 4 段審查無 CRITICAL／HIGH。MEDIUM-1 修正：情境 4 伺服器停留時間 20ms → 50ms，讓在途數更貼近 active VU、減少請求間空檔造成的低估；改回單段舊行為驗證仍紅（窗內最大在途 6），已還原。LOW-1、LOW-2 依審查建議不處理（影響很小）。

## History

- 2026-11-30 開卡，規格經使用者確認。
- 2026-11-30 第 2 段：先寫 `vuprofile_test.go`（情境 1–6）並放舊行為 stub，RED：情境 1/2/3 得單段、情境 4 窗內最大 6 VU、情境 5/6 失敗；實作 `vuStages`／`vuProfileLine`，runURL 與 verify 改用，CHANGELOG [Unreleased] 修正一條。第 3 段：完成檢查綠；`go test -race ./...`、`go build ./...`、`go vet ./...` 全過，`gofmt -l .` 無輸出。
- 2026-11-30 第 4 段：獨立審查無 CRITICAL／HIGH。第 5 段第 1 輪：只修 MEDIUM-1（情境 4 停留 50ms）；暫改 `vuStages` 為單段舊行為 → `TestRunURLHoldsTargetVUs` 紅（expected 10、actual 6），還原後 `go test -race -count=5`（四個測試）5 輪全綠、`go vet ./...` 通過、`gofmt -l .` 無輸出。golangci-lint 待 CI 確認。
- 2026-11-30 第 6 段：PR #7 CI 全綠（lint pass 21s、test pass 2m39s），golangci-lint 待 CI 確認項打勾；待使用者合併。
