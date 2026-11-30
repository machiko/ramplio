# CARD：GUI 打開就能用、安全、而且有記憶（卡 G1）

- 分支：`feat/dashboard-g1`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/dashboard-g1`）
- 基準：`main` @ d18958e（v3.5.0）
- 規模：一般（含資安面：存取控制、綁定位址）
- 狀態：第 5 段第 1 輪修正完成（2026-11-30）：H1、M1、L1 已修，完成檢查、`go test -race ./...`、build、vet、gofmt 全綠；golangci-lint 待 CI 確認。下一步：回第 4 段複審（含資安），以及主對話的瀏覽器端到端實測

## 規格

### Context

v3.5.0 把 CLI 的易用性路線做完了，但網頁 GUI（`ramplio run --dashboard`）還是「連作者都不會用」。我開了一個 agy pane（`wA:pC`，唯讀 plan 模式），跟它論證了三輪，並請 Explore agent 獨立盤點 GUI。最後的共識是：先修「壞掉」和「不安全」，再加一個看得見的亮點；單一輸入框加 curl 留到下一張卡。理由是 GUI 要先能安全地收憑證，才能讓人貼 curl。

### 實測與讀程式確認的問題

| # | 問題 | 位置 |
|---|---|---|
| 1 | 開了 `--dashboard-token`，整頁就壞掉：前端的 fetch 和 WebSocket 都不帶 token，全部回 401，WS 每 2 秒重連一次 | `dashboard.html:3209`、`:3293` 等；`server.go:98` 的 `requireToken` 其實已經支援 Bearer 和 `?token=` |
| 2 | 重新整理後結果消失：前端只有在 `view==='live'` 時收到 done 才會切到結果頁，但 `/api/status` 其實有 result | `dashboard.html:3248`、`:3260` |
| 3 | 用 `--scenario` 啟動會卡在首頁：只設了 `setupMode`，沒切到 `view`；從首頁點進情境模式時，`clearScenario` 又把 CLI 載入的情境清掉 | `dashboard.html:3021`、`:3218`、`:3617` |
| 4 | 印出 `http://[::]:9999`；綁定所有網卡、預設沒有 token；`CheckOrigin` 一律通過，`/api/*` 也不檢查來源 → 同網段的人，或開發者瀏覽器裡的惡意網頁，都能叫這台機器去壓測任意目標，甚至帶著已載入情境裡的憑證 | `listener.go:9`、`server.go:91`、`run.go:370-376` |
| 5 | `/api/report` 寫好了，前端卻沒有按鈕 | `server.go:291`；前端搜尋不到 |
| 6 | 只有手動上傳 baseline JSON 才會比較；GUI 跑完的結果不留存，也不會跟上一次比 | `dashcontrol.go:394`；`autohistory.go` 只有 CLI 在用 |
| 7 | guided 模式的網址原樣透過 `/ws` 廣播，沒有遮罩 | `server.go:62` |

### 共識的三張卡

- **G1（本卡）：** 安全底座＋修好壞掉的流程＋自動留存與跟上次比較。
- **G2：** 首頁改成單一輸入框（網址或 curl）＋header／body＋預檢＋寫入守門＋微調參數重跑。
- **G3：** discover 結果一鍵轉成情境＋首頁列出最近的測試紀錄。

### 規模

一般，但含資安面：改到存取控制與綁定位址，所以獨立審查要包含資安。分支 `feat/dashboard-g1`，用獨立的 worktree，照七段走。

### 目標

1. **本機安全預設：**
   - 新增 `--dashboard-host`，預設 `127.0.0.1`。
   - 啟動時印出並自動開啟 `http://127.0.0.1:<port>/`；有 token 時網址帶 `?token=`。
   - 綁定的不是 loopback 又沒有 token 時，拒絕啟動，並提示加 `--dashboard-token`。這跟 `--allow-write` 一樣是 fail-closed。
