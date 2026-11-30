# CARD：錯誤訊息只印一次、discover 先預檢、預檢結果說實話

- 分支：`fix/error-preflight-ux`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/error-preflight-ux`）
- 基準：`main` @ 0edb8ca
- 規模：一般
- 狀態：第 6 段 CI 全綠，待使用者合併

## 規格

### Context

易用性路線的另開卡。2026-11-30 用 main @ 0edb8ca 編的 binary 實測重現：

1. **錯誤印兩次＋整頁 Usage**：`ramplio run --url http://127.0.0.1:1/ -d 2s --no-tui`、`ramplio discover --url http://127.0.0.1:1/ --method POST` → 白話預檢說明之後，cobra 印 `Error: 預檢失敗：…`＋整頁 `Usage:`／旗標，`main.go:68` 再印一次同一句。exit 1。
2. **提示不存在的旗標**：上面 discover 的例子印「（確定要照跑可加 --no-preflight 略過這項檢查）」，但 `discover` 沒有 `--no-preflight`（`preflight.go:93` 寫死）。
3. **discover／單一入口對連不上的目標不預檢（最嚴重）**：`ramplio http://127.0.0.1:1/` 或 `ramplio discover --url http://127.0.0.1:1/` 直接探測，第一級錯誤 100%，報告寫「安全上限：每秒不到 5 個請求…你的服務在很低的流量下就吃力了」，exit 0。打錯 port 會被誤導去查伺服器。
4. **逾時卻印通過**：`ramplio run --url http://10.255.255.1/ -d 1s --no-tui` → 「✓ 預檢通過：http://10.255.255.1/（無回應，總共 8001ms）」，連線分解全是「—」。

### 規模分級

一般（改到行為）。

### 目標

1. 錯誤只印一次；執行期錯誤（RunE 內回傳的）不附 Usage。旗標解析錯誤（未知旗標、格式錯）仍附 Usage。做法建議：root 設 `SilenceErrors = true`，由 `main` 統一印一次；執行期才 `SilenceUsage`（例如 root 的 `PersistentPreRun` 設 `cmd.SilenceUsage = true`——旗標錯誤發生在 PreRun 之前，故仍會顯示 Usage；實作前先確認 cobra 版本的行為與既有子指令是否自訂了 PersistentPreRun）。
2. `--no-preflight` 提示只在支援該旗標的路徑（`run`）出現；`discover`、單一入口、寫入型擋下路徑不印。
3. `discover`（含單一入口 `ramplio <網址|curl>`）在探測前送 1 發預檢（沿用 `preflightOnce`，帶完整 header／body）：
   - 連不上（`reporter.IsReachabilityFailure`）→ 印白話原因，不探測、不存歷史、不寫 baseline／scenario，exit 1。
   - 連得上（含慢、HTTP 錯誤碼、逾時）→ 照現行規則繼續探測。
   - 寫入型方法沒加 `--allow-write` 的既有單發預檢流程不變（不能變成送 2 發）；加了 `--allow-write` 的寫入型，同樣先預檢再探測（預檢那 1 發與探測合計的寫入次數在 CHANGELOG 說明）。
4. 預檢沒收到回應（`StatusCode == 0` 且非連不上，例如逾時）時，不印 ✓ 也不印「預檢通過」，改成「⚠ 預檢逾時：<秒數> 內沒有回應（目標：<遮罩網址>），照樣開始測試」之類的說實話措辭；不印全是「—」的連線分解。

### 非目標

- 不幫 discover 加 `--no-preflight`（連不上就沒有探測意義）。
- 不改 `preflightTimeout`（8s）、不改錯誤分類、不改 `preflightOutcomeMessage`（寫入型擋下訊息，卡 1 已修過）。
- 不改 discover 的容量判定與報告措辭（連不上已在預檢擋下）。

### 驗收情境（給定／當／則／對應測試）

