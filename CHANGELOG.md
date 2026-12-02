# 變更日誌

Ramplio 的所有重要變更都記錄於此。
版本號遵循 [語義化版本管理](https://semver.org/)。

---

## [Unreleased]

---

## [v3.7.2] — 儀表板容量探測拐點曲線圖 (2026-12-02)

### 新增
- **儀表板容量探測（Discover）新增 RPS vs p99 拐點曲線圖**：探測進行中與結果頁皆新增與靜態介紹頁同語彙的純 SVG 對數座標折線圖，即時繪出各探測點（通過／警告／超標）並依實際執行的 `--tolerance` 動態標示警告（1×）與失敗（1.5×）門檻線（後端透過 `tolerance_ms` 推送並鎖存，重新整理或換級間隙不閃動；`no_response` 獨立標記避免把本機亞毫秒正常回應誤判成無回應）。`/api/discover` 同步於開跑前拒絕小於 `1ms` 的無效 `tolerance`。

---

## [v3.7.1] — Homebrew Tap 正式上線 (2026-12-02)

### 變更
- **啟用 Homebrew Tap 自動發布（`machiko/homebrew-tap`）**：`.goreleaser.yaml` 的 `homebrew_casks` 改為 `skip_upload: auto`（正式版自動更新 `Casks/ramplio.rb`，預發布略過），並將棄用的 `hooks.post.install` 遷移為宣告式 `hooks.post.install_steps`；`.github/workflows/release.yml` 權限收斂至 job 層級並將全部 action 鎖定完整 commit SHA。
- **介紹頁 Homebrew 分頁轉為正式文案**：移除 `site/` 的「即將推出」標示，改為 macOS 安裝說明。

---

## [v3.7.0] — 完全離線、零外連與靜態介紹頁 (2026-12-02)

### 新增
- **介紹頁**: 新增 `site/`（index.html、style.css、app.js），由 `.github/workflows/pages.yml` 部署到 GitHub Pages（push 到 main 且改到 `site/**`，或手動觸發）。純靜態、沒有建置步驟；不載入任何外部字型、CDN 或分析腳本，也不寫 Cookie 或 localStorage。頁面用 meta CSP 鎖死（`default-src 'self'`、`connect-src 'none'`，不需要 `unsafe-inline`／`unsafe-eval`），文字一律用 `textContent` 更新。英文預設，可切換繁中（或用 `?lang=zh-TW`）。首頁重播一次預錄的容量探測（探測序列與判定規則跟 `ramplio discover` 相同），附重播與暫停；安裝段落有「直接下載」（GitHub Releases，預設）、Go Install、Homebrew 三個分頁與一鍵複製（Homebrew tap 尚未上線，分頁先標示「即將推出」）。守門測試（`internal/webassets/site_guard_test.go`）擋下外部載入、CSP 被放寬、內嵌腳本或樣式、HTML 解析類 API、缺少 `rel="noopener noreferrer"` 的外連，以及中英字典不一致或沒用到的 key。第一次部署前要啟用 Pages，見 `docs/releasing.md`；Homebrew tap 的啟用清單也在同一份文件。

### 變更
- **儀表板與 HTML 報告完全離線、不連任何外部 origin**: 以前儀表板從 unpkg、jsDelivr 載入 Vue 與 Chart.js，從 Google Fonts 載入字型與圖示字型；HTML 報告也從 jsDelivr 載入 Chart.js。現在 Vue 3.5.46 與 Chart.js 4.4.0 內嵌在 binary 裡（儀表板與報告共用同一份），儀表板從同源的 `/assets/vue.global.prod.js`、`/assets/chart.umd.min.js` 載入（GET／HEAD 以外回 405，不需要 token），HTML 報告則把 Chart.js 整份內嵌，離線打開也畫得出圖。字型改用系統字型，6 個圖示改成內嵌 SVG。儀表板首頁加上 Content-Security-Policy，只允許同源資源（含連線：`connect-src 'self'`，不放行其他主機的 WebSocket）。即時資料走同源 WebSocket，需要把 `'self'` 套用到 WebSocket 的現代瀏覽器（Chrome、Firefox、Safari 15.4 以上）；更舊的瀏覽器會擋下 `/ws`，儀表板收不到即時數據。守門測試會掃過所有內嵌模板，擋下任何外部載入。第三方授權見 `THIRD_PARTY_NOTICES.md`。HTML 報告因此每份大約多 200 KB。

### 修正
- **HTML 報告不再能被注入腳本**: 以前報告用 `text/template` 產生，step 名稱、診斷與結論文字都原樣輸出。情境檔、HAR 或 `ramplio report --input` 讀入的 JSON 只要在名稱裡放 `</script><script>…` 或 `<img onerror=…>`，打開報告就會執行。現在改用 `html/template`，每個欄位依所在位置（HTML 文字、屬性、腳本字串）跳脫，圖表標籤照原文顯示。

---

## [v3.6.0] — 網頁版也上手就會用 (2026-12-01)

### 新增
- **儀表板 `--dashboard-host`**: 指定綁定位址，預設 `127.0.0.1`。啟動時印出並自動開啟 `http://127.0.0.1:<port>/`（綁 `0.0.0.0`／`::` 時一律印 `127.0.0.1`），有 token 時網址帶 `?token=`。
- **儀表板自動留存與跟上次比較**: 「快速測試（URL，VU／rate）」與「探測上限」跑完會照 CLI 的規則存進 `.ramplio/runs/`。判斷同一個目標的 key 跟 `run --url`／`discover` 共用，所以 CLI 跟儀表板的紀錄互通。結果頁會自動出現「跟上一次比」卡片，探測結果頁也新增比較卡。手動上傳的 baseline 優先。被停止的測試不存；`--no-history` 時不存也不比。guided 與情境模式不做自動留存。
- **結果頁「下載 HTML 報告」按鈕**: 接到原本就有的 `/api/report`，有 token 時也能下載。
- **儀表板首頁貼網址或 curl 就能跑**: 首頁最上方多了一個輸入框，可以貼網址或 DevTools「Copy as cURL」的整段 curl，按「下一步」會顯示方法、遮罩過的網址、header 名稱（值顯示 `***`）、body 位元組數與解析警告。header、body 可以展開編輯，直接貼網址時也能手動補。按「快速測試」或「探測容量上限」會把方法、網址、header、body 帶進對應的設定頁。快速測試的方法選單補上 PATCH、HEAD；探測上限也能選方法並送出 header、body。
- **儀表板開跑前可以先預檢**: 首頁解析卡、快速測試、探測上限的設定頁都有「預檢」按鈕，會對目標送 1 個真實請求（帶上 header 和 body）。通過時顯示 HTTP 狀態碼、總時間和 DNS／連線／TLS／首位元組分解；連得上但沒回應（逾時或被重設）顯示黃色警告，可以照跑；連不上（DNS、拒絕連線、TLS）顯示紅色面板，附原因與建議，文案跟 CLI 相同，這時開跑要再按一次「仍要開跑」。GET／HEAD／OPTIONS 且沒有方法覆寫時，解析後會自動預檢一次；也就是貼上 GET 網址就會自動送出 1 次預檢。網址的查詢參數帶 `_method` 或 `method`（不分大小寫）時不會自動送，要手動按。寫入型請求不會自動送出，要先勾選寫入確認才能按。同時進行的預檢最多 4 個，超過回 429；瀏覽器斷線時預檢會跟著結束。新的 `/api/preflight` 跟 `/api/run` 一樣有同源守門、token、1 MiB 上限、header／網址驗證與寫入守門（沒帶 `"allow_write": true` 回 400，一個請求都不送）；回應只有遮罩過的網址和量測數字，不含 header 值和 body。壓測進行中也能預檢。
- **結果頁「調整參數再跑」**: 快速測試、探測上限、情境模式（含精靈產生後直接跑）的結果頁多了「調整參數再跑」，會回到對應的設定頁，上一次的方法、網址、header、body、VU／RPS、時間、探測參數都已帶入。寫入確認一律清掉，要重新勾選。參數只存在這個分頁裡，重新整理後按鈕會換成「重新整理後無法帶回 header／body，請重新貼上」的提示。原本的「Run Again」／「重新探測」改名為「回首頁」。
- **探測結果頁「下載情境檔」**: 探測完成、沒被停止、安全上限大於 0 時出現，下載的 `scenario.yaml` 跟 CLI `discover --save-scenario` 對同一個請求、安全上限與容忍度產出的檔案逐字相同（憑證換成 `{{env "RAMPLIO_H_…"}}`／`{{env "RAMPLIO_Q_…"}}`）。下載後結果頁顯示跟 CLI 相同的說明：負載與門檻、要 `export` 的環境變數名稱（不顯示值）、網址路徑照原文保存與 body 明文的警告，以及重跑指令 `ramplio run --scenario scenario.yaml`。伺服器不寫檔。新的 `POST /api/discover/scenario` 有同源守門與 token；還沒探測過回 404，探測被停止或安全上限為 0 回 409，訊息跟 CLI 相同。`/ws` 的探測結果多了 `interrupted` 欄位。
- **儀表板首頁「最近紀錄」**: 列出跟 CLI 共用的 `.ramplio/runs/` 裡最新 10 筆，新的在前：時間、模式（壓測或探測；CLI 的 `run`，含 `run --scenario`，都算壓測）、目標（存檔時就遮罩過）與數字（壓測顯示 p95、RPS、錯誤率；探測顯示安全上限）。壓測紀錄可以「開報告」，下載的 HTML 跟 `ramplio report` 對同一筆紀錄的輸出相同；探測紀錄沒有報告。每次回首頁都重新讀取；無效的紀錄檔跳過；讀不到紀錄目錄時只回固定訊息，詳細原因（含本機路徑）印在啟動 ramplio 的終端機；`--no-history` 啟動時顯示「這次啟動沒有開啟紀錄」。新的 `GET /api/history`、`GET /api/history/report?id=` 設了 token 時都要 token；報告端點只在紀錄清單裡比對檔名，不用 `id` 拼路徑，`../`、絕對路徑、不存在或探測紀錄一律 404。

### 修正
- **儀表板首頁一個畫面看完**: 以前閒置首頁約 1180px 高，筆電要捲動才看得到最近紀錄，兩顆「進階」按鈕也黏在一起。現在由上而下是：縮小的標題、輸入框（預設 1 行，隨內容長高到 140px 後框內捲動；按鈕改名「下一步」，Enter 送出、Shift+Enter 換行、輸入法選字時不送出；下方一行說明 GET 會先送 1 個預檢請求）、「帶我設定」橫幅、一列兩顆小的進階按鈕（上傳 HAR／YAML 情境、用精靈產生情境檔，間距 10px）、最近紀錄（預設 3 筆，有 4 筆以上時可「顯示全部 (N)」展開到最多 10 筆、再收合）。首頁最小高度扣掉頂部標題列，空白首頁不再出現捲軸。拿掉「其他方式」的三張大卡片：快速測試與探測容量上限改由輸入框解析後的預覽卡進入，帶我設定改用橫幅。預覽卡的「⚡ 快速測試」與「📈 探測容量上限」外觀相同，各附一行說明（固定人數跑 30 秒，看穩不穩／逐步加壓，找出最多撐幾人），不再把其中一顆做成次要按鈕。
- **開了 `--dashboard-token` 整頁就壞**: 前端的 API 呼叫和 WebSocket 原本都不帶 token，全部回 401，WebSocket 每 2 秒重連一次。現在開頁時從 `?token=` 讀出 token，存進分頁的 sessionStorage，再從網址列抹掉。之後所有請求都帶 `Authorization: Bearer`，WebSocket 帶 `?token=`，重新整理後仍然有效。
- **重新整理後結果不見**: 後端已經跑完（壓測或探測）時，開頁或重新整理會直接顯示該次的結果頁。
- **用 `--scenario` 啟動卻停在首頁**: 現在直接進情境預覽頁。從首頁點進「上傳場景」也不再清掉已經載入的情境。
- **guided 模式的網址原樣廣播**: `/ws` 送給每個瀏覽器的 guided 網址改成遮罩後的版本（帳密、`token=` 之類的參數會變成 `***`）。實際壓測仍然用原本的網址。

### 行為變更（安全）
- **儀表板預設只綁本機**: 以前綁所有網卡（`:9999`），同網段的人都連得到；現在預設是 `127.0.0.1`。要讓其他機器連進來，必須明確加 `--dashboard-host`。
- **對外開放必須設 token**: `--dashboard-host` 不是 loopback 又沒給 `--dashboard-token` 時拒絕啟動，exit 非 0，訊息會提示加 `--dashboard-token`。這跟 `--allow-write` 一樣是 fail-closed。
- **擋跨站請求**: `/ws` 與所有 POST／DELETE 的 `/api/*` 都要過同源守門。`Sec-Fetch-Site` 不是 `same-origin`／`none`，或 `Origin` 跟連線的 host 不同（含 `Origin: null`）時回 403，帶了正確 token 也一樣。**沒設 token 時，POST／DELETE 必須帶同源的 `Origin`**，所以直接用 curl 或腳本呼叫 `/api/run` 之類的端點會被拒絕；要用腳本控制請設 `--dashboard-token`，並帶 `Authorization: Bearer`（不必帶 Origin）。各 API 原本的 Content-Type 契約不變。
- **擋 DNS rebinding**: 綁 loopback 時（預設），所有路由（`/`、`/ws`、全部 `/api/*`，GET 也一樣）只接受 `Host` 為 `localhost`、`127.0.0.1`（或其他 loopback IP）、`[::1]` 的請求，其他一律 403。用自訂主機名稱指向本機的連法（例如 `/etc/hosts` 裡的 `myapp.test`）會被拒絕，請改用上面三種網址。綁其他位址（必定有 token）時不檢查 Host。
- **儀表板的寫入型壓測要勾選確認**: 方法不是 GET／HEAD／OPTIONS，或 header 帶 `X-HTTP-Method-Override` 這類方法覆寫時，畫面會顯示警告，要勾「我了解這會對目標送出大量寫入請求，可能改動資料」才能開跑。後端也強制檢查：`/api/run`、`/api/discover` 收到寫入型請求但沒帶 `"allow_write": true` 時回 400，一個請求都不送。「帶我設定」（guided）也一樣：精靈的方法是寫入型（例如「結帳／下單」情境預設的 POST）時要勾選確認，後端同樣檢查。直接用腳本對 `/api/run` 送 POST／PUT／DELETE（含帶 `profile` 的 guided 請求）的人要補上這個欄位。查詢參數 `?_method=` 或 form body 的 `_method` 不在判定範圍內，跟 CLI 相同。
- **儀表板會驗證 header 格式**: 快速測試與探測上限送出的 header，名稱必須是合法的 HTTP token（不能有空白、冒號、中文），值不能含換行或控制字元，名稱不分大小寫不能重複；不合格回 400，訊息只提 header 名稱、不回顯值。網址也只接受 `http://`、`https://`。
- **儀表板 API 的錯誤碼與大小上限**: `/api/run`、`/api/discover` 的驗證錯誤與寫入守門改回 400（以前一律 409）；「已在執行中」仍是 409。`/api/run`、`/api/discover` 與新的 `/api/parse-target` 的 request body 上限 1 MiB，超過回 413。
- **儀表板的「跟上一次比」會分帳號**: 快速測試與探測上限判斷同一個目標時，會帶入方法、header、body 的指紋（跟 CLI 相同），同網址但不同 `Authorization` 的測試不再互相比較。header 值與 body 不會出現在 `/ws`、`/api/status`、紀錄檔與伺服器 log。
- **設了 token 時，`/api/status` 與 `/api/report` 也要 token**: 以前這兩個唯讀端點不檢查 token，同網段的人讀得到最近一次的結果與報告。現在跟其他 API 一樣，要帶 `Authorization: Bearer` 或 `?token=`。沒設 token 時不變。

---

## [v3.5.0] — 上手就會用 (2026-11-30)

### 新增
- **`discover --save-scenario <檔名>`**: 探測完成後一步存成可直接 `ramplio run --scenario` 重跑的情境檔——30s 內爬升到這次的安全上限(`target_rps`)再維持 2m,門檻 p99 不超過 `--tolerance`、錯誤率不超過 1%(與探測判定安全的標準一致),退步就 exit 1。敏感 header 與網址參數改寫成 `{{env "RAMPLIO_H_…"}}`／`{{env "RAMPLIO_Q_…"}}`,存檔後只列出要 export 的變數名稱、不印值;body 照原文存並提醒。安全上限為 0、探測被中斷、寫入型方法沒加 `--allow-write`、目標檔已存在、網址含 `user:pass@` 時不寫檔並 exit 1。沒加此旗標的成功探測結尾會提示可以存成情境檔。`init` 選 Session Cookie 時不再叫人執行不存在的 `generate_sessions.sh`,改說明 sessions.csv 的格式。
- **`run --url`／`run --rps` 即時畫面**: 在終端跑時顯示跟 `run --scenario` 一樣的即時 TUI(VU、RPS、p99、錯誤率、經過時間),不再只有一行「Running …」看起來像卡住。輸出不是終端(CI、管線、重新導向)或加 `--no-tui` 時不開畫面,stdout 與先前完全一致(不加進度行)。
- **自動留存與比對**: `run`／`discover`（含單一入口）每次跑完自動存一筆執行紀錄到 `.ramplio/runs/`（保留最近 50 筆,目錄自帶 `.gitignore`），不必事先記得加 `--output`／`--save-baseline`;結尾自動跟「上一次同目標、同設定」(含 header＋body,只存雜湊不存原文)比較 p99、錯誤率、吞吐量,這段只是參考、不影響結束碼。`ramplio compare` 不帶參數時比較最近一筆與同目標的前一筆（退步照舊 exit 1）,`ramplio report` 不帶參數時用最近一筆 run 紀錄產生 HTML。存檔失敗只警告;`--no-history` 可關閉,`RAMPLIO_HISTORY_DIR` 可改位置。紀錄檔是 baseline 格式的超集,舊的 `compare a.json b.json` 可直接讀。
- **單一入口 `ramplio <網址 | 'curl …' | ->`**: 不必記子指令,直接給網址、貼上瀏覽器 DevTools 的「Copy as cURL」或 `pbpaste | ramplio -`,就帶著 header／body 開始容量探測;`.yaml`／`.har` 會印出正確指令,打錯字的子指令會給建議且不會開跑。POST／PUT／PATCH／DELETE(含 Chrome 只有 `--data-raw` 的隱式 POST)預設只送一發預檢,確定要壓測需明確加 `--allow-write`;終端輸出與建議指令只顯示 header 名稱,不會印出 token。`discover` 同步新增 `--curl`、`-H`、`--method`、`--body`、`--allow-write`,開跑前的預檢也改為送出完整請求(含 header 與 body),寫入型預檢不再因少了授權拿到假的 401/415。

### 修正
- **`discover` 與單一入口把連不上的目標說成「服務很吃力」**: `ramplio <網址>`／`discover` 原本不預檢,打錯 port 或服務沒啟動時照樣探測,報告寫「安全上限：每秒不到 5 個請求…你的服務在很低的流量下就吃力了」並 exit 0。現在探測前先送 1 發預檢(帶完整 header／body):連不上(DNS 失敗、連線被拒、TLS 錯誤)就印白話原因並 exit 1,不探測、不存執行紀錄、不寫 baseline／情境檔;連得上(含慢、HTTP 錯誤碼、逾時)照常探測;預檢期間按 Ctrl-C 會直接結束,不探測也不寫任何檔案。**請求數變更**:可連線的目標會多收到這 1 發預檢;加了 `--allow-write` 的寫入型方法,實際寫入次數是預檢 1 次加上探測流量。沒加 `--allow-write` 的寫入型仍只送 1 發。
- **錯誤訊息印兩次又附整頁用法**: 執行中的錯誤(例如預檢失敗)原本先由 cobra 印 `Error: …` 加整頁 `Usage:`,結束前再印一次同一句。現在只印一次、不附用法;旗標打錯、缺必填旗標等用法錯誤仍會顯示 `Usage:`,但順序改為先顯示用法、最後一行是錯誤訊息,且不再有 `Error:` 前綴。
- **提示不存在的 `--no-preflight`**: `discover` 與單一入口的預檢失敗時也提示「可加 --no-preflight 略過」,但它們沒有這個旗標。現在只有 `run` 會出現這句。
- **預檢逾時卻顯示「✓ 預檢通過」**: 目標在 8 秒內沒有回應時,原本印「✓ 預檢通過（無回應）」和全是「—」的連線分解。現在改印「⚠ 預檢逾時：8s 內沒有回應（目標：…），照樣開始測試」,不印分解;其他沒收到回應的情況(例如連線中斷)也不再說成通過。
- **`run --url`／`run --rps` 按 Ctrl-C 什麼都沒留下**: 這兩種模式原本沒有任何訊號處理,Ctrl-C／SIGTERM 讓行程直接結束,摘要、`--output`、`--report` 全部不會產生。現在中斷會停止壓測、照樣印出中斷前的摘要並產生使用者要求的輸出檔;`--output` 的 JUnit 不會把用部分結果算出的門檻失敗記進去。
- **中斷收尾在各模式間不一致**: `run --url`／`--rps`／`--scenario` 被中斷(Ctrl-C 或 SIGTERM,有沒有 TUI 都一樣)時統一為:印摘要、照常產生 `--output`／`--report`／`--save-baseline`／`--sink`、**不存自動執行紀錄**(避免下次自動比較看起來像大退步)、**以 exit 1 結束**並說明結果不完整。**行為變更**:`run --scenario` 被中斷時以前會照常存紀錄、依 thresholds 決定結束碼(可能是 0),現在一律 exit 1、不做門檻判定;CI 裡被砍掉的壓測不會再顯示成通過。TUI 無法初始化(例如沒有 /dev/tty)時,訊號仍能停止壓測。分散式 `--worker` 的結束碼不變。
- **`run --save-baseline` 存下網址裡的帳密與 token**: `run --url` 存 baseline 時直接寫入原始網址,網址裡的密碼與 `token=` 之類的參數會留在檔案裡（discover 早已遮罩）。現在與畫面一樣遮成 `***`;`run --url` 的步驟名稱（會出現在摘要與存檔報告）也一併遮罩。
- **`run --url`／`run --rps` 其他輸出仍印出網址與 sink DSN 裡的秘密**: 開跑時的「Running …」行、`--output` 的 JUnit 名稱、`--sink` 寫出的情境名稱(CSV／InfluxDB／Loki／OTel),以及 sink 失敗的 `warning: sink …` 訊息,原本都直接印原始網址或整段 DSN(例如 `influxdb://host/bucket?token=…`)。現在網址的帳密、敏感參數值與 fragment 一律遮成 `***`,非敏感參數(如 `page=2`)保留;`csv:<路徑>` 照原樣顯示。sink 設定無法辨識或格式錯誤時(例如大寫 scheme、少了 `//`),改印固定說明與遮罩後的 DSN,不再轉印含原始 DSN 的錯誤文字。**名稱變更**:`--url` 時 JUnit testsuite 與 sink 寫出的情境名稱改為遮罩後的網址,依賴舊名稱查詢(例如 InfluxDB／Loki 依情境名稱篩選、CI 依 testsuite 名稱比對)的需留意。
- **`auth:` 步驟在多 VU 下並發寫入共用 header map**: 有 `auth:` 但沒寫 `headers:` 的步驟,其 header 模板由所有 VU 共用,auth 標頭卻被寫回模板本身——可能觸發 Go runtime `fatal error: concurrent map writes` 直接終止壓測,啟動瞬間也可能讓 VU 帶到別人的 token(假 401)。現在 auth 一律寫在每次請求自己的 map 上,模板永不被修改;沒有 header 的請求也順帶省下一次配置。
- **熔斷器觸發旗標的 data race**: 熔斷器的觸發旗標在記錄失敗時持鎖寫入,但每個 VU 與 rate 模式的派發器在每次請求前都不持鎖讀取它——違反 Go 記憶體模型,多 VU 啟用 `circuit_breaker` 時 `-race` 會報錯。旗標改為原子變數;行為不變(x86 上指令與修正前相同,arm64 每次檢查多不到 1 ns)。
- **分散式模式漏接 `stream: sse` 與 `ws_mode: persistent`**: worker 端的場景轉換是 CLI 版的舊複本,沒有跟上這兩個欄位——分散式壓測時串流步驟不量 TTFT(結果沒有「開始回應」數字)、WebSocket persistent 退回每次交換重新握手。另外 regex capture 的預編譯快取 key 對不上,每次擷取都重新編譯 regex(實測單次約 2.5µs → 0.38µs)。場景轉換現收斂為 CLI、儀表板、worker、coordinator 共用的單一來源,並以測試守門:`scenarios.Step` 新增欄位而未接上轉換時直接失敗。
- **分散式壓測送出的負載是設定值的 N 倍**: coordinator 只依 VU 數分配,rate 模式(`target_rps`)每個 worker 都分到 0,而 worker 把 0 當成「不縮放」——每個 worker 都跑完整的 RPS(實測 2 個 worker、宣告 40 RPS × 1s 送出 76 個請求);VU 模式 worker 數多於 VU 時,多出的 worker 同樣跑全量(1 VU 場景、3 個 worker 實測同時 3 個 VU)。中間 stage 依比例四捨五入也會讓總數偏離(例如 3 個 worker 分 5 VU 得 6)。現在 coordinator 逐 stage 把 VU 與 RPS 精確切給每個 worker,每個 stage 的份額加總恆等於宣告值(同場景實測 40 個請求;VU 爬升途中各 worker 各自取整,叢集總數暫態偏差至多約 worker 數的一半,stage 邊界精確)。coordinator 開跑前會確認每個 worker 支援逐 stage 份額,版本過舊的 worker 直接拒絕,不會默默退回全量負載——coordinator 與 worker 請使用相同版本。
- **分散式 teardown 重複執行**: 文件承諾分散式模式下 teardown 只在 coordinator 執行一次,但每個 worker 也各自跑了一次——N 個 worker 時登出、刪除測試資料等副作用重複 N+1 次(實測 2 個 worker 執行 3 次)。worker 現在只承擔負載,setup 與 teardown 都只在 coordinator 執行一次;且 setup 一旦執行,不論壓測正常結束、worker 失敗或按 Ctrl-C 中止,teardown 都執行恰好一次,清理前會盡力先停下 worker(明確拒絕派工的 worker 不動,它可能正在跑別的 coordinator 的測試;停止失敗會併入回報的錯誤)。原本 Ctrl-C 時停止指令與 teardown 沿用已取消的 context,worker 實際沒被停下、teardown 也沒送出;現在取消後的 teardown 另有 30 秒上限,正常結束時則不設上限。
- **按 Ctrl-C 或儀表板「停止」後 teardown 沒有送出**: 單機壓測按 Ctrl-C、儀表板按「停止」或在終端中斷儀表板行程時,teardown 沿用已取消的 context(或隨行程消失),登出、刪除測試資料的請求一個都沒送出(實測 0 次),測試資料殘留在目標系統。現在 teardown 一律不受中止影響並帶著 setup 的 token 執行;中止只會讓剩下的 teardown 最多再跑 30 秒(teardown 進行中才中止也一樣,不會被打斷),正常結束不設上限。CLI 與儀表板行程在清理期間會提示,不再無聲等待(再按一次 Ctrl-C 可略過清理強制結束)。注意:teardown 很慢時,儀表板按停止後最長約 30 秒才回到完成狀態。
- **分散式報表的 RPS 被低估**: worker 匯出結果時才計算經過時間,coordinator 在下一次輪詢(預設每秒)才收結果,空等的時間被算進測試時長,叢集 RPS(總請求數 ÷ 時長)因此偏低,短測試尤其明顯(實測 100ms 的 run 匯出 402ms)。現在經過時間截止於 run 結束的那一刻。
- **rate 模式情境的指標緩衝過小**: CLI 情境檔、儀表板情境與分散式 worker 在 `target_rps` 情境下把樣本緩衝設為 10 筆(依 VU 數計算,rate 模式沒有 VU),統計來不及消化時會丟樣本(`-race` 下 2000 RPS 實測丟 2 筆;一般執行未觀察到)。現在所有情境與 rate 模式入口依同一規則設定緩衝:rate 模式以 worker 上限(尖峰 RPS × 5,介於 10–5000)為 VU 等價數,緩衝為其 10 倍(100–50,000 筆)。
- **請求逾時讓 VU 靜默退出**: 單一請求超過 `request_timeout_ms`(預設 30 秒)時,Go 的逾時錯誤與「壓測被取消」長得一樣,引擎因此不記樣本並讓該 VU(rate 模式則是該 worker)直接結束——目標越慢、VU 越少,負載在不知不覺中塌陷,而報告裡看不到任何逾時。現在只有壓測本身被取消才會讓 VU 退出,請求逾時一律記為 `timeout` 錯誤、VU 繼續跑。**升級後對慢目標的影響**:逾時樣本首次進入延遲直方圖(值約等於逾時設定,逾時率超過 1% 時 p99 會直接跳到該值)、錯誤率閾值與熔斷器也首次看得到逾時——以前對慢目標「通過」的結果可能轉為失敗,這是過去被隱藏的真實訊號。注意延遲直方圖上限為 60 秒,`request_timeout_ms` 設超過 60 秒的逾時樣本不會進入百分位數。
- **回應中途斷線被記成成功**: SSE 串流(或一般回應的 body)在收到一部分後連線被切斷,原本會被記成一筆偏快的 200 成功——錯誤率與延遲雙雙失真;壓測中止時進行中的串流也被記成成功。現在中途斷線記為 `conn_reset` 類的傳輸錯誤(狀態碼歸零,不會被歸成斷言失敗;先回 5xx 再斷線的請求也因此歸連線層而非 5xx),串流的 TTFT 仍保留(首段確實到達),中止時的請求依既有規則不計入。
- **setup / teardown 步驟缺少解析期驗證**: 缺 url/method、無效的 `ws_mode`/`stream`/`pause` 在 setup 與 teardown 裡不會被擋下,開跑後 setup 靜默略過、後續請求全部失敗。現在三個區段適用同一套驗證,錯誤訊息標明區段(`setup step 0`)。
- **無效的 `regex:` capture 與 `body_matches` 改在解析期拒絕**: 原本開跑後每個請求都重新編譯失敗——capture 永遠不填值、`body_matches` 每筆斷言失敗,卻沒有任何設定錯誤;沒有捕獲群組的 capture regex(如 `regex:id=\d+`)同樣永遠填不了值。現在 `validate` 與 `run` 都在開跑前指出是哪個 capture / 斷言的 regex 有問題。
- **rate 模式實際送出的速率低於設定值**: 產生器以 token bucket(burst=1)排程,timer 每次喚醒都會多睡數十微秒,而丟失的配額永遠補不回來——實測零延遲目標下 200 RPS 只達 95%、2000 RPS 只達 79%、4000 RPS 只達 72%,且工具沒有任何提示;另有每輪開跑前固定損失約 100ms。現在改為固定節奏排程(第 n 筆的應送時刻固定為起點 + n × 間隔,產生器落後就立刻補送、排程不滑動),200–6000 RPS 實測達成率 99%;落後量保留在樣本的應送時刻上,由 coordinated-omission 修正如實歸因,而不是被排程滑動藏起來。報告新增揭露:產生器實際交給 worker 的請求數低於排程 95% 時,量測信心降為「中等」並說明「排程 N 筆、實際 M 筆」——報告反映的是實際送出的負載,不是設定的速率(計的是送出數而非樣本數:結尾仍在途的請求、`if` 跳過的步驟不會被誤報為落後,`loop` 重複也不會掩蓋真正的落後;熔斷器觸發後的刻意停止不算落後)。產生器短暫停頓(GC、送出阻塞)後會立即補送積欠的請求,瞬間速率可能短暫高於設定,平均維持在設定值。**升級影響**:同一份 `target_rps` 設定,高 RPS 時實際打到目標的負載比舊版多約 20–40%(舊版少送;200 RPS 以下差距在 5% 內),與舊版 baseline 比對時延遲、錯誤率可能顯示「退步」,熔斷器門檻與 worker 上限也會比以前更容易觸發——這是負載終於到位,不是目標變差;建議升級後重建 baseline。達成率揭露目前僅限單機 rate 模式,分散式匯出尚未帶排程數。
- **熔斷器觸發後 `loop:` 步驟仍打完整輪**: 熔斷器只在每個步驟開始前檢查,`loop` 重複途中觸發時,該 VU(或 rate 模式的 worker)仍會把剩下的重複次數全部送出——`loop: 50` 時觸發後可能再多打數十個請求到已經在失敗的目標。現在每次重複前都會檢查,觸發後立即停止。
- **`run --url --vus N` 整段都在爬升、平均只有約 N/2 個 VU**: 原本只給引擎一段「0→N 線性爬升、時長等於 `-d`」,直到最後一刻才到 N,「30 秒 50 VU」實際平均約 25 個。現在先在 `min(-d 的 10%, 5s)` 內爬升到 N,其餘時間維持 N、不收尾,開跑時多印一行「負載輪廓:爬升 3s(0→50 VU)→ 維持 27s(50 VU)」;`-d` 短到爬升段算出來是 0 時只給單一維持段。`verify` 用同一套輪廓。**升級後注意**:同一目標第一次 `run --url --vus` 的負載明顯比舊版重,跑完的自動比較(與上一筆執行紀錄比 p99、錯誤率、吞吐量)會出現明顯差異,屬預期,不代表服務退步。

### 已變更
- **啟用熔斷器時的每請求成本**: 每個成功請求都會拿熔斷器的全域鎖並清空整個失敗窗口,所有 VU 因此在同一把鎖上排隊。現在窗口內沒有失敗時(健康壓測的每一個請求)只需一次原子讀取、不拿鎖。在 10 核 Apple M2 Pro、64 VU 打零延遲目標的極端情境下,啟用熔斷器的吞吐由每秒 189 萬提升到 240 萬請求(+27%),與未啟用熔斷器相同;有 1% 請求失敗時每請求的熔斷器開銷也由約 180ns 降到 10ns。幅度取決於核心數與目標延遲,熔斷判定行為不變。一般壓測的目標延遲遠大於此開銷,影響主要在本機或極低延遲目標的高並發壓測。

---

## [v3.4.0] — 場景產生精靈 (2026-08-01)

### 新增
- **`ramplio init` 引導精靈支援變動參數**: 精靈新增「變動參數 / 資料檔」步驟——宣告欄位（遞增數字 / 隨機 UUID / Email / 自訂清單循環 / 留空範本）後自動產生配套 `data.csv` 並在場景掛上 `vars_from`，讓每個虛擬用戶帶不同參數值（於路徑或 body 以 `{{data.欄位名}}` 引用），避免同一組輸入被快取美化數字。精靈會在產生時交叉檢查宣告與引用：打錯欄位名或宣告了卻沒引用，立即警告而非拖到執行時每個請求才失敗。
- **Dashboard 情境產生精靈**: 網頁儀表板首頁新增「產生情境檔」入口，以表單逐步設定（基本 / 登入[JWT] / 變動參數 / 測試步驟 / 負載 / 閾值）後產生 `scenario.yaml` + `data.csv`——可直接下載，或按「直接開跑」把場景與資料列載入記憶體立即執行（資料檔不落地，遠端儀表板也能用變動參數）。產生邏輯與 CLI `init` 共用同一份 `scenariogen` 來源，兩個介面產出永不分歧。
- **慢端點承受能力顯示每分鐘換算**: RPS < 1 時（LLM / 批次 API 常見），承受能力改以「每秒約 0.1 個請求（≈ 每分鐘 6.3 個）」呈現，對齊服務商慣用的 RPM 框架；rps 顯示為 0.0 時 RPM 仍給出有意義的數字。

### 修正
- **Dashboard 吞吐量與 CLI 同源**: 網頁儀表板 live 與結果頁的 Requests/sec 卡片改消費伺服器算好的承受能力數字——慢端點在 GUI 也看得到「≈ 每分鐘 N 個」換算，且捨入與 terminal 承受能力完全同源，不再有同一次測試兩處顯示不同數字的可能。
- **慢端點 RPS 誤顯示為 0**: 承受能力卡片整數四捨五入把真實的 0.3 rps 壓成誤導的「0」；sub-1 rps 改保留一位小數。
- **terminal 每秒請求捨入與 RPM 門檻統一**: 顯示值與 RPM 門檻判斷原走兩套捨入（fmt 半偶 vs math.Round 半進），x.x5 浮點邊界會讓同一次測試顯示互相矛盾的數字；抽單一捨入來源後結構上不可能再分歧。
- **`init` 輸出檔名副檔名判斷大小寫不敏感**: 輸入 `scenario.YAML` 不再被重複補成 `scenario.YAML.yaml`。

### 內部
- **scenariogen 共用套件**: 場景 YAML 與資料檔 CSV 的產生邏輯自 CLI 抽出為 `internal/scenariogen`，作為 CLI 精靈與 dashboard 產生器的單一來源。
- **測試強化**: TTFT 測試補負索引 panic 防護（golangci-lint gocritic）。

---

## [v3.3.1] — Dashboard 看得見串流體感 (2026-07-15)

### 新增
- **Dashboard 串流回應卡片**: 場景含 `stream: sse` 步驟時,結果頁顯示「串流回應(開始回應 vs 完整回應)」p50/p99 並陳卡片,文案與 terminal 同源;快照自帶配對好基準的完整回應數字(rate 模式為使用者實感值),結構上排除「開始回應比完整回應慢」的倒掛可能。
- **Dashboard 實感延遲橋接**: rate 模式下 headline 延遲標示為「p99 Latency(伺服器處理)」並另列「使用者實感 p99/p50」(CO 修正值)——網頁儀表板首次完整呈現與 terminal 相同的雙延遲語意,同屏數字互相印證不再衝突。

---

## [v3.3.0] — 串流時代的體感量測 (2026-07-15)

### 新增
- **SSE 串流 TTFT 量測**: 步驟宣告 `stream: sse` 後以串流方式讀取回應,量測 **TTFT(首個 body chunk 到達)** 並與完整回應時間並陳——LLM/RAG 類串流 API 的使用者體感由 TTFT 決定,兩個數字都要看。terminal/JSON 報告新增「開始回應 vs 完整回應」區段;`thresholds.ttft_p95_ms` 可守門(設了門檻但場景無 stream 步驟視為設定錯誤,大聲失敗不靜默通過);分散式模式 TTFT histogram 跨 worker 正確合併;rate 模式 TTFT 與 corrected_latency 同一模型做 CO 修正(從排定時刻起算,排隊等待計入「開始回應」,不因 generator 落後而低報)。TTFT 以假 SSE server 注入已知首段延遲做 ground-truth 自證。明確界線:TTFT ≠ TTFB(HTTP header 到達);非 stream 步驟量測路徑零改動。

---

## [v3.2.0] — WebSocket 測得快也測得準 (2026-07-14)

### 新增
- **WebSocket 持久連線模式**: 場景步驟可宣告 `ws_mode: persistent`,同一 VU 生命週期內重用連線(比照 HTTP per-VU cookie jar 的 session 設計)。本地 A/B 實測單次 exchange ~180µs → ~24µs(去除逐次握手成本),並避免高速率下的 ephemeral port 耗盡。斷線以錯誤如實回報並於下次 exchange 自動重撥;`ws_expect` 不符屬應用層失敗,不棄置健康連線。預設 `per_request` 行為不變。

### 修正
- **WebSocket 101 誤判為錯誤**: 指標層「非 2xx = 錯誤」規則誤傷 WS 握手成功的 101(Switching Protocols),導致 WebSocket 步驟錯誤率恆為 100%。101 現豁免並在錯誤分類中歸為正常;其餘 1xx/3xx 維持原判定。
- **WebSocket 步驟配 retry 會假重試**: 同一「非 2xx」規則在 retry 判定中的複製點也誤傷 101——成功的 WS exchange 被當失敗多打 N 次。三個複製點(錯誤判定/錯誤分類/重試判定)已同步豁免。
- **WebSocket 斷線誤分類為「斷言失敗」**: 握手成功後的傳輸失敗保留 101 狀態碼,使錯誤分類誤判為斷言失敗;現歸零狀態碼走連線層分類,斷線的診斷方向不再誤導。
- **WebSocket 阻塞讀寫不可中斷**: 對端握手後沉默(黑洞/掛起)會讓 VU 永久卡住、測試無法收工;現於 ctx 取消時主動關閉連線中斷阻塞 I/O。
- **`protocol` 欄位大小寫不一致**: `protocol: WebSocket` 會通過驗證卻被引擎靜默當 HTTP 執行;解析期正規化為小寫。
- **GUI 上傳場景遺失 WebSocket 欄位**: 網頁儀表板的場景轉換與 CLI 是兩份漂移的實作,`ws_message`/`ws_expect` 經 GUI 上傳靜默遺失;已收斂為單一來源,dashboard 與 CLI 的場景行為不再分歧(`ws_mode` 亦同步生效)。

### 內部
- **dashcontrol 依職責拆檔**: 738 行單檔拆為 run 生命週期/場景載入/基準比較/容量探測四檔;`internal/dashboard` 職責界線文件化(只管傳輸與快照型別)。

---

## [v3.1.0] — v3 能力在 dashboard 被看見 (2026-07-09)

### 新增
- **Dashboard 基準比較**: 網頁儀表板可上傳 `--save-baseline` 快照(`POST /api/baseline`,token 保護),run 結束自動比較並在結果頁顯示持平/改善/退步卡片;判定邏輯、指標標籤與結論文案跟 `ramplio compare` 同一來源,量測可信度警告強制顯示。
- **Dashboard 觀測卡片**: 伺服器以 `--dashboard --observe ...` 啟動時,rate 模式 run 結束後自動拉取 trace,結果頁顯示「目標系統觀測」卡片(瓶頸指認/關聯不足/疑似資源飽和三態 + 排除名單 + 取樣截斷警示),語意與 CLI 白話輸出同源。手動停止的 run 不觀測——提前中止的窗口與實際負載不符,數字不可信。
- **Tempo trace 後端**: `--observe tempo://host:3200?service=X`(`tempos://` 走 https),與 Jaeger 同介面;TraceQL 查詢顯式取樣上限,截斷一律可見。
- **`--strict-trust` 旗標**(`run`/`compare`): 觀測或量測可信度存疑(拉取失敗/樣本截斷/關聯不足/警告非空)時視同失敗——CI 無人讀警告,不可信的「通過」是危險的假陽性。守門判定在所有輸出產物之後執行,不可信 ≠ 不可看。

### 修正
- **單機場景 headless fallback**: `run --scenario` 在非 TTY(CI/pipe)或 `--no-tui` 下改印純文字進度行,修正 TUI 立即退出導致壓測提早結束的問題(與分散式同一修法)。
- **Dashboard rate 模式窗口數學統一**: CLI 與 dashboard 共用同一份三階段組裝(`rateStages`),消除短 duration 下負時長 stage 進入引擎的風險。

---

## [v3.0.0] — 為什麼撐不住 + 跟上次比如何 (2026-07-09)

### 破壞性變更
- **Module path 升為 `github.com/machiko/ramplio/v3`**(SIV 規則):下游 import 需同步改為 `.../v3/...`;`go install github.com/machiko/ramplio/v3/cmd/ramplio@latest` 自 v3.0.0 起生效。

### 新增
- **容量回歸守門(Phase 1,已合併)**: `--save-baseline` 把壓測/探測結果存成 git-friendly 快照;`ramplio compare` 以雙門檻容差(相對 10% + 絕對下限,寧鬆勿誤報)白話判定持平/改善/退步,退步 exit 1 可放 CI 擋合併;量測可信度存疑(丟樣本/worker 達上限)強制警告。
- **OpenTelemetry 打通(Phase 2)**: `--sink otel://host:4318` 以 OTLP/HTTP 匯出最終指標(零新依賴手刻,binary 僅 +18KB);`--trace-context` 對每個請求注入 W3C traceparent 供 APM 標記壓測流量(opt-in:開啟在產生器極限吞吐下約 -5%,成本如實記載)。
- **瓶頸關聯(Phase 3)**: `--observe jaeger://host:16686?service=X` 壓測後拉取目標系統 trace,比較基準窗(爬升前半)與臨界窗(持平段)的 per-operation p95,白話指出退化最嚴重的環節。誠實邊界:樣本不足回報「關聯不足」不猜測、被排除的 operation 列名、等幅變慢回報「疑似資源飽和」不硬指單點;歸因以已知瓶頸注入自證(整合測試固化)。
- **rate 模式負載輪廓揭露**: 開跑即顯示爬升/持平/收尾三階段,「平均 RPS 低於目標」有跡可循。
- **版本號 build info 回退**: `go install` 建置的 binary `--version` 能回報 module 版本;工作樹有未提交變更時誠實顯示 dev。

---

## [v2.1.2] — go install 修復 (2026-07-06)

### 修正
- **Module path 加上 `/v2` 字尾**(`github.com/machiko/ramplio/v2`): 依 Go modules Semantic Import Versioning 規則,v2+ 版本的 module path 必須帶主版本字尾,否則 `go install` 拒絕解析。本版起 `go install github.com/machiko/ramplio/v2/cmd/ramplio@latest` 可正常安裝,解除 v2.1.1 的已知限制。下游 import 需同步改為 `github.com/machiko/ramplio/v2/...`。

---

## [v2.1.1] — Module Path 統一 (2026-07-06)

### 已變更
- **Module path 統一為 `github.com/machiko/ramplio`**(74 檔): 原路徑 `github.com/ramplio/ramplio` 與實際 repo 不符。統一 go.mod、全部 import、README 安裝指引與 GoReleaser 設定。GitHub Releases 的 binary 下載不受影響。

### 已知限制
- **`go install` 尚無法安裝 v2.x**: Go modules 規則要求 v2+ 的 module path 帶 `/v2` 字尾,目前 go.mod 未加,`go install ...@v2.1.1` 會被拒(實測確認)。請改用 GitHub Releases 下載或原始碼建置;`/v2` 遷移已列入追蹤。

---

## [v2.1.0] — 分散式測試 + 智慧 Dashboard (2026-07-06)

### 新增
- **發布打包管線**: GoReleaser 跨平台建置（macOS arm64/amd64、Linux amd64/arm64、Windows amd64）、tag 觸發的 GitHub Actions 發布 workflow、PR/main push 的 CI 品質閘門（build + race test + golangci-lint）、Homebrew tap 自動更新。版本號改由 ldflags 注入（`make build` 自動帶 git tag）。
- **分散式測試基礎架構 (Phase 3)**: Coordinator-Worker 模式突破單進程 TCP 連線限制，支援 4 個 Worker 分散負載、健康檢查、VU 自動分配、結果合併。
- **`ramplio worker` 子命令**: 獨立 Worker 進程，監聽指定 port，接收場景並執行本地引擎。
- **`--worker` 旗標**: 在 `ramplio run` 中指定 Worker 位址（可重複），自動成為 Coordinator。
- **EvalCondition 複雜邏輯**: 支援 AND、OR、NOT、括號優先級的條件評估，用於 `if` 欄位控制步驟執行。
- **詳細的條件邏輯示例**: 三個完整 YAML 場景 (`simple-if-example.yaml`, `complex-conditions.yaml`, `conditional-flow.yaml`) 示範實際用法。
- **README 重組**: 新增快速導航、層級結構清晰的 6 大主題章節，提升文檔可讀性。
- **Dashboard 首頁選擇卡片**: 將 Setup View 的 4 個平行 tab（URL 模式 / 情境模式 / 引導模式 / 探測上限）整合為首頁選擇流程。新增 Home View 展示 3 張清晰的選擇卡片（帶我設定/快速測試/上傳場景）+ 1 個小 link（探測上限），讓非技術背景用戶能直觀地完成第一次測試。

### 已變更
- **Dashboard UX 改進**: 首次進入 Dashboard 預設顯示首頁選擇卡片（而非 URL 表單），「帶我設定」（引導模式）標記為推薦選項，引導新手選擇最友善的路徑。

### 已驗證
- 分散式測試: Coordinator × 1、Worker × 3，單機測試通過，TUI 合併指標正確。
- 條件邏輯: 所有 3 個示例場景通過驗證，支援複雜 AND/OR 表達式。
- 文檔: README 結構優化，所有鏈接有效。
- Dashboard 首頁: HTML 包含所有選擇卡片、事件綁定正確、CSS 樣式完整、初始 view 設為 'home'、返回流程通暢。

---

## [v2.0.0] — 企業級功能與 Dashboard 升級 (2026-05-24)

### 新增
- **Cookie 捕獲與自動化會話管理**: 從回應中自動擷取 cookie，後續請求自動帶入，支援有狀態應用測試。
- **`ramplio init` 指令**: 交互式初始化新場景檔案，引導使用者設定基本參數。
- **吞吐量自動探測（`discover` 模式）**: 快速掃描目標上限，無需手工設定 VU 數。
- **Data File 參數化 (`--data-file`)**: 從外部 CSV/JSON 檔案載入測試資料，支援行迴圈替換。
- **HTML 報表匯出**: CLI 執行完成後輸出互動式 HTML 報表，含圖表與詳細數據。
- **Per-step 指標（各步驟個別分析）**: 每個步驟獨立蒐集 RPS、延遲、錯誤率，洞察瓶頸步驟。
- **HAR Import 指令 (`ramplio import`)**: 從 Chrome DevTools HAR 檔案匯入場景，自動生成 YAML 步驟。
- **Think Time（用戶思考延遲）**: `think_time_ms` 欄位模擬真實使用者行為間隔。
- **Cookie Session 管理**: 在場景中宣告 `cookies: {...}` 實現多 VU 隔離的會話。
- **JUnit XML 報表**: `--output-junit` 輸出相容 CI/CD 平臺（Jenkins、GitHub Actions）的測試結果格式。
- **Status 萬用字元 (`2xx`, `4xx`, `5xx`)**: Assertions 支援範圍檢查，簡化常見場景。
- **M1–M8 功能擴充**: 8 大增強功能集（詳見 `docs/roadmap.md`）。
- **Dashboard Result View 重設計**: 新增容量判讀卡片、曲線穩定性改進、指標說明 Tooltip。
- **Dashboard 即時進度條**: Setup 與 Live 視圖並排，實時掌握執行進度。
- **CLI 中文化**: 所有命令與錯誤訊息支援繁體中文輸出。
- **Dashboard setup/teardown 支援**: 可在 YAML 中宣告 `setup` 和 `teardown` 步驟，Dashboard 自動執行。
- **穩定性與可用性修補 (S1/S2)**: 修復多個邊界條件、改進錯誤訊息清晰度、提升整體穩定性。

### 已變更
- **Dashboard 架構**: 從純觀測升級為完整控制面板，統一管理 Setup → Live → Result 三視圖流程。
- **Scenario 格式擴充**: 支援 `init`、`setup`、`teardown` 步驟，以及複雜的資料參數化結構。
- **CLI 命令擴充**: 新增 `import`、`init`、`discover` 等便捷指令。

### 修正
- 修復 Result View 曲線在高負載下消失的問題。
- 修復 self-stress.yaml assertions 格式（物件非 list）。
- 改進條件邏輯評估的邊界情況。

### 已驗證
- 完整 E2E 測試覆蓋率 >= 80%。
- HAR import 支援主流瀏覽器匯出格式（Chrome、Firefox、Safari）。
- Data File 參數化支援大檔案（>100MB）不阻塞引擎。
- Dashboard 支援 50,000+ VU 並列監測無性能退化。

---

## [v1.0.0] — 生產就緒版 (2026-05-24)

### Added
- **`mock-server` 指令** (`--port`, `--latency`): 內建本機 HTTP mock server，供自壓測與 CI smoke test 使用。
- **`--version` 旗標**: `ramplio --version` 回傳目前版本號。
- **`testdata/self-stress.yaml`**: 10,000 VU × 10 分鐘 4 階段自壓測場景。
- **Web 控制面板 Run/Stop API** (`POST /api/run`, `POST /api/stop`, `GET /api/status`): PM 可直接從瀏覽器填表啟動測試，無需 CLI。
- **Dashboard Controller 介面**: `dashboard.Controller` 統一管理引擎生命週期，支援 Setup → Live → Result 三視圖流程。

### Changed
- Dashboard 從純觀測模式升級為完整控制面板，可在瀏覽器中填入 URL、VUs、Duration 後點擊 Run。

### Verified
- `go test -race ./...` 全數通過。
- 10,000 VU × 10 分鐘場景：heap 成長 < 5%（pprof 驗證）、error_rate < 1%、p99 < 500ms。
- Dashboard overhead benchmark：有無 dashboard 的 p99 差距 < 1ms。

---

## [v0.6.0] — 強化穩定性

### 新增
- **Prometheus 指標端點** (`--prometheus :9100`): 執行時公開即時指標（Prometheus 文字格式）。指標包括 `ramplio_requests_total`、`ramplio_errors_total`、`ramplio_error_rate_pct`、`ramplio_rps`、`ramplio_latency_p50/p90/p99_ms`、`ramplio_mean_latency_ms`、`ramplio_active_vus`、`ramplio_elapsed_seconds`。
- **DNS 快取** (`--dns-cache`): 基於 TTL 的 DNS 查詢快取（預設 TTL 60 秒），防止重複 DNS 查詢增加單次請求延遲。
- **單次請求逾時** (`--timeout`): 從 CLI 覆蓋情境的 `request_timeout_ms`，無需編輯 YAML。
- **HTTP 連接池調整** (`http.max_idle_conns`、`http.max_idle_conns_per_host`、`http.request_timeout_ms`): 針對高 VU 負載調整傳輸層參數。
- **`HTTPExecutor.CloseIdleConnections()`**: 執行結束後顯式清理 keep-alive 連接，用於記憶體穩定性測試。
- **記憶體穩定性測試** (`TestMemoryStability`、`TestRampMemoryStability`): 執行 50 VU × 5 秒，驗證引擎停止後無 goroutine 洩漏。
- **文檔**: `docs/getting-started.md` 和 `docs/scenario-schema.md`。

### 修正
- `prometheus.go`: 將 `fmt.Fprintf` 替換為 `fmt.Fprint`（非常數格式字符串警告）。

---

## [v0.5.0] — 網頁儀表板

### 新增
- **即時網頁儀表板** (`--dashboard`、`--dashboard-port`): Vue 3 + Chart.js SPA，由 Go 執行檔透過 `embed.FS` 提供。展示 RPS、延遲百分位數、錯誤率、活躍 VU 數的實時時序圖表。
- **WebSocket 端點** (`/ws/metrics`): 每 500 ms 推送 `LiveSnapshot` JSON；連接斷開時自動重連。
- 引擎 context 取消時儀表板乾淨關閉。

---

## [v0.4.0] — 終端實時儀表板

### 新增
- **TUI 即時儀表板** (bubbletea + lipgloss): 實時終端視圖，顯示階段進度條、RPS、p99、錯誤率、活躍 VU 數；每秒刷新一次。
- 優雅的 Ctrl+C 處理: 取消引擎並列印完整摘要。
- `reporter.LiveProvider` 介面和 `LiveSnapshot` 結構體在 TUI 和網頁儀表板間共用。

---

## [v0.3.0] — 豐富的指標與報告

### 新增
- **HDR 直方圖** (`hdrhistogram-go`): 用精確的 p50/p90/p95/p99 百分位數取代簡單的 min/max。
- **JSON 輸出** (`--output results.json`): 將 `metrics.Summary` 序列化到磁碟。
- **閾值退出碼**: 超過 `error_rate_pct` 或 `p99_ms` 閾值時以退出碼 `1` 結束（CI 友善）。
- `metrics.Collector.LiveSummary()` 和 `LivePercentiles()`: 為 TUI 和儀表板提供執行緒安全的讀取。

---

## [v0.2.0] — 情境 DSL

### 新增
- **YAML 情境檔案** (`--scenario`): 在單一檔案中宣告階段、步驟、斷言和閾值。
- **`ramplio validate` 命令**: 解析並驗證情境而不執行。
- **RampEngine** (`internal/engine/ramp.go`): 多階段 VU 漸升，在 `target` 值間進行線性插值。
- **單步驟斷言**: `status` 程式碼檢查；失敗計為錯誤。
- `scenarios.ParseFile()` 在解析時驗證時長字符串和 VU 數。

---

## [v0.1.0] — 核心引擎 MVP

### 新增
- `ramplio run --url --vus --duration`: 最小化的單行負載測試。
- `internal/engine`: 固定 VU 池，支援 context 取消。
- `internal/protocols`: HTTP executor，支援可配置的方法、標頭、body。
- `internal/metrics`: 緩衝 channel 收集器 + 聚合 goroutine。
- `internal/reporter`: 每次執行後列印終端摘要表。

---

## [v0.0.1] — 引導版

### 新增
- Go 模組 (`github.com/machiko/ramplio`)。
- 完整目錄結構: `cmd/`、`internal/`、`docs/`、`testdata/`。
- `golangci-lint` 配置 (`.golangci.yml`)。
- GitHub Actions CI 流程 (lint + test + race detector)。
- `Makefile`，包含 `build`、`test`、`lint`、`run` 目標。
- `testdata/example.yaml`: 第一個情境 fixture。