2. **擋跨站請求：** 做一個共用的同源守門，套在 `/ws` 和所有 POST／DELETE 的 `/api/*`：
   - `Sec-Fetch-Site` 存在、而且不是 `same-origin` 或 `none` → 403。
   - `Origin` 存在、而且 host 不等於 `r.Host` → 403。
   - 沒設 token 時，POST／DELETE 必須帶同源的 `Origin`。
   - 不改各 API 原本的 Content-Type 契約（stop 沒帶、YAML、octet-stream 都維持原樣）。
3. **前端串好 token：**
   - 開頁時從 `?token=` 讀出，存進 `sessionStorage`，再用 `history.replaceState` 把網址列的 token 抹掉。
   - 所有 fetch 帶 `Authorization: Bearer`，WS 帶 `?token=`。
   - 重新整理後仍然有效。
4. **狀態恢復：**
   - 開頁或重新整理時，後端如果已經是 done（壓測或 discover 跑完），直接顯示該次的結果頁。
   - 用 `--scenario` 啟動時，直接進情境預覽頁。
   - 從首頁點進情境模式時，不清掉已經載入的情境。
5. **結果頁加「下載 HTML 報告」：** 接到 `/api/report`，並帶上 token。
6. **自動留存與跟上次比較：**
   - 只做「URL 快速測試（VU／rate）」和「discover」兩種模式；判斷「同一個目標」直接沿用 CLI 的 `runTargetKey`／`discoverTargetKey`，所以 CLI 和 GUI 的紀錄互通。
   - 沒中斷、沒加 `--no-history`（要傳進 dashboard）時，存進 `.ramplio/runs/`。
   - 有手動上傳 baseline 時，以它為準；否則自動跟同目標的上一筆比較，點亮 run 結果頁原本就有的比較卡。
   - `DiscoverResultSnap` 加 `Compare`，discover 結果頁也加一張比較卡。
7. **遮罩：** `/ws` 廣播的 guided 網址改用 `maskURLForDisplay`。

### 非目標

- 不改首頁 5 選 1 的版面；不加 curl、header／body、預檢、寫入守門、微調參數重跑（留給 G2）。
- guided 和情境（上傳或產生的）模式不做自動歷史，因為它們沒有穩定的 CLI 目標判斷依據。
- 不做首頁最近紀錄清單（留給 G3）。
- 不改 CDN 依賴，也不調整中英混雜的文案。

### 驗收情境（給定／當／則）

1. **預設安全：** `run --dashboard` → 印出並開啟 `http://127.0.0.1:9999/`；從其他網卡位址連不上；帶跨站 `Origin` 的 POST `/api/run` 和 WS → 403；同源 → 正常。
2. **對外開放要 token：** `--dashboard-host 0.0.0.0` 沒給 token → 拒絕啟動，exit 非 0，訊息提示 `--dashboard-token`；給了 token → 能啟動。
3. **token 串好：** 帶 token 開啟網址 → 網址列變成 `/`、WS 連上、開跑和下載報告都不會 401；重新整理後仍然有效。
4. **重新整理不丟結果：** run 和 discover 跑完後重新整理 → 停在結果頁，看得到指標和比較卡。
5. **`--scenario` 直接進預覽：** 開啟後直接看到步驟預覽和 Run；從首頁點進情境模式也不會清掉。
6. **下載報告：** 結果頁按鈕下載到 `ramplio-report.html`，有 token 時也能下載。
7. **CLI 和 GUI 互通比較：** CLI 先 `run --url X --vus 5 -d 5s`，GUI 用相同參數再跑 → 結果頁自動出現「跟上一次比」；discover 同樣適用；手動上傳 baseline 時以它為準；`--no-history` 時不存也不比。
8. **遮罩：** guided 模式的網址帶 `?token=SECRET` 時，`/ws` 訊息裡沒有 `SECRET`。

### 實作計畫（檔案）

- `internal/dashboard/listener.go`：`newListener(host, port)`。
- `internal/dashboard/server.go`：
  - `New` 加 host；
  - 新增同源守門 helper，套在 upgrader 的 `CheckOrigin` 和 POST／DELETE 路由；
  - guided 網址改遮罩。遮罩函式在 `cmd/ramplio`，可以由 controller 先遮好再交出來，或把 `maskURLForDisplay` 搬到共用套件。先讀程式再決定，並記進 Decisions。