1. 給定連不上的目標，當 `run --url`，則 stderr／stdout 合計「預檢失敗」只出現 1 次，且不含 `Usage:`；exit 非 0。→ `TestRunPreflightErrorPrintedOnce`
2. 給定 `run --nonexistent-flag`，則仍顯示 `Usage:`（防退步）。→ `TestUnknownFlagStillShowsUsage`
3. 給定連不上的目標，當 `discover --url … --method POST`（未加 --allow-write），則輸出不含 `--no-preflight`；`run --url` 的同樣情況仍含。→ `TestNoPreflightHintOnlyOnRun`
4. 給定 `httptest` 起了再關掉（或監聽後立刻關閉的 port），當 `discover --url` 與單一入口 `ramplio <url>`，則 exit 非 0、輸出含預檢失敗原因、不含「吃力」與「容量報告」、沒有產生歷史紀錄。→ `TestDiscoverAbortsWhenUnreachable`、`TestSmartEntryAbortsWhenUnreachable`
5. 給定可連線的 httptest，當 `discover`，則仍正常探測（server 收到 預檢 1 發＋探測流量），報告照舊。→ 既有 discover 測試照綠＋必要時調整請求數斷言（調整處記 Decisions）
6. 給定寫入型未加 --allow-write，則 server 仍只收到 1 個請求。→ 既有 `TestRootWriteMethodOnlyPreflights` 等照綠
7. 給定一個接受連線但不回應、讓預檢逾時的 server（可把 `preflightTimeout` 改為可注入的變數縮短測試時間，記 Decisions），則輸出不含「✓ 預檢通過」、含「逾時」。→ `TestPreflightTimeoutNotReportedAsPass`

1、3、4、7 修前必須紅。

### 實作計畫（檔案）

- `cmd/ramplio/main.go`：SilenceErrors／SilenceUsage 策略。
- `cmd/ramplio/preflight.go`：`--no-preflight` 提示改由呼叫端決定（參數或選項）；逾時措辭；必要時讓 timeout 可注入。
- `cmd/ramplio/discover.go`：`runDiscover` 探測前預檢。
- `cmd/ramplio/run.go`：配合 preflight 簽名調整（若需要）。
- `cmd/ramplio/smartentry.go`：只在需要時（理論上走 runDiscover 即可，不改為佳）。
- 測試：新增 `cmd/ramplio/errorux_test.go`；必要時調整 `discover_test.go`、`smartentry_test.go`、`preflight_test.go` 的請求數斷言。
- `CHANGELOG.md`：[Unreleased]「修正」加一條（不動歷史區塊）。

先讀：`main.go` 的 `newRootCmd`／typo 建議（卡 1 加的 `SilenceUsage`）、各子指令是否已有 `SilenceUsage`（report／compare 在卡 2a 設過）、`preflight.go` 全檔、`discover.go` 的 `runDiscover`／`blockWrite`。

### 完成檢查

`go test ./cmd/ramplio/... -run 'PrintedOnce|StillShowsUsage|NoPreflightHint|AbortsWhenUnreachable|TimeoutNotReportedAsPass'`（修前紅、修後綠），接著 `go test -race ./...`、`go build ./...`、`go vet ./...`、`gofmt -l .`；golangci-lint 本機沒裝 → 待 CI 確認 ✅（PR #6 CI lint pass；避免 gocritic sloppyReassign、govet shadow）。

### 驗證（端到端，第 3 段在主對話做）

重跑 Context 的 4 個重現指令，逐一對照。

## Decisions

