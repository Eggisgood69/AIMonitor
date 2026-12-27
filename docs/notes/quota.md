# 額度、用量與重置提醒

改 `providers*`、`chatgpt.go`、`reminder.go`、背景 WebView、統計分頁的用量前先讀。

- 重置提醒（reminder.go `ResetWatcher`）：用量到門檻的時窗在重置前 5 分鐘、重置當下各提醒一次（螢幕最下面黃字「5H RESETS IN 5M」）。**時窗換了（重置時間差 2 分鐘以上，例如用了重置券）就把舊的作廢，不管新時窗用量多少**：以前只在用量超過門檻時才看，用券後新時窗用量低就跳過，照舊時窗的時間跳出「5H RESETS IN 2M」（1.17.3）
- ChatGPT 的用量其實是 Codex 的額度（wham/usage），ChatGPT 聊天也有上限，但 OpenAI 不公開剩餘量。
  重置時間用 `reset_after_seconds` + 電腦現在的時間（chatgpt.go `reset`，1.19.3），不用 `reset_at`：實測有電腦時鐘比伺服器快約 2 分 20 秒（2026-12-19 實測），
  state.go 用電腦時鐘判斷「已過重置時間」就把額度歸零，以前伺服器還沒重置、ChatGPT 還寫 48% 時螢幕已經是 0%。因此每次讀到的重置時間會差一兩秒，`logQuotaChange` 差 1 分鐘內當作沒變。
  Claude 的 `resets_at` 只有絕對時間，同樣會提早歸零（沒改）
- Claude 額度讀到 429 / 5xx 是伺服器暫時沒回應，不是沒登入（只有 401 / 403 才算）：以前會跳成要你重新登入
- Gemini 用量頁是獨立網址 `/usage`；背景 WebView 禁止開新視窗（曾經一直點到「瞭解詳情」跳窗）。
  登入視窗（設定視窗「開啟 Gemini」，`LoginMode`）踩過三個坑（2026-11-11）：
  (1) 「登入」鈕是 `window.open("gemini.google.com/signin?...")`，再轉 accounts.google.com：擋新視窗 / 外站連結時要放行這兩個（providers.js `isSignIn`，在同一個視窗開），以前按了沒反應；
  (2) 登入中 providerLoop 每 10 秒叫頁面讀用量，providers.js 會自己點選單、設定 → 畫面自己動、按不到登入 → 登入中只看登入了沒（`inLogin()`），手動關視窗也算登入結束（`providerClosed`）；
  (3) **背景視窗的頁面不能 await Go 的綁定函式**：go-webview2 的回覆經 `p.w.Dispatch` 排進那個視窗的佇列，但只有主視窗在跑訊息迴圈，回覆永遠送不到、await 卡死
  （曾經整個讀不到用量）。要傳給頁面的狀態由 Go 在 `pollProviders` 的 Eval 裡設（`window.__aimonLogin`）；`aimonUsage` 能用是因為沒人等它的回覆
  Gemini 網頁生成時的停止鈕叫「停止回覆」（2026-10 實測燈號正常）
- 背景 WebView 省記憶體（providers_windows.go 開頭）：完整網頁一個 300-500 MB，平常停在 idle 頁——ChatGPT `robots.txt`
  （同網站的小頁面，providers.js 一樣會注入、帶 cookie 打 API），讀不到才開一次完整頁面（30 分鐘最多一次）；Gemini 讀的時候才開 `/usage`，讀完換 `about:blank`。
  完整頁面 90 秒沒讀到就回 idle 頁。實測私有記憶體 1113 → 460 MB。Claude 本來就停在 `/api/organizations`（JSON 頁）
- （統計分頁「本週用量來源」（1.19.0）：claude.ai 用量回應的 `seven_day_breakdown.rows`（state.go `parseUsageSources`），長條用 `percent_of_limit` = 佔每週上限（加起來約等於本週用量，
  跟 claude.ai 用量頁「本週」展開的一樣），`percent` = 佔本週已用量（加起來 100，只放提示文字）；只在記憶體，讀不到或全是 0 時整張卡片不顯示。只有 Claude 有這種資料）
- **Antigravity CLI（agy）的額度跟 Gemini 網頁是兩份**（1.19.10，agy.go）：2026-12-26 實測兩邊的用量和重置時間都不同。用官方指令 `agy usage --json`（v1.5.22 起，約 1.5 秒、不用掉額度、會即時更新），
  `remaining_fraction` 是「還剩多少」。免費方案只有每週，沒有 5 小時：只送 `pw`，螢幕改用每週的當主要數字（韌體 1.13.1，見 `display.md` 的 `longQuotaOnly`）。
  不加 `--log-file NUL` 的話，每讀一次就在 `~/.gemini/antigravity-cli/log` 多一個檔案。AIMonitor 執行之後才裝的 agy 不在行程的 PATH 裡 → 再看登錄檔的使用者 PATH（`agyPath`）。
  哪個項目看哪一份：`Item.quota`（`quotaKey`）；沒讀到過就「--」，不拿網頁那份代替；讀失敗時跟其他家一樣，上次的數字留到 `quotaFresh`（15 分鐘）。只有主畫面是它時才每 5 分鐘讀，做完一輪再讀一次。
  待命時主畫面留在原本那一項（`idleItem`）：Gemini 桌面程式也開著時，以前會挑到那一項，數字就變成另一份。
  測試指令時小心：`agy` 後面不是子指令的話會當成提問、用掉額度
- Claude 的 `resets_at` 是伺服器時鐘：用同一份回應的 Date 標頭換成電腦時鐘（`toLocalClock`，差 5 秒內不動，1.19.8），電腦時鐘快的時候額度才不會提早歸零
- 設定視窗也顯示 agy 的額度（1.19.13）：以前只有主畫面是它時螢幕才看得到，設定視窗的 Gemini 那格一直是網頁的 0%，看起來像讀錯。視窗開著時也每 5 分鐘讀，
  但要裝了而且用過（`~/.gemini/antigravity-cli/conversations`，`agyUsed`）：只裝沒登入的人執行 `agy usage` 會怎樣沒測過（登入資料在系統的認證管理員，換家目錄也還是登入的）
- 「重新整理」（1.19.13，refresh*.go）：有沒有讀到只看 `Quota.T` 有沒有比按下的時間新，40 秒沒讀到才算失敗；讀取中、剛讀完 4 秒內再按不會重讀。
  會清掉 ChatGPT 的 `fullTried`，小頁面讀不到時馬上改開完整頁面
- Gemini 用量頁剛到重置時間時還寫著舊的時間（「下午9:55」），providers.js `parseReset` 以前當成明天，約 3 分鐘後才正常 → 剛過 5 分鐘內就當作剛過的那個時間，設定視窗寫「等待更新」（1.19.13）
