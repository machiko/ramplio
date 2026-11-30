# CARD：收掉 run --url／--rps 的網址與 sink DSN 外洩

- 分支：`fix/mask-run-url`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/mask-run-url`）
- 基準：`main` @ cd1a495
- 規模：一般
- 狀態：第 6 段 CI 全綠，待使用者合併（2026-11-29）

## 規格

### Context

卡 1／2a 審查時記下的另開卡項目。卡 2a 已讓 baseline 與 history 用 `maskURLForDisplay`，但 `run --url`／`--rps` 還有 5 處印出原文：

1. `cmd/ramplio/run.go:180`：`scenarioName = url`，傳給 `saveResults` → JUnit `--output` 的 testsuite 名稱。
2. 同一個 `scenarioName` 傳給 `--sink`（`sink.Write`／`WriteDetailed`）→ CSV／InfluxDB／Loki／OTel。
3. `run.go:707`：`Running %d VUs for %s → %s %s`（runURL）。
4. `run.go:740`：`Running rate mode: … → %s %s`（runRPS）。
5. `run.go:191/201/205`：`warning: sink %q …` 印出整段 DSN（例如 `influxdb://host/bucket?token=T`）。

### 目標

- 上述 5 處都不出現網址的 userinfo、敏感 query 值、fragment；非敏感 query（例如 `page=2`）保留。
- `scenarioName` 的 URL 後備值直接改成遮罩後的網址；`savedName` 因此與 `scenarioName` 相同，移除這個分流（行為不變：baseline／history 仍是遮罩網址）。
- sink 警告的 DSN 遮罩：網址型 DSN（含 `://`）用 `maskURLForDisplay`；非網址型（`csv:<路徑>`）照原樣（路徑不是秘密）。先確認 `maskURLForDisplay` 對 `influxdb://…`、`loki://…`、`otel://…` 的行為，不足再處理。

### 非目標

- 不擴充遮罩關鍵字（pwd／bearer／otp／pin）：會改變 history 同目標判定，`pin` 會誤傷 `shipping` 等字。
- 不改 `run --scenario` 的名稱來源（取自檔名）。
- 不改 sink 本身寫出的連線行為；不改 reporter 套件。

### 驗收情境（給定／當／則／對應測試）

網址用 `http://user:pw@<httptest>/x?token=SECRET&page=2`。

1. `run --url … -d 短 --output out.xml` → XML 不含 `SECRET`、`pw`，含 `page=2`。→ `TestRunURLMasksJUnitName`
2. `run --url … --sink csv:out.csv` → CSV 不含 `SECRET`、`pw`。→ `TestRunURLMasksSinkName`
3. `run --url` 與 `run --rps` 的 stdout（`Running …` 行）不含 `SECRET`、`pw`，含 `page=2`。→ `TestRunURLMasksRunningLine`、`TestRunRPSMasksRunningLine`
4. `--sink 'influxdb://127.0.0.1:1/b?token=SECRET'`（寫入必失敗）→ stderr 有 warning，且不含 `SECRET`。→ `TestRunSinkWarningMasksDSN`
5. baseline／history 行為不變（既有測試照綠）。

以上 1–4 是負向測試，修之前必須紅。

### 實作計畫（檔案）

- 修改 `cmd/ramplio/run.go`：5 處改用遮罩；移除 `savedName` 分流。
- 新增 `cmd/ramplio/run_mask_test.go`。
- 修改 `CHANGELOG.md`：[Unreleased]「修正」加一條（不動歷史區塊）。

先讀：`cmd/ramplio/preflight.go` 的 `maskURLForDisplay`；`run.go` 既有測試如何呼叫 run 指令（`runlive_test.go`、`baselinesave_test.go`）。

### 完成檢查

`go test ./cmd/ramplio/... -run 'Masks'`（修前紅、修後綠），接著 `go test -race ./...`、`go build ./...`、`go vet ./...`；golangci-lint 本機沒裝 → 待 CI 確認（注意 gocritic sloppyReassign 與 govet shadow，上一張卡被 CI 抓過兩輪）。

## Decisions

