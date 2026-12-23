# 網頁擴充功能、Orca、Gemini、試算表的偵測

改 `windows/extension/`、`ext*.go`、`orca*.go`、Gemini 桌面版或 Claude for Sheets 偵測前先讀。

- 網頁版（claude.ai / chatgpt.com / gemini.google.com）只靠擴充功能（2026-11）：UI Automation 只讀得到每個視窗正在顯示的分頁，切到別的分頁燈號就沒了，
  時有時無讓人以為壞掉 → monitor.ps1 的 `Url-To-AI` 不再認這三個網站（只留 Sheets），沒裝擴充功能網頁就不亮，設定視窗講清楚要裝。
  擴充功能：content.js 用跟 monitor.ps1 相同的 STOP / REVIEW 規則看按鈕（MutationObserver，背景分頁也會觸發），有變化或每 5 秒回報；
  background.js 把所有 AI 分頁 + 是否正在看（分頁 active 且視窗 focused）POST 過來，每 30 秒（alarms）沒分頁也送空清單報平安；
  停止鈕消失 1.5 秒才算完成、換網址不算完成在 ext.go 判斷；3 分鐘沒收到 = 不在了（`extStale`，背景分頁計時器會被 Chrome 放慢）。
  踩過：manifest 少 `storage` 權限時 `chrome.storage` 是 undefined（service worker 一直丟錯，什麼都沒送）；
  background.js 的分頁狀態放在記憶體（`tabs`），每次改動都同步完成、不在中間 await，`storage.session` 只當 service worker 重開時的備份（1.0.4）：
  以前「讀整份 → 改一筆 → 寫回」中間有 await，兩個分頁同時回報時後寫的蓋掉先寫的（AIMonitor 把缺席的分頁當成關掉，黃燈會掉）；`send()` 也不再寫回快照，送出前發現有新回報就整份重做。
  同一個分頁換成別家 AI（ChatGPT → Gemini）時，新網站回報前留著的是舊網站的狀態：網址的 AI 跟回報的 `ai` 不同就丟掉（1.0.5）。
  background.js 每次送出前用 `chrome.tabs.get` 的網址再確認分頁還是 AI 網站（`urlAI`；沒有 tabs 權限時別的網站讀不到網址 = 不是），哪家 AI 也照網址：
  避免分頁從 chatgpt.com 換走時舊頁面最後一次回報晚到、又被加回清單，之後一直算「正在看 ChatGPT」（1.0.3，保險用；當時跳成 GPT 的真正原因是 CLAUDE.md 主燈規則的 `lastView`）。
  POST JSON 前 Chrome 會先送 OPTIONS 預檢，要回 CORS + `Access-Control-Allow-Private-Network`（只對 `chrome-extension://` Origin），否則請求根本不會送出。
  `/ext` 只收 Origin 是 `chrome-extension://` 的 JSON（`extRequestAllowed`）；設定 `noExtension` = 不用它的資料。Key = `ext:<ai>:<分頁 id>`
- Orca（1.19.4，2026-12-22 實測 Orca 1.4.318）：一個視窗裡很多工作區，Claude Code 的 hooks、Codex 的紀錄都照常收得到，缺的是「你正在看哪個」。
  前景是 Orca 時執行它自己的指令 `orca worktree ps --json`（執行檔旁的 `resources\bin\orca.exe`；微軟 MSI 編輯器也叫 Orca.exe，沒有這個檔就不是），取 `isActive` 的工作區資料夾跟對話的資料夾比（一個包一個時算最裡面的）。
  一次約 0.5 秒、CPU 約 0.15 秒，所以只在 Orca 在前景而且有 cc / cx 的燈亮著時才問（有完成等著看 3 秒、只有生成中 6 秒），沒裝 Orca 完全不跑。問不到 = 當作沒在看，不猜。只分得到工作區，同一個工作區的好幾個分頁分不出來。
  輸出裡有對話內容：只取 path / isActive，錯誤訊息也不能帶出原文。不要去讀 Orca 的 sqlite 或用畫面的 CSS class 判斷（改版就壞）。
  Claude Code 對話在哪裡跑：對話紀錄每則的 `entrypoint`（`orca`、`claude-desktop`、`cli`），同一個對話可以換程式續聊 → 看最後一則（`ccTranscriptHost`）。`orca` 的不跟 app:claude 配對（`notInApp`），前景是別的終端機時也不算在看。
- Gemini 桌面程式（Google 出的 `%LOCALAPPDATA%\Google\Gemini\app-*\Gemini.exe`，行程名稱 `Gemini`）：停止鈕「停止回覆」跟網頁一樣，切到別的程式也讀得到（2026-11 實測）
- Claude for Sheets（Google 試算表側欄，2026-10 實測）：生成時按鈕「Stop」、等允許時「Allow once Enter」「Always allow Ctrl Enter」「Deny Esc」，
  monitor.ps1 `$SHEETS_RE` 的分頁算成 `web:claude:sheets`。試算表也有 Gemini 側欄，所以要看得到 Claude 側欄自己的按鈕（`$SHEETS_CLAUDE`）才算；
  網址去掉 `#gid=` / `range=` 才當對話（換工作表、選儲存格會改）；按鈕清單只留停止 / 允許（帳戶按鈕名稱含 email）