- 2026-11-30 discover 不加 `--no-preflight`（使用者確認規格）。
- 2026-11-30 為了讓情境 1、2 能測「main 實際印出什麼」，`main.go` 抽出 `execute(root, errW) int`（main 只呼叫它）；寫測試前先做這個純重構（行為不變），RED 才是因預期原因而非編譯失敗。
- 2026-11-30 `preflightTimeout` 由 const 改 var（只為測試縮短，情境 7 設 300ms 並在 Cleanup 還原；本套件沒有 `t.Parallel`，不會有 race）。預設值仍 8s。
- 2026-11-30 SilenceUsage 依 cobra v1.8.0 實際順序（ParseFlags → ValidateArgs → PersistentPreRun → ValidateRequiredFlags）放在 root 的 `PersistentPreRun`；子指令都沒自訂 PersistentPreRun。**超出規格一點**：`validate` 有 `MarkFlagRequired`，必填檢查在 PreRun 之後，所以 PreRun 內先呼叫 `ValidateRequiredFlags()`，有缺才保留 Usage；情境 2 測試多一個「缺必填旗標」子案例守住。root RunE 原本的 `cmd.SilenceUsage = true` 已被涵蓋，移除。
- 2026-11-30 錯誤行改由 main 印、不再有 cobra 的 `Error: ` 前綴（原本兩行都出現，現只留 main 那行）。旗標錯誤時順序為 Usage 在前、錯誤行在後。
- 2026-11-30 `--no-preflight` 提示：`runPreflight` 簽名不變（固定提示，只有 run 用），`preflightOnce` 加 `offerSkip bool`，blockWrite 與新的 discover 預檢傳 false。因此 `run.go`、`smartentry.go` 都沒改。
- 2026-11-30 沒收到回應的措辭：逾時印「⚠ 預檢逾時：8s 內沒有回應（目標：…），照樣開始測試」；其他沒回應（例如 conn_reset）不寫「逾時」，印「⚠ 預檢沒有收到回應（<錯誤類別>，目標：…），照樣開始測試」。`printPreflightBreakdown` 只在有狀態碼時呼叫，移除「無回應」分支。
- 2026-11-30 discover 預檢放在寫入守門之後、印「容許值」之前，預檢輸出後補一個空行；`--save-scenario` 的本機檔案檢查仍在預檢之前（不用網路就能擋的先擋）。
- 2026-11-30 既有測試不需調整請求數：可連線 discover 的既有斷言都是「大於 1」，寫入型擋下的「恰好 1」走 blockWrite、沒變。
- 2026-11-30 第 5 段 M1：`preflightOnce` 在送完請求後檢查**呼叫端**的 ctx（不是預檢自己的逾時 ctx），已取消就回傳 `預檢被中斷：%w` 包住 `ctx.Err()`，不分類、不印任何結果。`runDiscover` 沒有另加「預檢後檢查 ctx」：預檢回錯誤就直接 return，等效且不重複；預檢回 nil 到開始探測之間被中斷的極短窗口，交給既有的 interrupted 處理（不存歷史、`--save-scenario` 拒寫；`--save-baseline` 仍照既有行為寫出部分結果，不在本卡範圍）。blockWrite 與 run 走同一函式，一併受益；單一入口寫入型被中斷時因此改為 exit 1（原本會印未回應訊息再 exit 0）。
- 2026-11-30 第 5 段 M2、M3、L1：這三項是補測試覆蓋，實作已符合，測試加上時就是綠（不是修 bug）。M2(a) 用 POST＋`--allow-write`＋`-H`＋`--body`，同時涵蓋「加了 --allow-write 的寫入型先預檢再探測」。
- 2026-11-30 第 5 段 L2、L3：`preflightTimeout` 註解標明不可平行測試；CHANGELOG 補旗標錯誤的輸出順序與無 `Error:` 前綴，另補一句預檢期間 Ctrl-C 不探測不寫檔（M1 的對外行為）。
- 2026-11-30 第 5 段第 2 輪 M1'：`TestDiscoverPreflightSendsHeadersThenProbes` 原本只驗第一發帶 header／body，但探測自己的第一發也帶，拿掉預檢仍會綠；加斷言「預檢通過」出現且早於「正在探測」，確保第一發真的是預檢。
- 2026-11-30 複審 LOW 不處理：(1) 預檢回 nil 到開始探測之間被中斷的微秒級空檔，交給既有 interrupted 處理；(2) 錯誤訊息中英混用（例如 `預檢被中斷：context canceled`、`目標無法連線（conn_refused）`），沿用既有錯誤類別字串，不在本卡改；(3) run 路徑的預檢用 `cmd.Context()`，預檢期間沒有掛訊號 ctx，中斷檢查實際上不會觸發（Ctrl-C 直接結束行程），行為與修前相同。

