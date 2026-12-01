# CARD：儀表板首頁一個畫面看完（卡 H1）

- 分支：`fix/home-adv-links-gap`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/home-adv-gap`）
- 基準：`main` @ b552228（G1–G3 已合併，尚未發版）
- 規模：一般（改首頁版面與互動；不碰後端與安全守門）
- 狀態：第 5 段完成、logo 調整已 commit，主對話已用無頭瀏覽器確認兩種解析度無捲軸（2026-12-01）；第 6 段待 push

## 規格

### Context

使用者在 G3 實測後回報兩件事：首頁兩顆「進階」按鈕黏在一起；首頁太長，出現捲軸。本分支已經先做了兩個小修：

- `e9b948c`：進階按鈕加上間距。
- `eb5318e`：最近紀錄改成兩行，網址不再被擠成 `http://…`。

使用者要求首頁一個畫面看完、不出現捲軸，最高原則是 user friendly。

**量測（1440 寬）：** 閒置首頁總高約 1180px，「最近紀錄」從 801px 才開始；筆電常見可視高度約 800px。另外，`.home-view` 設了 `min-height: 100vh`，加上 56px 的頂部標題列，就算首頁空白也一定出現捲軸。

**2026-12-01 與 agy 兩輪論證的共識：**
- 兩個進階功能（上傳 HAR／YAML、精靈）都保留，但降為低調的一列。
  - 上傳是 GUI 唯一能跑多步驟情境、匯入 HAR 的入口，G3 下載的情境檔也要從這裡上傳。
  - 精靈是 GUI 唯一能產生變動參數情境的入口。
- 「其他方式」裡的「探測容量上限」「快速測試」兩張大卡片跟輸入框解析後的兩顆按鈕重複，而且點進去是空白設定頁，所以拿掉。
- 「帶我設定」是 PM 的主要路徑，獨立成一條橫幅，不跟進階功能混在一起。
- 預覽卡的兩顆開跑按鈕外觀等重，不設主次。探測會逐步加壓到每秒 500 個請求，不該誘導新手把它當主要選項。

使用者裁決（2026-12-01）：照共識開卡；輸入框按 Enter 觸發「下一步」，Shift+Enter 換行。

### 目標

1. **首頁一屏版面（由上而下）：**
   1. 緊湊的頂部標題（logo 縮小、留白縮小），副標不變。
   2. 輸入區：
      - `textarea` 預設 1 行，隨內容自動長高，最高 140px，超過時框內捲動。
      - 按鈕從「解析」改名「下一步」。
      - 下方一行提示：「貼網址或 curl，GET 會先送 1 個預檢請求，再選擇測試方式」。
   3. 「帶我設定」橫幅：一條輕量橫幅「不知道怎麼設定？帶我設定：回答幾個問題，自動配好測試 →」，點下進 guided。
   4. 進階列：一列兩顆小按鈕，「進階：上傳 HAR／YAML 情境（多步驟、登入）」「進階：用精靈產生情境檔（變動參數）」。
   5. 最近紀錄：
      - 預設 3 筆，維持兩行版。
      - 標題列右側「顯示全部 (N)」，在原處展開到最多 10 筆，可再收合。
      - 不到 4 筆時不顯示「顯示全部」。
   6. `.home-view` 改成 `min-height: calc(100vh - 56px)`。
2. **拿掉「其他方式」的三張大卡片：** 探測容量上限、快速測試這兩個入口改由輸入框解析後提供；帶我設定改用上面的橫幅。
3. **預覽卡兩顆按鈕等重：** 「⚡ 快速測試」和「📈 探測容量上限」外觀相同，各附一行白話說明：
   - 快速測試：「固定人數跑 30 秒，看穩不穩」
   - 探測容量上限：「逐步加壓，找出最多撐幾人」
4. **Enter 送出：** 輸入框按 Enter（未按 Shift，且不在輸入法組字中）等於按「下一步」；Shift+Enter 換行。貼上多行 curl 不受影響，換行照樣保留。
5. **文件同步：** README 的入口表、`docs/getting-started.md` 提到「解析」和首頁入口的段落、CHANGELOG [Unreleased]。

### 非目標

- 不改設定頁、結果頁、後端 API、安全守門、預檢邏輯。
- 不刪除任何模式。`pickMode('url')`、`pickMode('discover')` 的程式保留，由輸入框和「調整參數再跑」使用。
- 解析後展開的預覽卡會讓頁面變長，這是可以接受的，「一屏」只要求閒置首頁做到。
- 不處理卡 3b（收斂 CLI init 與 guided）。

### 驗收情境（給定／當／則／對應測試）

