# CARD：GUI 首頁貼網址或 curl 就能跑（卡 G2a）

- 分支：`feat/dashboard-g2a`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/dashboard-g2a`）
- 基準：`main` @ 074523f（G1 已合併，尚未發版）
- 規模：一般（含資安面：GUI 開始收 header／body 憑證、寫入型請求守門）
- 狀態：第 5 段第 1 輪修正完成（2026-11-30，a71a829；H1、M1–M3、L1、L2、L4 已修，L3、L5、L6 記錄不修），待第 4 段複審；驗收 1 的瀏覽器實測仍待主對話做

## 規格

### Context

G1 讓 GUI 能安全地收憑證之後，G2 要讓人「貼上就能跑」。盤點後發現：

| # | 現況 | 位置 |
|---|---|---|
| 1 | 首頁要先選 5 種模式之一；快速測試表單只有網址＋GET/POST/PUT/DELETE，沒有 header、body，貼帶登入的 curl 跑不了 | `dashboard.html:1773-1883`、`controller.go:26-35` |
| 2 | GUI 的 discover 一律 GET、無 header／body | `dashcontrol_discover.go:18-60` |
| 3 | GUI 的 `Start` 沒有寫入守門，可以直接對 POST/DELETE 壓測；CLI 只有 discover 路徑有 `--allow-write` | `dashcontrol.go:131`、`discover.go:291` |
| 4 | `/api/run` 不限 body 大小，所有錯誤一律 409 | `server.go:205-220` |
| 5 | `dashRunTargetKey` 不帶 header／body，加了 header 後，不同帳號的測試會被當成同一目標比較 | `dashcontrol.go:325-338` |

使用者決定（2026-11-30）：G2 拆兩張。G2a＝單一輸入框＋curl 解析＋header／body＋寫入確認；G2b＝結構化預檢面板＋結果頁「調整參數再跑」。輸入後同時給「快速測試」和「探測容量上限」兩顆按鈕。寫入型請求要勾選確認才開跑，沒勾不送任何請求，後端也強制檢查。

### 目標

1. **首頁單一輸入框：** 首頁最上方一個輸入框，可以貼網址或整段 curl，按「解析」後顯示解析結果：方法、遮罩過的網址、header 名稱（值顯示 `***`）、body 位元組數、解析警告。原本 5 個入口保留在下方「其他方式」。
2. **可編輯 header／body：** 解析結果可以展開編輯 header（每行 `Name: value`）和 body；直接貼網址時也能手動補。
3. **兩顆按鈕：** 「快速測試」帶到快速測試設定頁（方法、網址、header、body 已帶入，只需填 VU／RPS、時間）；「探測容量上限」帶到 discover 設定頁（同樣帶入）。快速測試和 discover 都要能送出方法、header、body。
4. **寫入守門（前後端都擋）：**
   - 判定為寫入：方法不是 GET／HEAD／OPTIONS，或 header 含方法覆寫（沿用 CLI 的 `isSafeMethod`、`curlparse.HasMethodOverride`）。
   - 前端：寫入時顯示警告和勾選框「我了解這會對目標送出大量寫入請求，可能改動資料」，沒勾時兩顆開跑按鈕不能按。
   - 後端：`/api/run`、`/api/discover` 收到寫入型請求但 `allow_write` 不是 true → 400，不送出任何請求。
   - guided（帶我設定）也要守門：以實際要送的方法判定（沒填方法時 checkout-like 預設 POST），前端精靈同樣顯示勾選框，後端同樣擋。（2026-11-30 第 4 段審查 H1 後補）
5. **歷史比較區分 header／body：** 快速測試與 discover 的目標判斷帶入真實的方法、header、body 指紋（沿用 `runTargetKey`／`discoverTargetKey`），和 CLI 互通。
6. **不外洩：** header 值、body 內容不出現在 `/ws` 廣播、`/api/status`、紀錄檔、伺服器 log；網址照舊遮罩。
7. **輸入邊界：** `/api/parse-target`、`/api/run`、`/api/discover` 的 request body 上限 1 MiB；無法解析的輸入回 400 並附中文說明；寫入守門與驗證錯誤回 400（不再一律 409，「已在執行中」維持 409）。

### 非目標

- 結構化預檢面板、結果頁「調整參數再跑」（G2b）。
- 不移除原本 5 個入口；guided 只補寫入守門，其他不動；不改情境／產生器流程。
- 不做 HAR 匯入或多步驟請求；一次只處理一個請求。
- 不調整 VU 爬升曲線和 CLI 不一致的既有差異（另開卡）。

### 驗收情境（給定／當／則／對應測試）

1. **貼網址：** 給定首頁 → 當貼上 `http://127.0.0.1:PORT/api` 按解析 → 則顯示 GET 與網址，按「快速測試」進設定頁且網址已帶入，跑完有結果。（UI 字串測試＋瀏覽器實測）
2. **貼 curl：** 給定 `curl -H 'Authorization: Bearer SECRET' -d '{"a":1}' URL` → 當解析 → 則顯示 POST、header 名稱 `Authorization: ***`、body 位元組數，畫面上沒有 `SECRET`。（`/api/parse-target` 測試＋UI 測試）
3. **寫入要勾選：** 給定解析結果是 POST → 則兩顆開跑按鈕在勾選前不能按；勾選後快速測試開跑，目標伺服器收到的請求帶有該 header 和 body。（UI 測試＋controller 用 httptest 目標驗證）
4. **後端強制：** 當直接 POST `/api/run`（method=POST）或 `/api/discover`（method=DELETE）而沒帶 `allow_write` → 400，目標伺服器收到 0 個請求；GET 但 header 帶 `X-HTTP-Method-Override: DELETE` 也一樣被擋；guided 方法為 DELETE、或 checkout-like 預設 POST 而沒帶 `allow_write` 也一樣 400、目標收到 0 個請求，帶了才開跑。（負向＋正向測試）
5. **discover 帶 header／body：** 當用 discover 跑帶 header 的 GET → 目標伺服器收到的請求都帶該 header。（controller 測試）
6. **比較區分帳號：** 給定同網址、不同 `Authorization` 各跑一次 → 第二次不和第一次比較；相同 header 再跑 → 自動比較。（history 測試）
7. **不外洩：** 帶 `Authorization: Bearer SECRET` 和 body `PWD123` 跑完 → `/ws` 訊息、`/api/status`、`.ramplio/runs/*.json` 都不含 `SECRET`、`PWD123`。（測試）
8. **輸入邊界：** 送不是網址也不是 curl 的字串 → 400 中文訊息；送超過 1 MiB → 413 或 400；已在執行中再開跑 → 仍 409。（server 測試）

