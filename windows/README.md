# 電腦端程式（Go，Windows、WebView2）

給改程式的人和 AI 看的檔案說明。實作細節與踩過的坑在 [docs/notes/](../docs/notes/)。

`*_windows.go` 只在 Windows 編得到；GitHub Actions（Linux）只測其他檔案，新的可測邏輯放在沒有 build tag 的檔案。`*_test.go` 是對應檔案的測試。

| 檔案 | 做什麼 |
|---|---|
| `main_windows.go` | 進入點、設定、序列埠連線（每個埠一條，runScreen）、指令（onCmd）、狀態 JSON（uiStatusJSON） |
| `state.go` | 偵測結果 → 送給螢幕的 Frame（可跨平台測試） |
| `scan.go` | 畫面偵測的規則：桌面 App（Claude / ChatGPT / Gemini）與 Claude for Sheets 的「停止」「允許」按鈕、側邊欄的背景對話 |
| `scan_gpt.go` | ChatGPT App 一個視窗的規則：用側邊欄每一列的編號認對話 |
| `scan_gpt_wins.go` | ChatGPT App 開好幾個視窗：每個視窗各跑一份，同一個對話只留一個燈 |
| `scan_windows.go`、`uia_windows.go` | 偵測程式（`AIMonitor.exe -scan`，另一個行程）：每秒用 UI Automation 讀一次畫面 |
| `monmem*.go` | 偵測程式記憶體太多就重開 |
| `ext.go` / `ext_windows.go` | 網頁版：收「AIMonitor 網頁偵測」擴充功能送來的分頁狀態（127.0.0.1:47322/ext） |
| `extension/` | 那個擴充功能（MV3，embed 進 exe，啟動時解開到 %LOCALAPPDATA%\AIMonitor\extension 讓使用者載入） |
| `providers.js` / `providers_windows.go` | ChatGPT（wham/usage）與 Gemini（gemini.google.com/usage）用量 |
| `ui.js` | 設定視窗（注入到 claude.ai 頁面上畫出來，因為要用 claude.ai 的登入 cookie 讀 Claude 用量） |
| `claudecode*.go` | Claude Code hooks（http hook → 127.0.0.1:47322/cc） |
| `claudechat*.go` | Claude App 一般聊天的伺服器狀態（ui.js `__aimonConv` 讀 claude.ai 對話列表 → 併進偵測結果，見 docs/notes/claude-detect.md） |
| `anim.go` / `anim_windows.go` | 自訂動畫：動畫庫（%LOCALAPPDATA%\AIMonitor\anims，<id>.raw + <id>.json）、ffmpeg 轉檔、選檔視窗、傳給螢幕（serveScreen 裡的 animMaybeUpload） |
| `wifi.go` / `wifiscreen_windows.go` | 螢幕的 WiFi：設定指令（wscan / wifi / wforget）、沒插 USB 時用 TCP 連到螢幕（跟 USB 共用 serveScreen） |
| `codex.go` | Codex 對話紀錄（~/.codex/sessions 的 rollout-*.jsonl）→ cx:<id> 項目，跟 ChatGPT App 畫面項目配對去重 |
| `orca.go` / `orca_windows.go` | Orca（不是每個人都用）：問它你正在看哪個工作區、裡面的 Google CLI（Antigravity / Gemini CLI）狀態 |
| `refresh.go` / `refresh_windows.go` | 設定視窗「重新整理」：馬上重讀每一份額度、重送畫面，並回報讀到了沒 |
| `agy.go` / `agy_windows.go` | Antigravity CLI 的額度（`agy usage --json`；跟 Gemini 網頁是兩份，`Item.quota` 決定主畫面看哪份） |
| `stall.go` | 偵測程式太久沒輸出就重開 |
| `portrescue.go` | 哪些序列埠不碰、卡住時要不要自動重置（可跨平台測試） |
| `fileutil.go` | `writeFileAtomic`（先寫暫存檔再改名），settings.json / stats.json 用 |
| `reminder.go` / `notify_windows.go` | 額度重置提醒 + Windows Toast |
| `quotahist.go` | 額度歷史（quotahist.json，7 天；數字變了才記、沒變每 10 分鐘一點），統計分頁的額度曲線（`aimonQuotaHist`，只在那頁開著時每分鐘讀一次） |
| `stats.go` | 今日統計（stats.json，保留 7 天）；`Week()` 回傳複製的 map（設定視窗解鎖後才編 JSON，共用會並行讀寫、整個程式當掉） |
| `tray_windows.go` | 系統匣圖示 |
| `appupdate.go` / `appupdate_windows.go` | 電腦端新版檢查（GitHub releases/latest）與一鍵更新（下載 + SHA256 驗證；可跨平台的部分有 go test） |
| `flasher.go` / `fwupdate_windows.go` | 一鍵更新韌體（ESP32 ROM 燒錄協定，只寫 0x10000 的 app；先確認晶片跟韌體相符；S3 寫完再清 otadata） |
| `fwtarget.go` | 韌體更新 / 失敗後重試要燒哪一塊螢幕（可跨平台測試） |
| `fwgate.go` | 燒錄、程式更新、結束程式的互斥，更新中的埠保留（可跨平台測試） |
| `ota.go` | 經 WiFi 更新 AMOLED 的韌體（協定在 docs/notes/wifi-ota.md；螢幕端 wifi.h `wifiOta`） |
| `fw/aimon-<hw>.bin` / `fw/version.txt` | 內建到 exe 的兩種韌體（c3 / s3a175，build.ps1 會自動更新） |
| `chatgpt.go` | ChatGPT 用量回應的解析（可跨平台測試）；背景網頁在 `providers.js` |
| `applog.go` | 讀 Claude App 自己的紀錄檔，補上不經過 Claude Code 的權限詢問 |
| `appbox.go` | 讀 Claude App 的對話檔：Code 對話做完後 App 說在等你回答，就亮黃燈 |
| `openshare_*.go` | 唯讀開別的程式正在用的檔案，不擋對方改名、刪除 |
| `quotastore.go` | 額度存檔（quota.json）：重開後先顯示最後讀到的值 |
| `screenset.go` | 每塊螢幕自己的設定（方向、亮度、外接 LED、自動轉向），用晶片 MAC 當 key |
| `devinfo.go` | 檢查螢幕 hello 回報的格式 |
| `serial_windows.go` | USB 序列埠：從登錄檔找螢幕、開關、收送 |
| `winres/`、`rsrc_windows_amd64.syso` | 程式圖示（`.syso` 由 `winres/` 產生，編譯時自動連結進 exe，不能刪） |