1. **一屏：** 紀錄目錄裡有 ≥5 筆（含有「開報告」的壓測紀錄）。當用無頭 Chrome 在 1440×800、1280×720 開首頁，則 `document.documentElement.scrollHeight <= innerHeight`，畫面上沒有垂直和水平捲軸。
   - 驗證：主對話用無頭瀏覽器量測，附數字與截圖。
   - 字串測試：`TestHomeLayout_HomeViewHeightExcludesHeader`。
2. **入口：** 首頁不再有探測、快速測試兩張大卡片。有帶我設定的橫幅（`pickMode('guided')`），以及上傳、精靈兩顆進階按鈕。輸入框的預覽卡有快速測試和探測兩顆按鈕。
   - 測試：`TestHomeLayout_EntriesConsolidated`；調整 `TestHomeInput_ParseBoxOnHome` 的預期（見 Decisions）。
3. **最近紀錄收合：** 有 5 筆時預設顯示 3 筆，以及「顯示全部 (5)」；按下後顯示 5 筆，按鈕變成「收合」。只有 3 筆時不顯示按鈕。
   - 測試：`TestHistoryUI_CollapsedToThreeWithShowAll`（字串斷言）；瀏覽器實測。
4. **輸入框：**
   - 預設 1 行；貼上 5 行 curl 會長高並保留換行，超過 140px 時框內捲動。
   - Enter 觸發「下一步」，Shift+Enter 換行，輸入法組字中按 Enter 不送出。
   - 測試：`TestHomeInput_EnterSubmitsShiftEnterNewline`（斷言 handler 檢查 `shiftKey` 與 `isComposing`）、`TestHomeInput_AutoGrowCapped`；瀏覽器實測。
5. **按鈕等重：** 預覽卡兩顆按鈕的 class 相同，各附白話說明。
   - 測試：`TestHomeInput_LaunchButtonsEqualWeight`。
6. **不退步：**
   - G2a、G2b、G3 的首頁行為維持：解析、預檢、寫入確認、最近紀錄、開報告。
   - 網址不被截斷成 `http://…`，沒有水平捲軸。
   - 驗證：既有測試全過（除 Decisions 列出的預期調整），瀏覽器實測。

### 技術檢查點

- 只改 `dashboard.html` 的首頁模板、CSS、少量 JS：輸入框自動長高、Enter 處理、紀錄收合狀態。
- 自動長高：`input` 事件時把 `height` 設成 `auto`，再設成 `min(scrollHeight, 140px)`；清空後回到 1 行。
- 量測腳本放在 repo 外（`/tmp`），不進版控；CI 不跑瀏覽器。

### 實作計畫（檔案）

- `internal/dashboard/templates/dashboard.html`
- `internal/dashboard/dashboard_ui_test.go`（新增測試，調整 `TestHomeInput_ParseBoxOnHome`）
- `internal/dashboard/generate_test.go`：只在 `pickMode('generate')` 的位置斷言受影響時才調整（預期不用改）。
- `README.md`（儀表板入口表）、`docs/getting-started.md`
- `CHANGELOG.md` [Unreleased]

### 完成檢查

`go test ./internal/dashboard/ -run 'HomeLayout|HistoryUI|HomeInput'` 先紅後綠，接著跑：

- `go test -race ./...`
- `go vet ./...`
- `gofmt -l .`
- 無頭瀏覽器在兩種解析度下量測 `scrollHeight <= innerHeight`。

## Decisions

- 2026-12-01：拿掉探測、快速測試兩張大卡片（使用者同意，跟 agy 論證的共識）。`TestHomeInput_ParseBoxOnHome` 原本要求首頁保留 `pickMode('discover')`、`pickMode('url')` 兩個入口，改成：
  - 首頁提供 `guided`、`scenario`、`generate` 三個入口；
  - 快速測試和探測由預覽卡的 `launchFromHome('url'|'discover')` 提供。
  這是規格變更，不是放寬斷言：新測試同樣斷言兩個功能從首頁可達。
