# 發布指引

推送 `v*` tag 會觸發 `.github/workflows/release.yml`，由 GoReleaser 建置各平台 binary 並發布 GitHub Release（Homebrew tap 目前停用，見下方 A）。介紹頁另由 `.github/workflows/pages.yml` 部署，見下方 B。

---

## A. Homebrew Tap 啟用前檢查清單（Card 0C 準備）

`.goreleaser.yaml` 的 `homebrew_casks` 已寫好，但 `skip_upload: true` 暫時停用。依序完成以下 3 步後才改成 `auto`。

**前置建議**：`release.yml` 的 `goreleaser` job 目前仍以版號 tag 引用 action（`checkout@v4`、`setup-go@v5`、`goreleaser-action@v6`），且權限給在 workflow 層級。啟用 tap 後這個 job 會拿到跨 repo 的 PAT，建議先把 action 改成 commit SHA 鎖定、權限收斂到 job 層級，再做第 2 步。

- [ ] **1. 建 tap repo**：在 GitHub 建立公開 repo `machiko/homebrew-tap`（名稱必須以 `homebrew-` 開頭，`brew install machiko/tap/ramplio` 才找得到）。放一個 README 即可，`Casks/` 目錄由 GoReleaser 自動建立。
- [ ] **2. 建 token 並存成 secret**：建立 fine-grained PAT，**只**授權 `machiko/homebrew-tap`，權限只開 `Contents: Read and write`，設定到期日。存到 `machiko/ramplio` 的 Actions secret，名稱為 `HOMEBREW_TAP_GITHUB_TOKEN`。不要用 classic PAT，它會拿到你所有 repo 的寫入權。
- [ ] **3. 啟用並驗證**：
  1. 把 `.goreleaser.yaml` 的 `skip_upload: true` 改成 `skip_upload: auto`（預發布不推 tap，正式版才推），開分支走 PR。
  2. 本機先跑 `go run github.com/goreleaser/goreleaser/v2@latest check`。
  3. 下一次正式版發布後確認 tap repo 多了 `Casks/ramplio.rb` 的 commit，再執行 `brew install machiko/tap/ramplio && ramplio --version`。
  4. 把介紹頁的 Homebrew 分頁改回正式說明：`site/app.js` 與 `site/index.html` 裡的 `install.brew.tab`（拿掉「即將推出」）與 `install.brew.note`。

PAT 到期前要換新的 secret，否則發布時 `goreleaser` job 會在推 tap 那一步失敗；換好 secret 後到 Actions 頁面 re-run。

---

## B. 介紹頁（GitHub Pages）

`site/` 由 `.github/workflows/pages.yml` 部署，不跟版本發布綁在一起：push 到 `main` 且改到 `site/**` 時自動部署，也可以在 Actions 頁面手動觸發（workflow_dispatch）。

- [ ] **啟用 Pages（只做一次）**：repo 的 **Settings → Pages → Build and deployment → Source** 選 **GitHub Actions**。沒設定時 `deploy-pages` 那一步會失敗。
- [ ] **安裝指令對得上**：介紹頁預設顯示「直接下載」分頁，連到 GitHub Releases，任何已發布的版本都能立刻下載；Go Install 分頁不依賴發布。Homebrew 分頁標示「即將推出」，完成上方 A 段後再改回正式說明。
- [ ] **部署後檢查**：打開 <https://machiko.github.io/ramplio/>，確認頁面正常、切換語言有效；DevTools 的 Console 沒有 CSP 錯誤，Network 只有同源請求。

`pages.yml` 不跑測試，介紹頁的守門測試（`internal/webassets/site_guard_test.go`）由 `test.yml` 負責。`site/` 的改動請走 PR，等測試通過再合併，不要直接 push 到 `main`。

壞掉時回滾：revert 改壞 `site/` 的 commit 並合併回 `main`，會自動重新部署；或在 Actions 頁面對上一次成功的 Pages 執行按「Re-run all jobs」。