- 2026-11-29 不擴充遮罩關鍵字（使用者確認）。
- 2026-11-29 已確認 `maskURLForDisplay` 對 `influxdb://`、`loki://`、`otel://` 照網址解析，`token=` 等敏感參數遮成 `***`，不需另寫處理；新增小函式 `maskSinkDSN`（含 `://` 才遮，`csv:` 原樣），放在 `run.go`。
- 2026-11-29 `--output` 原本另算一份 `name`（與 `scenarioName` 相同邏輯），一併改用 `scenarioName`，屬計畫內的 run.go 改動。
- 2026-11-29 ~~已知限制：`reporter.ParseSink` 錯誤訊息帶原始 DSN，另開卡~~ → 第 5 段 MEDIUM-1 在 run.go 處理（見下），仍不改 reporter 套件。
- 2026-11-29 第 5 段 MEDIUM-1：非 CSV 的 `ParseSink` 失敗改印固定文字「無法辨識或格式錯誤的 sink，支援 csv:<路徑>、influxdb(s)://、loki(s)://、otel(s)://」加遮罩後的 DSN，不再印 `%v`。**與審查指示的差異**：`csv:` 的解析失敗仍印原始錯誤（只含檔案路徑與作業系統原因，例如 `no such file or directory`），路徑不是秘密，改成固定文字反而會把「目錄不存在」誤導成「格式錯誤」；以 `TestRunSinkCSVErrorKeepsReason` 守住。代價：influx 缺 bucket 之類的具體原因也一併被固定文字取代。
- 2026-11-29 第 5 段第 2 項：`maskSinkDSN` 改白名單，只有 `csv:` 前綴原樣，其餘一律 `maskURLForDisplay`。已實測 `maskURLForDisplay` 對 opaque URL（`influxdb:h?token=…` → `influxdb:h?token=***`）會遮 query、大寫 scheme 會轉小寫並遮罩、解析失敗回固定佔位字「（無法解析的網址）」，不需另外處理。
- 2026-11-29 第 5 段 MEDIUM-2：情境 4 加正向斷言 `token=***`。實作已遮罩，此斷言加上時即為綠（強化測試，不是修 bug）。
- 2026-11-29 第 5 段 LOW-2：CHANGELOG 補「`--url` 時 JUnit testsuite 與 sink 名稱改為遮罩後網址」的名稱變更提醒；LOW-3：`captureStderr` 改為只在一個 defer 裡還原與 Close。
- 2026-11-29 複審確認：MEDIUM-1 的 csv 偏離（`csv:` 解析失敗仍印原始錯誤）可接受。
- 2026-11-29 複審 LOW-A 接受：`captureStderr` 的 `copied` 改為容量 1 的 channel，`require` 失敗提早結束測試時讀取 goroutine 不會卡在送出。
- 2026-11-29 複審 LOW-B 不處理：`csv:` 路徑在警告中原樣印出，與修前行為一致，路徑不是秘密。
- 2026-11-29 驗收情境 1–3 的 `pw` 斷言改檢查 `:pw@`：單獨的 `pw` 兩個字元可能出現在無關字串，`:pw@` 才代表帳密外洩。

## History

- 2026-11-29 開卡，規格經使用者確認。
- 2026-11-29 第 2 段：新增 `run_mask_test.go`（情境 1–4 共 5 個測試），修前跑 `go test ./cmd/ramplio/... -run 'Masks'` 5 個全紅，原因皆為輸出含 `user:pw@…?token=SECRET`（JUnit testcase name、CSV scenario 欄、兩種 Running 行、`warning: sink "influxdb://127.0.0.1:1/b?token=SECRET" write: …`）。實作後同指令全綠（含既有 7 個 Masks 測試）。
- 2026-11-29 第 3 段：`go test -race ./...` 16 個套件全 ok；`go build ./...` ok；`go vet ./...` ok；`gofmt -l .` 無輸出；`golangci-lint` 本機未安裝，待 CI 確認 ✅（PR #5 CI lint pass）。情境 5（baseline／history 不變）由既有 `TestRunSaveBaselineMasksURL`、`TestHistoryMasksURL` 照綠證明。
- 2026-11-29 commit：c37f69c（fix：run.go＋測試）、40c37b6（docs：CHANGELOG）。
- 2026-11-29 第 4 段獨立審查：無 CRITICAL／HIGH；MEDIUM-1／2、LOW-2／3 與 maskSinkDSN 白名單進第 5 段。
- 2026-11-29 第 5 段第 1 輪：先加測試，跑出預期的紅——`TestRunSinkParseErrorMasksDSN` 兩案 stderr 含 `unknown sink scheme in "InfluxDB://127.0.0.1:1/b?token=SECRET"`／`"influxdb:h?token=SECRET"`；`TestMaskSinkDSNMasksAllButCSV` 對 `influxdb:h?token=SECRET` 原樣回傳。情境 4 的 `token=***` 斷言與 `TestRunSinkCSVErrorKeepsReason` 一開始就綠（前者是強化、後者守住 CSV 原因不被吞掉）。修正後完成檢查全綠；`go test -race ./...` 16 個套件全 ok（只有 cmd/ramplio 重跑，其餘 cached）；`go build ./...`、`go vet ./...` ok；`gofmt -l .` 無輸出；golangci-lint 待 CI 確認 ✅（PR #5 CI lint pass）。
- 2026-11-29 第 5 段 commit：288d812（fix：sink DSN 白名單與 ParseSink 錯誤）、717e17c（docs：CHANGELOG）。
- 2026-11-29 第 4 段複審：無 CRITICAL／HIGH；csv 偏離確認可接受；LOW-A 已修（`captureStderr` 改 buffered channel）、LOW-B 不處理。完成檢查重跑全綠。待使用者同意 push 與開 PR。
- 2026-11-29 第 6 段：PR #5 CI 全綠（lint pass 21s、test pass 2m41s），待 CI 確認項已打勾。待使用者合併。