- `internal/dashboard/controller.go`：`DiscoverResultSnap.Compare *CompareSnap`。
- `internal/dashboard/templates/dashboard.html`：token 處理、開頁時恢復狀態、`--scenario` 直接進預覽、報告按鈕、discover 比較卡（沿用 `:2545` 的 compare-section）。
- `cmd/ramplio/run.go`：
  - 新增 `--dashboard-host`、非 loopback 沒 token 就拒絕；
  - 印出並開啟 loopback 網址；
  - 把 `noHistory` 傳進 dashboard。
- `cmd/ramplio/dashcontrol.go`、`dashcontrol_discover.go`：結束時存紀錄並自動比較，重用 `autohistory.go` 的 `runTargetKey`／`discoverTargetKey`、`historyDir`、`history.List`／`Save`／`PreviousSameTarget`、`baseline.Compare`、`dashboard.CompareSnapFrom`。
- **測試：**
  - `internal/dashboard/server_test.go`：同源守門、非 loopback 綁定；
  - `cmd/ramplio/dashcontrol_*_test.go`：自動留存、比較、`--no-history`、遮罩；
  - 前端照既有慣例用 HTML 字串斷言，例如 `capacity_ui_test.go`；
  - 端到端由主對話用瀏覽器實測。
- `CHANGELOG.md` [Unreleased]：寫明行為變更——預設只綁本機、對外開放需要 token、沒 token 時 API 需要同源 Origin。
- `README.md`／`docs`：dashboard 段落補上 `--dashboard-host`。
- **實作時補進計畫的檔案**（理由見 Decisions）：
  - `cmd/ramplio/autohistory.go`：把 `recordAndDiff` 的「存檔＋找上一筆＋比較」抽成 `saveAndCompare`，讓 CLI 與 GUI 共用。
  - `internal/dashboard/compare_snap.go`：`CompareSnap.AutoPrevious`。
  - 簽章變更連帶修改：`internal/engine/bench_test.go`、`cmd/ramplio/dashcontrol_observe_test.go`。
  - 同源守門連帶調整：`internal/dashboard/generate_test.go`。
  - 新測試檔：`cmd/ramplio/dashcontrol_history_test.go`、`cmd/ramplio/dashcontrol_host_test.go`、`internal/dashboard/dashboard_ui_test.go`。

**超出一天時的拆法：** 目標 6 拆成 G1b。目標 1–5、7 是安全和壞掉的流程，必須一起上。

### 完成檢查

`go test ./internal/dashboard/... ./cmd/ramplio/... -run 'Origin|Loopback|DashboardHost|DashboardHistory|DashboardCompare|GuidedMask|Restore|Report'` 先紅後綠，接著跑：

- `go test -race ./...`
- `go build ./...`
- `go vet ./...`
- `gofmt -l .`
- golangci-lint：本機沒裝，待 CI 確認。

### 驗證（端到端，主對話做）

1. `ramplio mock-server --port 8080`，接著 `ramplio run --dashboard`，確認印出 `http://127.0.0.1:9999/` 並自動開啟瀏覽器。
2. 在瀏覽器跑「快速測試」兩次 → 第二次出現「跟上一次比」；按 F5 仍停在結果頁；下載報告。
3. `curl -X POST -H 'Origin: http://evil.example' localhost:9999/api/run` → 403。
4. `--dashboard-host 0.0.0.0` 不給 token → 拒絕；給 token → 從網址進入，網址列被清掉，可以正常操作。
5. `--scenario testdata/<既有情境>.yaml` → 直接進預覽頁。

### 流程（備註）

1. 照這份計畫在分支上寫 `.desk/CARD.md` 規格，請你確認。
2. 開 worktree 和 pane，讓實作 agent 用 TDD 實作。
3. 我跑測試並做瀏覽器實測。
4. 派獨立審查，含資安面。
5. 你同意後才 push 並開 PR。

agy pane 會保留，實作期間可以繼續問它。

## Decisions

