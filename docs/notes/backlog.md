# 待處理與提案

多數是決定先不做的，**沒決定要做就不要動手**。這裡留的是查過的資料，要做時接著用。

- WiFi 麥克風（先不做）：可行做法是使用者自己裝 VB-CABLE，螢幕經 WiFi 送 16 kHz 單聲道 PCM（約 32 KB/s），AIMonitor 播進「CABLE Input」、
  Windows 用「CABLE Output」當麥克風。自己寫虛擬麥克風驅動要 EV 憑證 + 微軟簽章，不實際；S3 沒有傳統藍牙，不能當藍牙耳麥。
  要處理：螢幕不知道有沒有程式在錄音（一直送、光暈只看音量）、插回 USB 時預設麥克風要切回 AIMonitor Mic
- Fable 用量（先不加）：Claude 用量回應的 `limits` 陣列裡 `kind: "weekly_scoped"`、`scope.model.display_name: "Fable"` 那一項（`percent`、`resets_at`）；
  `weekly_scoped_shares` 是它占每週額度的比例（allowance 50%、used）。`seven_day_opus` / `seven_day_sonnet` 是 null。
  要加的話：parseClaudeUsage 多讀這一項，額度曲線多一條線、狀態分頁 Claude 額度卡片多一行
- Claude Duet 額度（先暫停）：同一份用量回應的 `maple_sundial`（`used_dollars`、`limit_dollars`、`utilization`、`resets_at`、`ends_at`），
  優惠到 2027-01-08；打算放設定視窗 Claude 卡片「本週」下面一條細長條，螢幕不加
- ChatGPT App 的 Dot（側邊欄「dot」，會用雲端瀏覽器幫你做事的代理；先不做）：現在偵測不到——沒有「停止」鈕、不寫 `~/.codex/sessions` 紀錄、
  側邊欄那列只有「dot N 則未讀訊息」沒有「處理中」。開著 Dot 畫面時讀得到：標題下的 StatusBar（Image「正在使用瀏覽器」+ 目前在做的事）、訊息列表底下 StatusBar class `typing-indicator`、
  瀏覽器卡片的「處理中」。還沒查：切到別的對話時側邊欄有沒有在跑的標記、Dot 跳選項問你時（例如「永久刪除這 2,490 封」）的畫面
- Cursor Agent 支援：Cursor 有 `~/.cursor/hooks.json`（beforeSubmitPrompt / stop），但沒有「等待允許」事件
- 其他提案：額度跨過門檻當下主動提醒（現在只有到門檻變紅、重置前 5 分鐘 / 重置時的提醒 reminder.go；先不做）、夜間自動調暗、生成太久提醒
- ChatGPT App 燈號的已知缺口（1.19.15 複查時用模擬畫面找到，日常使用還沒遇到；要做時先做前三項）：
  - 正在看的對話剛開始跑的 10 秒內從側邊欄消失，同時切到一列之前沒出現過的待命對話 → 多算一次完成（`scan_gpt.go` 的 `gptSide`：前景換編號沒檢查同名或在跑）
  - 背景對話從側邊欄消失，同時露出一列本來就未讀的對話 → 當成那個對話寫完，之後真的寫完又算一次（`gptRelink` 跨標題接續）
  - 開兩個視窗、提供側邊欄的那個把側邊欄收起來 → 不會改用另一個視窗的側邊欄，背景燈不亮（`gptPick`）
  - 兩個對話在同一輪一起換編號 → 只接到第一個，完成少算一次（`gptRelink` 成功一次就 return）
  - 開兩個視窗又有同名對話 → 可能重複計一次
  - 較輕的：正在看的對話在讀不到畫面的期間寫完會漏記；標題剛好是「停止」「核准」時真的按鈕也會被略過；偵測程式中途重開會忘記還沒看的完成燈；
    縮小時畫面刷新失敗可能漏黃燈；`usageWords` 會留下只由日期和額度詞組成的文字；審核字樣的字界判斷跟舊版在少數特殊字元上不同
