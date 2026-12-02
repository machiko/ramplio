# 發布指引

推送 `v*` tag 會觸發 `.github/workflows/release.yml`，由 GoReleaser 建置各平台 binary、發布 GitHub Release，並於正式版自動更新 `machiko/homebrew-tap`（預發布不推 tap）。介紹頁另由 `.github/workflows/pages.yml` 部署，見下方 B。

---

## A. Homebrew Tap（`machiko/homebrew-tap`）

已完成啟用配置：
- `machiko/homebrew-tap` 公開 repo 與 `HOMEBREW_TAP_GITHUB_TOKEN`（fine-grained PAT，僅授權 `machiko/homebrew-tap` 的 `Contents: Read and write`）已就緒。
- `.github/workflows/release.yml` 已收斂權限至 job 層級並鎖定全部 action 的 commit SHA。
- `.goreleaser.yaml` 的 `homebrew_casks` 已設為 `skip_upload: auto`（正式版更新 `Casks/ramplio.rb`，預發布略過）。

### 啟用後首次驗證
- [ ] 下一次正式版發布後，確認 `machiko/homebrew-tap` 出現 `Casks/ramplio.rb` commit。
- [ ] 本機實測 `brew install machiko/tap/ramplio && ramplio --version`。
- [ ] 實測可用後，將介紹頁 `site/index.html` 與 `site/app.js` 裡的 `install.brew.tab`（拿掉「即將推出」）與 `install.brew.note` 改回正式說明。

### 維護提醒
- PAT 到期前要換新的 `HOMEBREW_TAP_GITHUB_TOKEN` secret，否則發布時 `goreleaser` job 會在推 tap 那一步失敗；換好 secret 後到 Actions 頁面 re-run。
- 升級 `release.yml` 的 action 時，請一併更新 commit SHA 與旁邊的版號註解。

---

## B. 介紹頁（GitHub Pages）

`site/` 由 `.github/workflows/pages.yml` 部署，不跟版本發布綁在一起：push 到 `main` 且改到 `site/**` 時自動部署，也可以在 Actions 頁面手動觸發（workflow_dispatch）。

- [ ] **啟用 Pages（只做一次）**：repo 的 **Settings → Pages → Build and deployment → Source** 選 **GitHub Actions**。沒設定時 `deploy-pages` 那一步會失敗。
- [ ] **安裝指令對得上**：介紹頁預設顯示「直接下載」分頁，連到 GitHub Releases，任何已發布的版本都能立刻下載；Go Install 分頁不依賴發布。Homebrew 分頁標示「即將推出」，完成上方 A 段後再改回正式說明。
- [ ] **部署後檢查**：打開 <https://machiko.github.io/ramplio/>，確認頁面正常、切換語言有效；DevTools 的 Console 沒有 CSP 錯誤，Network 只有同源請求。

`pages.yml` 不跑測試，介紹頁的守門測試（`internal/webassets/site_guard_test.go`）由 `test.yml` 負責。`site/` 的改動請走 PR，等測試通過再合併，不要直接 push 到 `main`。

壞掉時回滾：revert 改壞 `site/` 的 commit 並合併回 `main`，會自動重新部署；或在 Actions 頁面對上一次成功的 Pages 執行按「Re-run all jobs」。