- 2026-11-30 與 agy 三輪論證後定案：G1＝安全底座＋修壞掉流程＋自動留存比較；curl 單一輸入框延到 G2（需先有安全底座才能讓 GUI 收憑證）。
- 2026-11-30 非 loopback 且無 token 時拒絕啟動（fail-closed，與 --allow-write 一致）。
- 2026-11-30 自動歷史只做 URL 快速測試與 discover，key 沿用 CLI，guided／scenario 不做（無穩定 key）。
- 2026-11-30（實作）**遮罩由 controller 先做**，不搬 `maskURLForDisplay`。它跟 `maskQuery`、`sensitiveQueryKeyParts`、`maskedValue` 綁在 `cmd/ramplio/preflight.go`，搬套件要動計畫外的檔案，而 `internal/dashboard` 本來就只負責傳輸（td-2）。所以 `ActiveGuidedProfile()` 改回傳 URL 已遮罩的副本，實際壓測仍用 `c.lastProfile` 的原網址。`server.go` 不必為遮罩改動。
- 2026-11-30（實作）**沒有拆 G1b**：評估目標 6 在同一輪做得完，目標 1–7 一起交付。
- 2026-11-30（實作）**既有測試加上同源 Origin，這不是放寬**：`server_test.go` 的 baseline 上傳／刪除、run、stop 和 `generate_test.go` 的 `postGenerate`，原本用不帶 Origin、也沒設 token 的 POST／DELETE 模擬正常操作。新規則下這正是要擋的請求（403），所以改走 `postSameOrigin`，模擬瀏覽器從儀表板頁面本身送出的請求，被測的 handler 行為沒變。「不帶 Origin 也沒 token → 403」另有負向測試釘住；有 token 只帶 Bearer、不帶 Origin 的情況（`TestServer_Token_*`）維持原樣。
- 2026-11-30（實作）**`saveAndCompare` 抽到 autohistory.go**：GUI 要的是「存＋找上一筆＋比較」的結果，不要終端文字。抽出後 `recordAndDiff` 只負責 render，CLI 輸出不變；`autohistory_test` 仍全綠。這樣避免在 dashcontrol 複製同一段 List／Save／PreviousSameTarget／Compare 邏輯。
- 2026-11-30（實作）**用 `CompareSnap.AutoPrevious` 區分比較對象**：前端靠它把標題換成「跟上一次比（同一個目標、同樣設定）」，並把「基準：」換成「上一次：」。手動上傳 baseline 時為 false，標題維持原樣。
- 2026-11-30（實作）**controller 預設不留存**：`recordDir` 空字串＝不存，只有 `runDashboard` 會設成 `dashRecordDir(noHistory)`（與 CLI 同一個 `historyDir()`）。這樣既有的 controller 測試不會把紀錄寫進 repo 目錄。
- 2026-11-30（實作）**discover 也套用「上傳 baseline 優先」**：以前 discover 完全不跟上傳的 baseline 比較。現在照目標 6 的規則先比上傳的；如果上傳的是 run 型 baseline（沒有 discover 區段），比較失敗只在 stderr 警告、不掛卡片，留存照常。
- 2026-11-30（實作）**`CheckBind` 放在 dashboard 套件**：`runDashboard` 在任何副作用（綁 port、開瀏覽器）之前先檢查；`Server.Start` 也會再檢查一次（縱深防禦）。`localhost` 照名稱視為 loopback；其他主機名稱無法確定解析結果，一律當作對外。
- 2026-11-30（實作）`runDashboard` 參數改用 `dashboardOptions` 結構：原本已有 10 個位置參數，再加 host、noHistory 就太容易傳錯。
- 2026-11-30（第 5 段第 1 輪）**H1 DNS rebinding**：loopback 綁定時，所有路由都套 Host 守門（`guardHost` 包住整個 mux，涵蓋 `/`、`/ws`、全部 `/api/*`，GET 也算）。Host 去掉 port、`[]` 和尾端的 `.` 後，只接受 `localhost`（不分大小寫）或 loopback IP，其他一律 403。非 loopback 綁定一定有 token，使用者會用區網 IP 或主機名稱連進來，所以不做白名單。這個分支用套件內測試直接呼叫 `hostAllowed` 驗證，不實際綁 0.0.0.0，免得測試在開發機上對外開 port。代價：用 `/etc/hosts` 自訂名稱指向本機的連法會被拒，已寫進 CHANGELOG。
- 2026-11-30（第 5 段第 1 輪）**M1**：`/api/status`、`/api/report` 包上 `requireToken`，前端已經用 apiFetch 帶 Bearer。舊測試 `TestServer_Token_AllowsStatusWithoutCredential` 釘的正是這次要改掉的行為，所以換成 `TestServer_Token_StatusRequiresToken`／`ReportRequiresToken`（沒 auth 回 401，有 Bearer 回 200／404）。另加 `TestServer_NoToken_StatusAndReportOpen`，確認沒設 token 時行為不變。這是收緊不是放寬。
- 2026-11-30（第 5 段第 1 輪）**L1**：`dashboardBrowserURL` 遇到 unspecified 位址（0.0.0.0、::）一律印並開啟 `127.0.0.1`。綁 `::` 的雙堆疊 socket 也接受 IPv4，網址也跟預設綁定時一致。原本 `[::]` 對應 `[::1]` 的測試案例改成 `127.0.0.1`。
- 2026-11-30（第 5 段第 1 輪，不處理，建議另開卡）：
  - L2：token 改放 URL fragment，避免出現在伺服器日誌或 Referer。
  - L3：token 改用常數時間比較（`subtle.ConstantTimeCompare`）。
  - done 狀態下重新載入 scenario 時，恢復畫面的優先序（目前結果頁優先於情境預覽）。
  - Stop 後立刻 Start 的既有 state 競態。
