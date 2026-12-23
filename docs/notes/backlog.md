# 待處理與提案

多數是使用者說先不做的，**沒開口就不要動手**。這裡留的是查過的資料，要做時接著用。

- WiFi 麥克風（使用者 2026-11-11 說先不做）：可行做法是使用者自己裝 VB-CABLE，螢幕經 WiFi 送 16 kHz 單聲道 PCM（約 32 KB/s），AIMonitor 播進「CABLE Input」、
  Windows 用「CABLE Output」當麥克風。自己寫虛擬麥克風驅動要 EV 憑證 + 微軟簽章，不實際；S3 沒有傳統藍牙，不能當藍牙耳麥。
  要處理：螢幕不知道有沒有程式在錄音（一直送、光暈只看音量）、插回 USB 時預設麥克風要切回 AIMonitor Mic
- Fable 用量（使用者 2026-11-11 說先不加）：Claude 用量回應的 `limits` 陣列裡 `kind: "weekly_scoped"`、`scope.model.display_name: "Fable"` 那一項（`percent`、`resets_at`）；
  `weekly_scoped_shares` 是它占每週額度的比例（allowance 50%、used）。`seven_day_opus` / `seven_day_sonnet` 是 null。
  要加的話：parseClaudeUsage 多讀這一項，額度曲線多一條線、狀態分頁 Claude 額度卡片多一行
- Claude Duet 額度（使用者 2026-12-11 說先暫停）：同一份用量回應的 `maple_sundial`（`used_dollars`、`limit_dollars`、`utilization`、`resets_at`、`ends_at`），
  優惠到 2027-01-08；打算放設定視窗 Claude 卡片「本週」下面一條細長條，螢幕不加
- ChatGPT App 的 Dot（側邊欄「dot」，會用雲端瀏覽器幫你做事的代理；使用者 2026-12-15 說先不做）：現在偵測不到——沒有「停止」鈕、不寫 `~/.codex/sessions` 紀錄、
  側邊欄那列只有「dot N 則未讀訊息」沒有「處理中」。開著 Dot 畫面時讀得到：標題下的 StatusBar（Image「正在使用瀏覽器」+ 目前在做的事）、訊息列表底下 StatusBar class `typing-indicator`、
  瀏覽器卡片的「處理中」。還沒查：切到別的對話時側邊欄有沒有在跑的標記、Dot 跳選項問你時（例如「永久刪除這 2,490 封」）的畫面
- Cursor Agent 支援：Cursor 有 `~/.cursor/hooks.json`（beforeSubmitPrompt / stop），但沒有「等待允許」事件
- 其他提案：額度跨過門檻當下主動提醒（現在只有到門檻變紅、重置前 5 分鐘 / 重置時的提醒 reminder.go；使用者 2026-11 說先不做）、夜間自動調暗、生成太久提醒
