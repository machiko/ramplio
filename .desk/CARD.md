# CARD：收掉 run --url／--rps 的網址與 sink DSN 外洩

- 分支：`fix/mask-run-url`（worktree：`/Users/reyes/Workspace/ramplio-worktrees/mask-run-url`）
- 基準：`main` @ cd1a495
- 規模：一般
- 狀態：第 2、3 段完成（2026-11-29），待第 4 段獨立審查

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
- 2026-11-29 已知限制（不在本卡範圍，另開卡）：`reporter.ParseSink` 的錯誤訊息本身可能帶原始 DSN（例如未知 scheme 的 `unknown sink scheme in %q`），本卡只遮 run.go 印的 DSN，不改 reporter 套件（非目標）。
- 2026-11-29 驗收情境 1–3 的 `pw` 斷言改檢查 `:pw@`：單獨的 `pw` 兩個字元可能出現在無關字串，`:pw@` 才代表帳密外洩。

## History

- 2026-11-29 開卡，規格經使用者確認。
- 2026-11-29 第 2 段：新增 `run_mask_test.go`（情境 1–4 共 5 個測試），修前跑 `go test ./cmd/ramplio/... -run 'Masks'` 5 個全紅，原因皆為輸出含 `user:pw@…?token=SECRET`（JUnit testcase name、CSV scenario 欄、兩種 Running 行、`warning: sink "influxdb://127.0.0.1:1/b?token=SECRET" write: …`）。實作後同指令全綠（含既有 7 個 Masks 測試）。
- 2026-11-29 第 3 段：`go test -race ./...` 16 個套件全 ok；`go build ./...` ok；`go vet ./...` ok；`gofmt -l .` 無輸出；`golangci-lint` 本機未安裝，待 CI 確認。情境 5（baseline／history 不變）由既有 `TestRunSaveBaselineMasksURL`、`TestHistoryMasksURL` 照綠證明。
- 2026-11-29 commit：c37f69c（fix：run.go＋測試）、40c37b6（docs：CHANGELOG）。
