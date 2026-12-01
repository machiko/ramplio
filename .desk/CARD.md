# CARD：GUI 開跑前先預檢、跑完能微調再跑（卡 G2b）

- 分支：`feat/dashboard-g2b`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/dashboard-g2b`）
- 基準：`main` @ 2000c79（G1、G2a 已合併，尚未發版）
- 規模：一般（含資安面：預檢會對目標送出 1 個真實請求，要遵守寫入守門）
- 狀態：第 4 段審查通過（無 CRITICAL／HIGH）；第 5 段第 1 輪修完 M1、M3、L1、L2（2026-11-30），等複審；golangci-lint 待 CI 確認

## 規格

### Context

G2a 讓首頁能貼網址或 curl 開跑，但還差兩件事：

| # | 現況 | 位置 |
|---|---|---|
| 1 | GUI 開跑前不做預檢；網址打錯、服務沒開、TLS 有問題，要等整輪壓測跑完看到 100% 錯誤才知道 | `cmd/ramplio/dashcontrol.go` 的 `Start` 沒有預檢 |
| 2 | CLI 的預檢 `preflightOnce` 只會把結果印成文字，GUI 拿不到結構化資料 | `cmd/ramplio/preflight.go:70-140` |
| 3 | 結果頁「Run Again」／「重新探測」只會回首頁，想改一個參數就得從頭再貼一次 | `dashboard.html:3017`、`:3203`、`resetSetup` `:3912` |

使用者決定（2026-11-30）：G2b＝結構化預檢面板＋結果頁「調整參數再跑」。

### 目標

1. **預檢重構（不改 CLI 輸出）：** 把 `preflightOnce` 拆成「量測並回傳結構化結果」和「把結果印成文字」兩步。CLI 印出的文字逐字不變。
2. **GUI 預檢：**
   - 首頁解析結果卡、快速測試設定頁、探測設定頁都有「預檢」按鈕，送 1 個真實請求（帶上 header 和 body），顯示結果面板：
     - 通過：HTTP 狀態碼、總時間、DNS／連線／TLS／首位元組分解（沿用連線時註明）。
     - 有連上但沒回應（逾時或被重設）：黃色警告，可以照跑。
     - 連不上（DNS、拒絕連線、TLS）：紅色面板，附原因與建議（沿用 `reporter.ExplainErrorKind` 的文案）；開跑按鈕仍可按，但要再按一次「仍要開跑」確認。
   - 安全方法（GET／HEAD／OPTIONS 且沒有方法覆寫）解析後自動預檢一次；寫入型要先勾選寫入確認，預檢按鈕才能按，不會自動送出。
   - 預檢結果裡不出現 header 值、body 內容；網址照舊遮罩。
3. **調整參數再跑：**
   - 快速測試、探測、情境模式的結果頁加上「調整參數再跑」，帶回對應設定頁，上一次的方法、網址、header、body、VU／RPS、時間、探測參數都已帶入。
   - 寫入確認一律重設，要重新勾選（每一輪都是新的一批寫入）。
   - 重新整理後瀏覽器沒有上一次的 header／body（後端不回傳），這時按鈕改成回首頁，並提示「重新整理後無法帶回 header／body，請重新貼上」。
   - 原本的「Run Again」／「重新探測」（回首頁）保留，改名為「回首頁」。

### 非目標

- 不改 CLI `run` 預檢丟掉 header／body 的既有問題（`run.go:138-144`，另開卡）。
- 預檢不併入開跑流程（開跑前不強制自動預檢），不做定期健康檢查。
- guided 模式的「建議重試」已經能帶回參數，不另外加「調整參數再跑」。
- 不改 G2a 的寫入守門規則。

### 驗收情境（給定／當／則／對應測試）

1. **CLI 不變：** 預檢重構後，既有 `preflight_test.go` 等 CLI 測試的預期字串不需要改就全部通過。（重構 commit 獨立，不改任何測試預期）
2. **預檢通過：** 給定本機 httptest 目標 → 當 POST `/api/preflight`（GET）→ 則回 200，JSON 有 `outcome: "pass"`、狀態碼、總時間與各階段時間。（server／controller 測試）
3. **連不上：** 給定一個沒有在聽的 port → 則 `outcome: "unreachable"`，附 title／cause／action，HTTP 仍回 200（預檢本身成功執行）。（controller 測試）
4. **逾時：** 給定目標延遲超過預檢上限 → 則 `outcome: "no_response"`。（controller 測試；上限可在測試中調短）
5. **寫入守門：** 當預檢 POST／DELETE 或帶方法覆寫、沒帶 `allow_write` → 400，目標收到 0 個請求；帶了 → 目標剛好收到 1 個請求，且帶有 header 和 body。（負向＋正向測試）
6. **不外洩：** 預檢帶 `Authorization: Bearer SECRET`、body `PWD123`、網址 `?token=QSECRET` → 回應 JSON 裡沒有 `SECRET`、`PWD123`、`QSECRET`。（測試）
7. **前端：** 安全方法解析後自動呼叫預檢；寫入型在勾選前預檢按鈕 disabled 且不自動呼叫；連不上時開跑需要二次確認。（UI 字串測試＋瀏覽器實測）
8. **調整參數再跑：** 快速測試跑完 → 按「調整參數再跑」→ 回到快速測試設定頁，欄位與上一輪相同、寫入勾選是空的；探測、情境同理；重新整理後按鈕改成回首頁並顯示提示。（UI 字串測試＋瀏覽器實測）

### 技術檢查點

- `internal/dashboard` 不 import engine；預檢在 controller 執行，Controller 介面新增 `Preflight(PreflightRequest) (PreflightReport, error)`。
- `/api/preflight` 走 G1 的 Host 白名單、同源守門、`requireToken`，以及 G2a 的 1 MiB 上限、header／網址驗證、寫入守門（重用 `checkWriteAllowed`、`validateHeaders`、`checkHTTPURL`）。
- 預檢可以在壓測進行中執行（只送 1 個請求，不動 controller 的執行狀態）；用 `-race` 驗證沒有共享狀態。
- 預檢逾時沿用 `preflightTimeout`（8s）；測試用可注入的較短值。

### 資安檢查點

- 越權被拒的負向測試：驗收 5（寫入守門）、`/api/preflight` 跨站 Origin → 403、設 token 時沒帶 → 401。
- 個資遮罩：驗收 6。
- 稽核紀錄、相依、機密設定：無。

### 實作計畫（檔案）

- `cmd/ramplio/preflight.go`：拆出 `measurePreflight`（回傳結構化結果）與 `printPreflightReport`（印文字）；`preflightOnce` 改成兩者的組合。
- `cmd/ramplio/dashcontrol_preflight.go`（新）：controller 的 `Preflight`，套用寫入守門與驗證，把結構化結果轉成 `dashboard.PreflightReport`（遮罩網址）。
- `internal/dashboard/controller.go`：`PreflightRequest`、`PreflightReport` 型別與介面方法。
- `internal/dashboard/server.go`：`POST /api/preflight`。
- `internal/dashboard/templates/dashboard.html`：預檢按鈕與結果面板（首頁解析卡、快速測試、探測設定頁）、自動預檢、連不上時二次確認、結果頁「調整參數再跑」與「回首頁」、重新整理後的提示。
- `internal/engine/bench_test.go`：測試替身補 `Preflight` 空方法（介面新增方法後才能編譯）。
- 測試：`cmd/ramplio/dashcontrol_preflight_test.go`（新）、`internal/dashboard/server_preflight_test.go`（新）、`internal/dashboard/dashboard_ui_test.go`、`internal/dashboard/server_test.go`（只擴充 mock 與跨站守門路由清單）。
- `CHANGELOG.md` [Unreleased]、`docs/getting-started.md` dashboard 段落。

### 完成檢查

`go test ./internal/dashboard/... ./cmd/ramplio/... -run 'Preflight|Rerun'` 先紅後綠；另跑既有 `go test ./cmd/ramplio/ -run 'Preflight'` 確認 CLI 預檢測試未改預期仍綠；接著 `go test -race ./...`、`go build ./...`、`go vet ./...`、`gofmt -l .`；golangci-lint 待 CI 確認。

## Decisions

- 2026-11-30（使用者）G2b 範圍＝結構化預檢面板＋結果頁「調整參數再跑」。
- 2026-11-30（規格預設，使用者確認規格時一併確認）安全方法解析後自動預檢、寫入型要勾選後手動預檢；連不上時不擋開跑，但要二次確認；「調整參數再跑」一律重設寫入確認。
- 2026-11-30（第 2 段實作）結構化結果型別 `preflightReport` 帶 `Timeout`，`printPreflightNoResponse` 改吃參數而非讀全域；CLI 傳入的仍是 `preflightTimeout`，輸出不變。controller 的預檢上限沿用同一個全域變數（測試可改短），不另加欄位，所以 `dashcontrol.go` 不用動。
- 2026-11-30（第 2 段實作）`/api/preflight` 回應不放 `Result.Error` 原文：Go 的 `url.Error` 字串會帶完整網址（含 `?token=`），只回 `error_kind` 與 `ExplainErrorKind` 文案。非輸入錯誤回 500（實務上不會發生：controller 用背景 context，不會被中斷）。
- 2026-11-30（第 2 段實作）預檢面板做成一個 Vue 元件 `preflight-panel`，三處共用；每處一份狀態（`pf.home／url／discover`），目標的網址、方法、header、body 一改就清掉舊結果；用 `seq` 丟掉過期回應。首頁按「快速測試／探測」時把首頁的預檢結果一起帶到設定頁，所以首頁連不上時，二次確認發生在設定頁的開跑按鈕（首頁兩顆按鈕只是換頁，不是開跑）。
- 2026-11-30（第 2 段實作）「重新整理後按鈕改成回首頁」的做法：沒有上一輪參數時不顯示「調整參數再跑」，只留「回首頁」並顯示提示；guided 結果頁不顯示提示（非目標，guided 有自己的「建議重試」）。精靈產生後直接跑（`generateAndRun`）也算情境模式，「調整參數再跑」回精靈頁（表單本來就保留著）。

- 2026-11-30（第 5 段第 1 輪，使用者裁決修 M1、M3、L1、L2）`Controller.Preflight` 改成 `Preflight(ctx, req)`：handler 傳 `r.Context()`，`measurePreflight` 從它衍生 8s 上限，瀏覽器斷線就提前結束。介面改簽章，照 G2a 前例同步改 `server_test.go` 的 mock（多了鎖與可卡住的 channel，供並行測試）與 `internal/engine/bench_test.go` 的替身，兩者都在實作計畫內。被取消的預檢回非輸入錯誤，handler 對應 500（瀏覽器已斷線，實際收不到）。
- 2026-11-30（第 5 段第 1 輪）同時預檢上限 4 個的 semaphore 放在 `dashboard.Server`（`preflightSlots`，傳輸層的限流），不放 controller：不必新增錯誤型別，也不用改 `dashcontrol.go`。滿了立即回 429 與中文訊息，不排隊；名額在 JSON 解析成功後才取，壞請求不佔名額。
- 2026-11-30（第 5 段第 1 輪）M1：`hasMethodQueryParam` 用 `new URL()` 讀 query key（不分大小寫比對 `_method`、`method`），網址解析失敗時保守視為有、不自動送。只擋自動預檢；手動按預檢與寫入守門規則不變（G2a 的守門不看 query，非目標）。
- 2026-11-30（第 5 段第 1 輪）依審查建議不處理：M2（前端只有字串測試；真正的行為證據是瀏覽器實測）；L3（`canPreflight` 已靠 `state.loading` 擋住重複送出）；L4（伺服器端預檢每次新建連線，`Reused` 分支實際不會出現，先保留，與 CLI 的輸出結構一致）。

## History

- 2026-11-30 第 1 段：讀 `preflight.go` 與 `dashboard.html` 結果頁後寫成規格，等使用者確認。
- 2026-11-30 第 2 段 refactor：`preflightOnce` 拆成 `measurePreflight`＋`printPreflightReport`，既有測試沒改；`go test ./cmd/ramplio/` 全綠後 commit `2854bbd`。
- 2026-11-30 第 2 段 RED：先加型別、介面方法與 stub（controller 回 `not implemented`、server 沒路由），再寫 `dashcontrol_preflight_test.go`（9 條）、`server_preflight_test.go`（8 條）、`dashboard_ui_test.go`（7 條），並把 `/api/preflight` 加進 `server_test.go` 的跨站守門清單。完成檢查 24 條全紅，原因都符合預期：controller 9 條 `not implemented`；server 8 條因為沒有路由被 `/` 接走回 200 HTML（跨站守門那條也因此不是 403）；UI 7 條是找不到 `runPreflight`／`canPreflight`／`guardUnreachable`／`rerunWithParams` 或標記字串。
- 2026-11-30 第 2 段 GREEN：實作 `dashcontrol_preflight.go`、`handlePreflight`、前端面板與再跑。完成檢查 `go test ./internal/dashboard/... ./cmd/ramplio/... -run 'Preflight|Rerun'` 全綠，commit `01592bb`（含 CHANGELOG、getting-started）。
- 2026-11-30 第 3 段：`go test -race ./...` 全部 ok；`go build ./...`、`go vet ./...` 通過；`gofmt -l .` 無輸出；內嵌 script 用 `node --check` 檢查語法通過；本機沒有 golangci-lint，待 CI 確認。瀏覽器實測（headless chromium＋本機 dashboard／目標，隨機 port、PATH 放假的 open）14 項全過：GET 解析後自動預檢通過、面板網址遮罩；寫入型 curl 不自動預檢、勾選前 disabled、勾選後可預檢、面板不含 SECRET／PWD123；連不上紅色面板，設定頁第一次按開跑只變成「仍要開跑」；快速測試跑完「調整參數再跑」帶回網址／3s／2 VU；POST 跑完再跑時方法仍是 POST、寫入勾選被清空；重新整理後顯示提示、沒有再跑按鈕；探測設定頁帶入首頁的預檢結果。探測與情境的「調整參數再跑」只有 UI 字串測試，沒在瀏覽器跑完整一輪（探測一輪要數分鐘）。
- 2026-11-30 第 5 段第 1 輪 RED：先把 `Preflight` 改成 `Preflight(ctx, req)`（ctx 暫不使用），同步改 mock 與 bench 替身讓測試能編譯；再加 7 條測試。其中 6 條紅，原因都符合預期：`TestPreflight_CanceledContextEndsEarly` 等滿 8s 才回、沒有錯誤；`TestPreflight_API_ConcurrencyLimitReturns429` 第 5 個拿到 200、controller 被呼叫 5 次（測試裡 3s 後自動放行，以失敗收場而不是卡住）；UI 的 M1 兩條找不到 `hasMethodQueryParam`；L1 找不到 `resetPreflight(dest)`；L2 開跑按鈕的 disabled 條件沒有 `pf.*.loading`。`TestPreflight_API_SlotsReleasedAfterCompletion` 是回歸防護，一開始就綠。
- 2026-12-01 第 5 段第 1 輪 GREEN：完成檢查 `go test ./internal/dashboard/... ./cmd/ramplio/... -run 'Preflight|Rerun'` 全綠；`go test -race ./...` 全部 ok（0 FAIL）；`go build ./...`、`go vet ./...` 通過；`gofmt -l .` 無輸出；內嵌 script `node --check` 通過；golangci-lint 待 CI 確認。這一輪沒有做瀏覽器實測（限制不開瀏覽器），前端修正的證據只有 UI 字串測試。修正 commit `39f28d8`。