- 2026-11-30（實作，計畫外觀察；第 5 段第 1 輪已處理：DNS rebinding＝H1，status／report 的 token＝M1）：`/api/report` 與 `/api/status` 原本就不檢查 token。設了 token 時，同網段的人仍讀得到最近一次的結果和報告。另外沒有檢查 `Host` header，DNS rebinding 可以繞過同源守門，因為那時連線的 host 等於 Origin。這兩點都不在本卡目標內，交給第 4 段審查裁決要不要另開卡。

## History

- 2026-11-30 開卡，規格經使用者確認。（f746b93）
- 2026-11-30 第 2 段：先寫驗收 1–8 的測試，再加最小簽章 stub 讓測試編譯，跑完成檢查得到 RED。dashboard 套件有 9 個頂層、12 個子測試失敗，例如跨站 POST 拿到 202、預設沒綁 127.0.0.1、前端標記不存在。cmd 套件有 9 個失敗，例如紀錄 0 筆、Compare 為 nil、guided 網址含 SECRET、缺 `--dashboard-host`。`TestDashboardHost_RefusesNonLoopbackWithoutToken` 在 stub 下會真的啟動並阻塞，RED 時用 `-skip` 排除（第一次沒排除，可能開了一個隨機 port 的瀏覽器分頁）。實作後完成檢查轉綠。（fa6d660）
- 2026-11-30 第 3 段：`go test -race ./...` 全部 ok；`go build ./...`、`go vet ./...` 通過；`gofmt -l .` 無輸出；內嵌 script 用 `node --check` 檢查語法正確。golangci-lint 本機沒裝，待 CI 確認。
- 2026-11-30 第 4 段資安審查：1 HIGH（H1 DNS rebinding）、1 MEDIUM（M1 status／report 沒有 token 保護）、數條 LOW。
- 2026-11-30 第 5 段第 1 輪：先寫測試，並加 `hostAllowed` stub（一律回 true）讓測試編譯。RED：dashboard 套件有 `TestOrigin_DNSRebindingHostRejected` 6 個子項（POST stop／run、GET status／report／`/`、ws）、`TestOrigin_LookalikeHostsRejected` 4 項、`TestServer_Token_StatusRequiresToken`、`TestServer_Token_ReportRequiresToken`、`TestOrigin_NonLoopbackBindSkipsHostAllowlist` 失敗，原因是拿到 200／101 而不是 403／401。cmd 套件的 `TestDashboardHost_BrowserURL` 拿到 `[::1]`，預期是 `127.0.0.1`。修正後完成檢查、`go test -race ./...`、build、vet、gofmt 全綠。