### 技術檢查點

- `internal/dashboard` 不可 import engine（td-2）；curl 解析與寫入判定放在 controller（`cmd/ramplio`），透過 Controller 介面新增的 `ParseTarget` 取得。
- `/api/parse-target` 走 G1 的 Host 白名單、同源守門與 `requireToken`。
- `/api/parse-target` 回傳原始 header 值給前端供編輯（瀏覽器本來就持有這些值，且端點受同源＋token 保護）；顯示一律遮罩。
- 驗證錯誤用 dashboard 套件內的哨兵錯誤（例如 `ErrInvalidRequest`），handler 以 `errors.Is` 對應 400。

### 資安檢查點

- 越權被拒的負向測試：驗收 4（寫入守門）、驗收 8（超大 body）；`/api/parse-target` 跨站 Origin → 403、設 token 時沒帶 → 401。
- 個資遮罩：驗收 7。
- 稽核紀錄、相依、機密設定：無。

### 實作計畫（檔案）

- `internal/dashboard/controller.go`：`RunRequest`、`DiscoverRequest` 加 `Method`（discover）、`Headers`、`Body`、`AllowWrite`；Controller 介面加 `ParseTarget(input string) (TargetPreview, error)`；`TargetPreview` 型別；`ErrInvalidRequest`。
- `internal/dashboard/server.go`：新增 `POST /api/parse-target`；三個端點加 `http.MaxBytesReader` 1 MiB；錯誤對應 400／409。
- `cmd/ramplio/dashcontrol_target.go`（新）：`ParseTarget`（網址或 curl，重用 `curlparse.Parse`／`targetFromCurl`）、`checkWriteAllowed`（重用 `isSafeMethod`、`curlparse.HasMethodOverride`）。
- `cmd/ramplio/dashcontrol.go`：`Start` 兩個分支帶入 header／body、寫入守門、`dashRunTargetKey` 帶 header／body。
- `cmd/ramplio/dashcontrol_discover.go`：方法、header、body、寫入守門、`discoverTargetKey` 帶入。
- `internal/dashboard/templates/dashboard.html`：首頁輸入框、解析結果卡、header／body 編輯、寫入勾選、兩顆按鈕帶入設定頁；快速測試方法選單補 PATCH、HEAD。
- 測試：`internal/dashboard/server_test.go`、`internal/dashboard/dashboard_ui_test.go`、`cmd/ramplio/dashcontrol_target_test.go`（新）、`cmd/ramplio/dashcontrol_history_test.go`。
- `CHANGELOG.md` [Unreleased]、`docs/getting-started.md` dashboard 段落。

### 完成檢查

`go test ./internal/dashboard/... ./cmd/ramplio/... -run 'ParseTarget|WriteGuard|DashboardHeaders|HomeInput|RequestLimit'` 先紅後綠；接著 `go test -race ./...`、`go build ./...`、`go vet ./...`、`gofmt -l .`；golangci-lint 待 CI 確認。

