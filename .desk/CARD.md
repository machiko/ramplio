# CARD：探測結果一鍵存成情境、首頁列出最近紀錄（卡 G3）

- 分支：`feat/dashboard-g3`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/dashboard-g3`）
- 基準：`main` @ c5de2f1（G1、G2a、G2b 已合併，尚未發版）
- 規模：一般（含資安面：新端點會讀磁碟上的紀錄檔，並輸出含請求內容的情境檔）
- 狀態：第 4 段獨立審查通過（無 CRITICAL／HIGH）；第 5 段第 1 輪修正完成（2026-12-01），整套測試全綠，待複審／交付。golangci-lint 待 CI 確認；未做瀏覽器／手動端到端試跑

## 規格

### Context

GUI 路線的最後一張（2026-11-30 與 agy 的共識）。G1 讓 GUI 跑完會自動留存到 `.ramplio/runs/`，並跟上一次比較；G2a、G2b 讓首頁能貼網址或 curl、預檢、調整參數再跑。目前還缺兩件事：

1. GUI 的探測跑完只看得到數字。要把結果變成「可以重跑、退步就 fail」的情境檔，仍然得回 CLI 加 `--save-scenario` 重跑一次。
2. GUI 看不到過去的紀錄。要看，得自己去翻 `.ramplio/runs/*.json`，或在 CLI 下 `ramplio report`。

使用者裁決（2026-12-01）：
- 轉情境**只做下載**，內容跟 CLI 的 `--save-scenario` 逐字相同；不載入情境預覽，伺服器也不寫檔。
- 最近紀錄做**清單＋開 HTML 報告**；不做「填入首頁再跑」。

### 目標

1. **探測結果頁加「下載情境檔」：**
   - 探測完成、沒被中斷、而且安全上限大於 0 時，結果頁顯示按鈕。
   - 按下後下載 `scenario.yaml`，內容由 CLI 同一段程式產生（`buildSavedScenario`＋`renderSavedScenario`）。憑證改成 `{{環境變數}}`，跟 CLI 一樣。
   - 下載後，結果頁顯示跟 CLI 相同的說明：
     - 負載與門檻；
     - 要 `export` 的環境變數名稱（不顯示值）；
     - 網址路徑照原文保存、body 是明文的警告；
     - 重跑指令 `ramplio run --scenario scenario.yaml`。
   - 不符合條件時不顯示按鈕；API 會回錯誤，訊息跟 CLI 相同。
2. **首頁加「最近紀錄」：**
   - 讀 dashboard 的紀錄目錄（跟 CLI 共用），新的在前，最多 10 筆。
   - 每筆顯示：時間、模式（快速測試或探測）、目標（存檔時就遮罩過），以及數字。快速測試顯示 p95、RPS、錯誤率；探測顯示安全上限。
   - 有報告的紀錄（快速測試）可以「開報告」，下載的 HTML 跟 CLI 的 `ramplio report` 對同一筆紀錄的輸出相同。探測紀錄沒有報告，只顯示數字。
   - 首頁每次顯示時重新讀取，跑完回首頁就看得到新的一筆。
   - 用 `--no-history` 啟動時，清單顯示「這次啟動沒有開啟紀錄」。無效的紀錄檔跳過，不影響其他筆。

### 非目標

- 情境不載入 dashboard 預覽，不在伺服器端寫檔，也不改 CLI `--save-scenario` 的行為。
- 最近紀錄不做「填入首頁再跑」（紀錄裡沒有 header／body，網址也遮罩過），不做刪除、篩選、分頁、趨勢圖。
- 情境模式（上傳或精靈產生）的 GUI 執行仍然不自動留存（沿用 G1 的非目標）。
- 不處理 G1、G2a、G2b 記錄的 LOW。

### 驗收情境（給定／當／則／對應測試）

1. **轉情境：** 給定 GUI 探測完成、安全上限 > 0；當按「下載情境檔」；則下載到 `scenario.yaml`，內容跟 CLI 對同一個請求、同一個安全上限和容忍度產出的檔案逐字相同，結果頁顯示重跑指令。
   - 測試：`TestDashScenario_MatchesCLIOutput`、`TestDiscoverScenarioUI_ButtonAndHint`。
2. **憑證不外洩：** 給定探測請求帶 `Authorization: Bearer SECRET` 和 `?token=QSECRET`；當下載情境；則 YAML 和 API 回應都找不到 `SECRET` 和 `QSECRET`，只列出環境變數名稱。
   - 測試：`TestDashScenario_NoSecretInYAMLOrResponse`。
3. **沒有可存的結果：** 給定探測被中斷、安全上限是 0，或還沒探測過；當呼叫 API；則前兩種回 409，訊息跟 CLI 相同；沒探測過回 404。前端在這些情況不顯示按鈕。
   - 測試：`TestDashScenario_InterruptedIs409`、`TestDashScenario_ZeroSafeLimitIs409`、`TestDashScenario_NoDiscoverIs404`。
4. **最近紀錄：** 給定紀錄目錄裡有 CLI 和 GUI 存的 12 筆，混合快速測試和探測；當開首頁；則列出最新的 10 筆，新的在前，欄位正確。快速測試標示有報告，探測沒有。
   - 測試：`TestHistoryList_NewestTenWithSummary`、`TestHistoryUI_ListOnHome`。
5. **開報告：** 給定一筆有報告的紀錄；當按「開報告」；則下載的 HTML 跟 `reporter.WriteHTMLFromReport` 對該筆的輸出相同。
   - 測試：`TestHistoryReport_MatchesRecord`。
6. **路徑安全：** 當 `id` 是 `../x`、絕對路徑、含 `/` 或 `\`、不存在的檔名，或指向探測紀錄（沒有報告）；則回 404，而且不讀 `runs/` 以外的檔案。
   - 測試：`TestHistoryReport_RejectsTraversalAndUnknown`（含在 `runs/` 外放一個誘餌檔，斷言內容沒出現）。
7. **關閉紀錄與壞檔：** 用 `--no-history` 啟動時，API 回 `disabled: true`，首頁顯示提示；紀錄目錄裡有一個壞掉的 JSON 時，其他筆照常列出。
   - 測試：`TestHistoryList_DisabledWhenNoHistory`、`TestHistoryList_SkipsInvalidRecords`。
8. **存取控制與輸出轉義：**
   - 三個新端點都要 token；POST 端點擋跨站請求（403）。
   - 目標字串含 `<script>` 時，前端當純文字顯示（不用 `v-html`）。
   - 測試：`TestHistory_API_RequiresToken`、`TestDiscoverScenario_API_CrossOriginRejected`、`TestHistoryUI_NoVHTML`。
9. **CLI 不變：** `discover --save-scenario` 的檔案和終端輸出跟改之前逐字相同。
   - 測試：既有的 save-scenario 測試不改預期，全部通過。

### 技術檢查點

- `POST /api/discover/scenario`：回 JSON `{filename, yaml, safe_limit, ramp, hold, p99_ms, error_rate_pct, env_names, path_warning, body_warning}`，前端用 blob 下載；用 POST 是為了套上同源守門。
- `GET /api/history`：回 `{disabled, runs:[{id, created_at, kind, target, p95_ms, rps, error_rate_pct, safe_limit, has_report}]}`。`id` 是紀錄檔的 basename。
- `GET /api/history/report?id=<basename>`：先跑 `history.List`，在結果裡找 `filepath.Base(Path) == id` 的那一筆，找到才輸出。不能用 `id` 拼路徑去讀檔。
- 控制器在探測結束時保存：最後一次探測的請求（記憶體內）、容忍度、安全上限、是否中斷。新的一次探測開始時清掉。
- CLI 的說明文字抽成共用的結構（例如 `savedScenarioNotes`），CLI 和 API 都從它產生輸出。放在獨立的 refactor commit，不改任何測試預期。

### 資安檢查點

- **授權與越權：**
  - 三個端點都套 `requireToken`，POST 端點再套 `guardOrigin`。
  - 負向測試：沒 token 回 401，跨站請求回 403，路徑穿越回 404。
- **個資與憑證：**
  - 情境 YAML 沿用 CLI 的敏感值替換；API 回應不含 header 值和原始網址。
  - 最近紀錄只顯示存檔時已經遮罩的 target，不回 `target_key` 或指紋。
- **檔案存取：** 只讀 `history.List` 列得出來的檔案，不用使用者輸入拼路徑。
- **稽核紀錄、相依套件、機密設定：** 無影響，沒有新增相依套件。

### 實作計畫（檔案）

- `cmd/ramplio/savescenario.go`：抽出說明結構（refactor commit）。
- `cmd/ramplio/dashcontrol_discover.go`：保存最後一次探測的請求和結果條件。
- `cmd/ramplio/dashcontrol_history.go`（新）：`DiscoverScenario()`、`History()`、`WriteHistoryReport(id, w)`。
- `cmd/ramplio/dashcontrol_history_test.go`（新）。
- `internal/dashboard/controller.go`：介面新增 3 個方法，以及回應型別。
- `internal/dashboard/server.go`：3 條路由。
- `internal/dashboard/server_history_test.go`（新）、`server_test.go`（mock 補方法）。
- `internal/engine/bench_test.go`：補測試替身的方法（介面新增方法，必要的改動）。
- `internal/dashboard/templates/dashboard.html`：首頁的最近紀錄區塊、探測結果頁的下載按鈕和說明。
- `internal/dashboard/dashboard_ui_test.go`：前端字串斷言。
- `CHANGELOG.md` 的 [Unreleased]、`docs/getting-started.md` 的 dashboard 段落。

### 完成檢查

`go test ./cmd/ramplio/... ./internal/dashboard/... -run 'DashScenario|DiscoverScenario|HistoryList|HistoryReport|HistoryUI|History_API'` 先紅後綠，接著跑：

- `go test -race ./...`
- `go build ./...`
- `go vet ./...`
- `gofmt -l .`
- golangci-lint：本機沒裝，待 CI 確認。

## Decisions

- 2026-12-01：轉情境只做下載，伺服器不寫檔（使用者裁決）。理由：沿用 CLI 的格式與憑證替換，伺服器不用處理寫檔路徑。
- 2026-12-01：最近紀錄做清單＋開報告，不做再跑（使用者裁決）。理由：紀錄裡沒有 header／body，網址也遮罩過，「再跑」只有部分紀錄能用，容易讓人困惑。

- 2026-12-01：計畫外改動 `cmd/ramplio/dashcontrol.go`。理由：`dashController` 結構定義在這個檔，保存最後一次探測必須加一個欄位（`lastDiscover`）；型別與邏輯放在計畫內的 `dashcontrol_discover.go`／`dashcontrol_history.go`，這裡只多一行欄位與檔案職責註解。
- 2026-12-01：`dashcontrol_history_test.go` 在 G1 已存在（不是新檔），G3 的 controller 測試附加在檔尾。
- 2026-12-01：`DiscoverResultSnap` 新增 `interrupted`（`/ws` 會帶出）。理由：前端要知道探測是否被中斷才能決定顯示按鈕；原本只能從 breaking_point／exhausted 猜，實測被停止的探測會呈現 `safe_limit:5, exhausted:true`，猜不準。
- 2026-12-01：拒絕訊息抽成 `errScenarioInterrupted`／`errScenarioZeroLimit`，CLI 與 API 共用；共用入口 `scenarioFromProbe` 只產生內容不寫檔，CLI 再自己 `writeNewFile`。
- 2026-12-01：`path_warning`／`body_warning` 回字串（跟 CLI 同一份文字，不適用時是空字串），不是布林，讓前端不用自己複製文案；`env_names` 沒有憑證時回空陣列。「這些環境變數沒設時會送出空值」與重跑指令前綴寫在前端模板，由 UI 測試釘住字串。
- 2026-12-01：錯誤對應：新增 `dashboard.ErrNotFound` → 404；`/api/discover/scenario` 其他錯誤（含模板標記、環境變數撞名）一律 409；`/api/history` 讀不到目錄回 500。
- 2026-12-01：`/api/history/report` 的 `Content-Disposition` 檔名固定 `ramplio-report.html`（不把 id 放進 header），前端下載時另取 `ramplio-report-<id>.html`。
- 2026-12-01：最近紀錄的 `kind: run` 一律標「快速測試」（照規格；CLI `run --scenario` 的紀錄也會標成快速測試）。
- 2026-12-01：規格用語調整（使用者裁決，第 5 段第 1 輪）：最近紀錄把 `kind: run` 標成「壓測」，取代上一條的「快速測試」。理由：CLI `run --scenario` 也存成 `run`，標「快速測試」不精準。前端斷言、docs、CHANGELOG 同步改用語。
- 2026-12-01：審查 L4 修正：`/api/history`、`/api/history/report` 讀目錄失敗（非 ErrNotFound）回固定訊息「讀取紀錄失敗，詳細原因請看啟動 ramplio 的終端機」，原始錯誤（含本機路徑）以 `fmt.Fprintf(os.Stderr, "warning: …")` 記在伺服器端（沿用 cmd 層既有寫法；`internal/dashboard` 原本沒有 logger）。`/api/discover/scenario` 的 409 訊息是 CLI 的拒絕文字、不含路徑，維持原樣。
- 2026-12-01：審查不處理項（使用者裁決）：M3 前端只有字串斷言（沿用專案慣例，沒有 JS 測試框架）；L5 `lastDiscover` 保留到下一次探測開始（含憑證，只在記憶體）；L6 中斷判定以 `runDiscover` 結束時的 `ctx.Err()` 為準。

## History

- 2026-12-01：開卡，從 `main` @ c5de2f1 建 worktree，寫規格。
- 2026-12-01：使用者確認規格。
- 2026-12-01：第 2 段 refactor：把 `savescenario.go` 的說明與拒絕訊息抽成 `savedScenarioNotes`／`scenarioFromProbe`，CLI 輸出逐字不變，既有 save-scenario 測試不改預期全過。commit `e0c1bfb`。
- 2026-12-01：第 2 段 RED（先加型別與回 `not implemented` 的空殼讓測試能編譯）：完成檢查 15 個失敗——`DiscoverScenario: not implemented`、`History: not implemented`、`WriteHistoryReport: not implemented`；`中斷的探測結果應標示 interrupted: &{SafeLimit:5 … Interrupted:false}`；API 測試 `應回 409/404,得到 200`（路由不存在落到首頁）；`沒 token 應 401`、跨站應 403 不符；UI 測試 `找不到函式 downloadScenario`、`找不到函式 loadHistory`。`TestHistoryUI_NoVHTML` 是守門測試，現況本來就沒有 v-html，所以一開始就綠。
- 2026-12-01：第 2 段 GREEN：完成檢查 16 個測試全過（cmd/ramplio 7.1s、internal/dashboard 1.1s）。過程中修了兩處：測試 fixture 的快速測試紀錄補上 `CreatedAt`（共用 JSON fixture 沒有時間）；CSS 註解寫到「v-html」字樣被守門測試抓到，改寫註解。commit `0c72416`。
- 2026-12-01：第 3 段：`go test -race ./...` 全部 ok、`go build ./...`、`go vet ./...` 乾淨、`gofmt -l .` 無輸出；內嵌 JS 以 `node --check` 檢查語法通過。golangci-lint 本機沒裝，待 CI 確認。手動起 dashboard 打 API 的試跑被權限擋下，未做。
- 2026-12-01：文件：CHANGELOG [Unreleased] 新增兩條、`docs/getting-started.md` dashboard 段落補兩段；與本 CARD 更新同一個 docs commit。
- 2026-12-01：補記：上一筆 docs commit 為 `e895bb9`。
- 2026-12-01：第 4 段獨立審查通過，無 CRITICAL／HIGH；使用者裁決第 5 段第 1 輪修 M1、M2、L4 與「壓測」標示。
- 2026-12-01：第 5 段第 1 輪，新測試先跑：M1 `TestDiscoverScenario_API_ErrorMapping` 新增即綠（實作本來就正確）；M2 `TestDashScenario_ClearedWhenNewDiscoverStarts` 新增即綠；L4 `TestHistory_API_MethodAndReadErrorHidePath`、`TestHistoryReport_API_ReadErrorHidesPath` 紅——`"讀取紀錄目錄 /Users/someone/project/.ramplio 失敗: permission denied" should not contain "/Users/someone/project/.ramplio"`、`does not contain "讀取紀錄失敗"`（其中 405 斷言新增即綠）。
- 2026-12-01：修正後上述 4 個與 `TestHistoryUI_*` 全過；`go test -race ./...` 全部 ok、`go build ./...`、`go vet ./...` 乾淨、`gofmt -l .` 無輸出。commit `971a170`。