- 2026-12-01：按鈕名稱用「下一步」，不用「開始」。按下只會解析和預檢，不會開跑壓測，叫「開始」會讓人以為壓測開始了。
- 2026-12-01：預覽卡兩顆按鈕等重，不把探測設成主按鈕。探測會逐步加壓到每秒 500 個請求，對誤貼正式機網址的新手風險較高。
- 2026-12-01：最近紀錄預設 3 筆、維持兩行版，不改回單行。單行會讓網址又被擠掉。
- 2026-12-01（實作）：既有 `TestHistoryUI_ListOnHome` 斷言首頁有 `v-for="r in historyRuns"`。為了不改這條斷言，`historyRuns` 改成「畫面上要顯示的那幾筆」（computed：收合時取前 3 筆），完整清單改名 `historyAll`（`loadHistory` 寫入時就截到最多 10 筆，跟伺服器 `historyListLimit` 一致），「顯示全部 (N)」的 N 用 `historyAll.length`。斷言意圖（首頁逐筆列出紀錄）不變。
- 2026-12-01（實作）：輸入法組字判斷除了 `e.isComposing`，另加 `e.keyCode === 229`（Safari 選字時送出的 keydown 沒有設 isComposing）。只多不少，不影響規格。
- 2026-12-01（實作）：首頁拿掉大卡片後，`.home-cards`／`.home-card*` 的 CSS 只剩首頁用過，一併刪除，避免死碼。`TestHomeUI_AdvancedLinksHaveGap` 的容器與間距斷言原樣保留，`.home-advanced-links` 改成 `flex-direction: row`。
- 2026-12-01（實作）：CHANGELOG [Unreleased] 裡 G2a 那條（同樣未發版）原本寫「按『解析』」「原本的入口移到下方『其他方式』」，跟新版面矛盾，改成「下一步」並刪掉「其他方式」一句；先前「兩顆進階按鈕黏在一起」的修正併進新的「首頁一個畫面看完」描述。歷史版本區塊未動。
- 2026-12-01（第 5 段第 1 輪，使用者裁決）：修 M1（首頁用 v-if，離開再回來 textarea 重建，留在框內的多行 curl 縮成 1 行且捲不動）：view 變回 home 時 `nextTick(autoGrowHomeInput)`，`onMounted` 也呼叫一次。修 L3：`loadHistory` 讀取失敗（非 2xx 或例外）時清空 `historyAll`，「顯示全部 (N)」不會依舊資料顯示。
- 2026-12-01（第 5 段第 1 輪，使用者裁決不修）：LOW「視窗縮放時輸入框高度不重算」——寬度變動只影響換行，影響小，不修。LOW「測試用縮排字串（如 `\n        </div>\n`）切區塊，模板縮排一改就會誤判」——沿用本檔既有慣例（`TestHomeInput_RawHeadersOnlyInEditor` 同做法），失敗時是 require 紅燈而非誤綠，不修。

## History

- 2026-12-01：`e9b948c` 進階按鈕加間距；`eb5318e` 最近紀錄改兩行。
- 2026-12-01：與 agy 兩輪論證，寫規格。
- 2026-12-01：使用者確認規格。
- 2026-12-01：第 2 段 RED。新增 6 個測試，`go test ./internal/dashboard/ -run 'HomeLayout|HistoryUI|HomeInput'` → FAIL，都是預期原因：`TestHomeLayout_HomeViewHeightExcludesHeader`（仍是 `min-height: 100vh`）、`TestHomeLayout_EntriesConsolidated`（仍有 `pickMode('discover')`／`pickMode('url')`／其他方式、進階非一列）、`TestHistoryUI_CollapsedToThreeWithShowAll`（「最近紀錄標題列要包在 .history-head」）、`TestHomeInput_EnterSubmitsShiftEnterNewline`（「找不到函式 onHomeInputEnter」）、`TestHomeInput_AutoGrowCapped`（「找不到函式 autoGrowHomeInput」）、`TestHomeInput_LaunchButtonsEqualWeight`（探測按鈕仍有 `btn-secondary`）。照 Decisions 調整的 `TestHomeInput_ParseBoxOnHome` 在 RED 時就是綠的（guided／scenario／generate 與 `launchFromHome` 原本就在首頁），屬預期。
- 2026-12-01：第 2 段 GREEN，`09a247f`。同一指令 19 個測試全 PASS；內嵌 JS 以 `node --check` 驗過語法。
- 2026-12-01：第 3 段：`go test -race ./...` 全部 ok（16 個套件）、`go vet ./...` 乾淨、`gofmt -l .` 無輸出。`generate_test.go` 未改（`pickMode('generate')` 仍在首頁）。待主對話無頭瀏覽器量測。
- 2026-12-01：文件同步（README 入口表、getting-started、CHANGELOG [Unreleased]）與本卡紀錄，`9265e5a`。
- 2026-12-01：第 4 段獨立審查通過（無 CRITICAL／HIGH）。
- 2026-12-01：第 5 段第 1 輪，`45bead7`。RED：新增 `TestHomeInput_AutoGrowOnReturnHome`（缺 `watch(view, …nextTick(autoGrowHomeInput))` 與 `onMounted(autoGrowHomeInput)`）、`TestHistoryUI_ClearsListOnLoadError`（catch 區塊沒有 `historyAll.value = [];`）皆因預期原因失敗；GREEN：`-run 'HomeLayout|HistoryUI|HomeInput'` ok。`node --check` 通過；`go test -race ./...` 16 個套件全 ok、`go vet ./...` 乾淨、`gofmt -l .` 無輸出。
- 2026-12-01：使用者實測覺得 logo 太小，放大到 56px（下方間距 12px）、標題 38px，`453480b`；主對話以無頭瀏覽器量過 1440×800、1280×720 仍無捲軸。