## History

- 2026-11-30 開卡，實測重現 4 個問題，規格經使用者確認。
- 2026-11-30 第 2 段：先抽 `execute`、`preflightTimeout` 改 var（純重構），新增 `errorux_test.go`（6 個測試）。修前跑完成檢查：情境 1 紅（「預檢失敗」出現 2 次——`Error: 預檢失敗…` 與 main 那行——且含整頁 `Usage:`）；情境 3 discover／單一入口兩個子案例紅（輸出含「（確定要照跑可加 --no-preflight 略過這項檢查）」）；情境 4 兩個測試紅（`An error is expected but got nil`，連不上仍探測並 exit 0）；情境 7 紅（輸出 `✓ 預檢通過：…（無回應，總共 301ms）` 加全「—」的連線分解、不含「逾時」）；情境 2 一開始就綠（防退步）。實作後同指令全綠。
- 2026-11-30 第 3 段：`go test -race ./...` 16 個套件全 ok（cmd/ramplio 120s）；`go build ./...` ok；`go vet ./...` ok；`gofmt -l .` 無輸出；golangci-lint 本機未安裝，待 CI 確認 ✅（PR #6 CI lint pass）。情境 5、6 由既有 discover／smartentry 測試照綠證明（`TestRootWriteMethodOnlyPreflights`、`TestDiscoverWriteMethodRequiresAllowWrite` 仍是恰好 1 發）。端到端用新編 binary 重跑 Context 4 個指令：run／discover POST／discover GET 連 127.0.0.1:1 都只印一次「預檢失敗」、無 Usage、exit 1，discover 不提 `--no-preflight`、沒產生 `.ramplio`；`ramplio http://127.0.0.1:1/` exit 1 不探測；`run --url http://10.255.255.1/` 印「⚠ 預檢逾時：8s 內沒有回應」；`run --nonexistent-flag` 仍有 Usage。
- 2026-11-30 commit：9596805（fix：main／preflight／discover＋測試）、2f54e77（docs：CHANGELOG）。
- 2026-11-30 第 4 段獨立審查：無 CRITICAL／HIGH；M1–M3、L1–L3 進第 5 段。
- 2026-11-30 第 5 段第 1 輪：先加 6 個測試。M1 兩個紅、原因符合預期：`TestPreflightCanceledReturnsError` 得到 `An error is expected but got nil`；`TestDiscoverCanceledDuringPreflightWritesNothing` 輸出「⚠ 預檢沒有收到回應（other，…），照樣開始測試」後接「正在探測吞吐容量…」與容量報告，回傳 nil。M2(a)(b)、M3、L1 加上即綠。修正後完成檢查加新測試全綠（含既有 `TestSaveScenarioRefusesInterrupted*`）；`go test -race ./...` 16 個套件全 ok（cmd/ramplio 重跑 122s，其餘 cached）；`go build ./...`、`go vet ./...` ok；`gofmt -l .` 無輸出；golangci-lint 待 CI 確認 ✅（PR #6 CI lint pass）。
- 2026-11-30 第 5 段 commit：ca50cd6（fix：preflight 中斷＋測試＋註解）、9c0a583（docs：CHANGELOG）。
- 2026-11-30 第 4 段複審：無 CRITICAL／HIGH；M1' 進第 5 段第 2 輪，LOW 三項不處理（見 Decisions）。
- 2026-11-30 第 5 段第 2 輪：加順序斷言後，暫時拿掉 `runDiscover` 的預檢確認轉紅——`TestDiscoverPreflightSendsHeadersThenProbes` 失敗於 `"-1" is not greater than or equal to "0"`（Messages：要先印預檢結果），即輸出沒有「預檢通過」；還原 discover.go（`git diff` 無差異）後同測試綠。完成檢查全綠；`go vet ./...` ok；`gofmt -l .` 無輸出。commit：a441bcd（test：順序斷言）。
- 2026-11-30 第 6 段：PR #6 CI 全綠（lint pass 20s、test pass 2m32s），待 CI 確認項已打勾。待使用者合併。