## Decisions

- 2026-11-30（使用者）G2 拆 G2a／G2b；輸入後給兩顆按鈕；寫入型要勾選確認才開跑，沒勾不送任何請求（比 CLI 先送一次預檢更保守）。
- 2026-11-30（第 2 段）計畫外多改 `internal/engine/bench_test.go`：它的 `benchController` 是 `dashboard.Controller` 的測試替身，介面加 `ParseTarget` 後不補一個空方法就編譯不過（`go test ./...` 會 build failed）。只加一行回傳零值的方法，不動 bench 邏輯。

- 2026-11-30（第 2 段）server 端新測試放在新檔 `internal/dashboard/server_target_test.go`，不塞進已近 900 行的 `server_test.go`；`server_test.go` 只擴充 mockController（記下 `ParseTarget`／`StartDiscover` 的輸入、可注入錯誤）並把 `/api/parse-target` 加進跨站守門的路由清單——都是加嚴，沒有改任何既有斷言。
- 2026-11-30（第 2 段）沒有改任何既有測試的預期。驗證錯誤改回 400 靠的是哨兵錯誤 `dashboard.ErrInvalidRequest`（訊息「輸入有誤」）：`validateRunRequest`、discover 參數錯、寫入守門都包住它；「已在執行中」是一般錯誤，既有的 `TestServer_RunAPI_RejectsIfAlreadyRunning`（409）原封不動通過。
- 2026-11-30（第 2 段）方法空白但有 body 時視為 POST（`resolveDashMethod`，與 CLI `discover --body` 相同）。寫入守門、實際送出的請求、歷史 key 都用這個正規化後的值，避免「方法空白 + body」繞過守門。
- 2026-11-30（第 2 段）curl 有無法重現的部分（`Uncertain`）時，前端比照寫入要求勾選；後端拿不到這個資訊（`RunRequest` 只有方法／header／body），所以後端只照規格的兩條規則擋。和 CLI 的 fail-closed 方向一致。
- 2026-11-30（第 2 段）header 原值只在使用者按「編輯」展開時才進 DOM（`v-if`），預覽一律 `Name: ***`；設定頁也只顯示帶入的 header 名稱。從「其他方式」直接點快速測試／探測時會清掉上次帶入的 header／body（`pickMode`），免得不知情地帶著憑證跑。
- 2026-11-30（第 2 段）新 UI 測試的 `body_bytes` 標記在 GREEN 前改成 `byteLength(target.body)`：位元組數改成依目前內容即時算，編輯 body 後才會對。這是本段新寫、尚未 commit 的測試，不是改既有預期。
- 2026-11-30（第 2 段）歷史 key 相容：沒有 header／body 時，新 key（`Headers: nil, Body: ""`）的指紋與舊 key（`parseHeaders(nil)`）相同，既有紀錄照樣能比；既有的 CLI 互通測試不改照過。
- 2026-11-30（使用者）第 4 段審查 H1（guided 繞過寫入守門）在本卡修，並調整規格（目標 4、驗收 4、非目標）。理由：CHANGELOG 寫了「後端也強制檢查」，guided 沒擋這句話就不成立。
- 2026-11-30（使用者）情境（YAML）模式不經寫入守門：情境檔是使用者自己載入的，和 CLI 的 `run --scenario` 一致（CLI 也只在 discover 路徑有 `--allow-write`）。
- 2026-11-30（第 5 段第 1 輪）M1 沒用 `httpguts`：go.mod 沒有 `golang.org/x/net`，依指示不新增相依，改在 `dashcontrol_target.go` 手寫 `validateHeaders`，規則照 httpguts（名稱是 RFC 9110 tchar；值不得有 0x00–0x1F、0x7F，水平 tab 例外，允許 obs-text）。名稱先排序再檢查，重複時的訊息才穩定。guided 的 `GuidedProfile` 沒有 header 欄位，所以 guided 不做 header 驗證。
- 2026-11-30（第 5 段第 1 輪）guided 的方法改成先 `TrimSpace` 再轉大寫，守門與實際送出都用這個值（原本 `" post "` 會原樣送出不合法的方法）。guided 的 `url is required` 也改包 `ErrInvalidRequest`（回 400），和快速測試一致。
- 2026-11-30（第 5 段第 1 輪）M3 的 watcher 和首頁帶入會衝突：`launchFromHome` 一改網址或方法，watcher 就會在下一次 flush 把剛帶入的確認清成 false。所以先帶入其他欄位，`await nextTick()` 等 watcher 跑完，再寫入 `allowWrite`。guided 精靈也加了同樣的 watcher（網址、方法、情境種類），因為 H1 新增的勾選框要遵守同一條「確認只對當下目標有效」的規則；`loadRetry` 帶入建議參數後也要重新勾。
- 2026-11-30（第 5 段第 1 輪）M2 新增的前端清除斷言（`pickMode`、編輯區外不出現 header 原值）與後端方法正規化表格，在 RED 時就是綠的：行為在第 2 段已經做了，這輪是補覆蓋的迴歸測試，不是新行為。
- 2026-11-30（審查建議不處理）L3：查詢參數 `?_method=` 或 form body 的 `_method` 不在寫入判定範圍，和 CLI 一致；docs 已補一句說明，請使用者自行確認這類目標。
- 2026-11-30（審查建議不處理）L5：錯誤訊息會回顯使用者送來的方法字串。回應是 `text/plain`，前端用 `{{ }}` 文字插值顯示，不構成 XSS。
- 2026-11-30（審查建議不處理）L6：header 指紋用 SHA-256，沿用 CLI 既有的 `history.RequestFingerprint`，兩邊的紀錄才能互通。

## History

- 2026-11-30 第 1 段：依 Explore 盤點與使用者三題決定寫成規格，等使用者確認。
- 2026-11-30 第 2 段（c64bd29）：先加型別與 `ParseTarget` stub，寫驗收 1–8 的測試。RED：完成檢查 28 個測試失敗，原因都符合預期——`/api/parse-target` 不存在（回 200 首頁）、錯誤一律 409、沒有 body 上限（202）、stub 回 not implemented、寫入沒被擋、header／body 沒送到目標、前端缺輸入框與 payload 欄位。`TestDashboardHeaders_NoLeak` 起初因為根本沒送 header 而誤綠，補上「目標確實收到 SECRET／PWD123」的斷言後才是有意義的紅。GREEN：實作 server（parse-target、`MaxBytesReader` 1 MiB、400／409 對應）、controller（`dashcontrol_target.go` 解析與寫入守門、Start／discover 帶 header／body 與指紋 key）、前端（首頁輸入框、預覽、編輯、寫入勾選、兩顆按鈕、設定頁帶入與勾選）。中途一次測試自身問題：VU 模式 30s 的爬升段 10 秒才起第一個 VU，子測試改 3s。
- 2026-11-30 第 3 段：完成檢查 55 個 PASS、exit 0；`go test -race ./...` 16 個套件全 ok；`go build ./...`、`go vet ./...` 通過；`gofmt -l .` 無輸出；內嵌 JS `node --check` 通過。golangci-lint 本機沒裝，待 CI 確認（已手動避開 shadow：`ParseTarget` 內的 `err` 改名 `urlErr`）。實機冒煙（假 `open`、port 18632、本機目標）：解析 curl 回 POST／原值 header／7 bytes；亂輸入 400 中文訊息；POST 沒 allow_write 400 且目標 0 次；勾選後目標收到 `Authorization: Bearer SECRET` 與 body；執行中再開跑 409；`/api/status`、伺服器 log、`.ramplio/runs/*.json` 搜 SECRET／PWD123 皆 0 筆。尚未做：瀏覽器端實際點擊（驗收 1 的「瀏覽器實測」）。
- 2026-11-30 第 5 段第 1 輪（a71a829）：先改規格（guided 補寫入守門），再照 TDD 修 H1、M1–M3、L1、L2、L4。RED：6 個測試、23 個子測試因預期原因失敗——guided 的 DELETE、checkout-like 預設 POST、`" post "` 沒被擋；header 含 CR/LF/NUL、空名稱、名稱含空白／冒號／中文、`x-a` 與 `X-A` 並存都沒被擋；ftp、無 scheme、file、`http://` 網址沒被擋；前端缺 guided 勾選框、watcher、解析後清空輸入框。M2 的清除與正規化斷言在 RED 時就綠（行為已存在，屬補覆蓋）。GREEN：`startGuided` 在取鎖前呼叫 `checkWriteAllowed`；新增 `validateHeaders`（手寫，沒有新增相依）；`validateRunRequest`、`StartDiscover` 套用 `checkHTTPURL`；前端 guided 勾選框與 `allow_write`、三組 watcher、`launchFromHome` 用 `nextTick` 才帶入確認、解析成功後清空輸入框；L1 註解移位；CHANGELOG 與 docs 補充。
- 2026-11-30 第 3 段（第 5 段第 1 輪後重跑）：完成檢查 43 個頂層測試 PASS、exit 0；`go test -race ./...` 16 個套件全 ok；`go build`、`go vet` 通過；`gofmt -l .` 無輸出；內嵌 JS `node --check` 通過。golangci-lint 待 CI 確認（新的 `if` 內錯誤變數已改名 `urlErr`，避開 shadow）。API 冒煙（假 `open`、port 18642）：guided checkout-like 與 DELETE 沒勾都回 400，目標 0 次；CRLF 值、重複名稱、ftp 網址都回 400，訊息不含值；guided 勾選後回 202。
