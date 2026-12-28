# Claude App 與 Claude Code 的偵測

改 `claudecode*.go`、`claudechat*.go`、`applog.go`、`appbox.go`、`appask.go`、`monitor.ps1` 裡 Claude 的部分前先讀。

## Claude Code hooks

- Claude Code 被中斷（Esc / 停止鈕）時不送 Stop，綠燈會一直亮：hook 事件帶的 `transcript_path`（對話紀錄 .jsonl）
  在生成中 / 需審核時每 2 秒看結尾，最後一則對話是「[Request interrupted by user…」就熄（不算完成，claudecode.go `ccInterrupted`）
- Claude Code hooks：按下允許時沒有任何事件；`permission_prompt` 通知在提示等了約 6 秒才送（只送一次）
- Claude 問你問題不是權限提示（只有 Stop）：看 PreToolUse 的工具判斷（`ccAskKind`）——AskUserQuestion / ExitPlanMode 題目出現就亮黃燈，
  Claude App「下一步」方塊是 wrap_up 工具帶 `ask`，Stop 時亮黃燈、送出下一則訊息（或按叉叉，見下）才熄。不要靠按鈕文字（每次都不一樣）。
  一輪裡最後一次 wrap_up 說了算：帶 ask 那次被 App 拒絕（PostToolUseFailure）、改成不帶 ask 再呼叫時，AskAfter 要清掉（曾經 Stop 時誤亮黃燈）。
  App 自動叫醒的一輪（別的工作階段回報、背景工作結束、工作階段之間傳訊息）也會送 UserPromptSubmit，但不是你回答了：
  `prompt` 拿掉開頭的 `<system-reminder>` 後是空的，或以 `<side-sessions-event>` / `<cross-session-message` / `<task-notification>` / `[SYSTEM NOTIFICATION` 開頭（`ccAutoPrompt`）→
  還在等你回覆的問題保留（AskAfter），那一輪結束時亮回黃燈；那一輪的 wrap_up 換掉方塊就照新的。紀錄裡這種 UserPromptSubmit 標 `(auto)`（2026-11-07 實測）
- **新版 Claude App（20.5529，2026-12-26 起）沒有 wrap_up 工具了**，做完後的「下一步」方塊由 App 自己產生，hooks 只有一般的 Stop
  → 看 App 的對話檔 `%LOCALAPPDATA%\Claude-Data\claude_*\claude-code-sessions\<…>\<…>\local_*.json`（appbox.go，1.19.14，2026-12-28 實測）：
  `cliSessionId` = hooks 的 session_id；`postTurnSummary.asks_user` 是 true（而且 `summarizes_uuid` = `lastAssistantUuid`）= 在等你回答 → 亮黃燈。wrap_up 的判斷留著給舊版用。
  - 同一個檔的 `answerBox`（方塊的文字和按鈕）不能當訊號：比 Stop 晚 1.5～3 秒才寫，而且你送出下一則後還留著，那一輪做完才清掉。
  - `asks_user` 比 Stop 事件晚 40～60 ms 才寫（一句話就問、用過工具才問都一樣）→ 做完 0.4 秒後才換燈（`boxSettle`，App 的對話和還不知道在哪跑的對話），不然會先閃一下綠燈。
    **只能延後畫面**（`Item.hold`）：第一版改成回報「還在生成、完成時間是上一次的」，同一次完成會算兩次或漏算、秒數多算（發版前檢查時抓到）。
  - 怎麼知道是 App 的對話：對話檔裡有這個 ID 就是。只靠紀錄檔的 entrypoint 的話，第一輪一兩秒就做完時要晚 5 秒才知道。
  - 黃燈只疊加在 `Items()` 的結果上，不改 `s.Review`：15 分鐘沒動靜照樣移除、完成次數不變。黃燈熄了不接著亮綠燈（`BoxFin`），標為已讀後不再亮（`SeenFin`）。
    App 畫面那一項（`app:claude`）常晚 1～2 秒才完成，`matchClaudeApp` 也要一起熄（`Item.told`），不然黃燈旁邊多一顆綠點、黃燈熄了又亮綠燈。
  - 對話檔的 `lastTurnEdgeAt` 要不早於這一輪開始（`PromptAt`，沒有就用 `GenSince`）；同一個 ID 有兩個檔、一樣新但說法不同時不亮。
  - 讀不出來先留著上次的結果 3 秒（App 可能寫到一半），之後就不算；找不到檔案或格式變了就跟以前一樣亮綠燈。檔案裡有對話內容、路徑裡有帳號的 ID，都不要寫進紀錄。
- 「下一步」方塊按右上角叉叉（1.19.15，appask.go / leveldb.go）：hooks 沒有任何事件（官方 hooks 文件的事件表裡也沒有），但 App 會把收掉的方塊記在 localStorage
  `epitaxy.dismissedTurnReceipts`（網站 `https://claude.ai`，內容含那次 wrap_up 的 `tool_use_id`）→ 方塊在等你時每次掃描看一次，找到 id 就熄黃燈、也不亮綠燈（`SeenFin`）。
  key 的名稱與內容來自別的專案在 macOS App 18.57950.2 的發現（github.com/gityeop/CodexMate/pull/2），**Windows 還沒實測**；資料夾位置（`claudeAppStorageDirs`）是照網路上的說明列的，也還沒實測。
  LevelDB 讀取用真的 Chromium 159（Linux）驗證過，開著寫入時、重開整理成 .ldb 後都讀得到；Chromium 約 5 秒才寫進檔案，所以熄燈會晚幾秒。
  讀不到 / 格式變了 = 當作沒收掉，黃燈照舊。看 AIMonitor 紀錄的 `claude app dismissed boxes: stores=… receipts=… unreadable=…`：
  stores=0 = 找不到 App 的資料夾；receipts=0 = 找到了但沒有這個 key（從沒按過叉叉，或 App 改了名稱）
  新版 App（20.5529 起，沒有 wrap_up）改用 App 自己的 ID 比對：在等你的那則回答的 `lastAssistantUuid`（`AppBox.AskUUID`）。
  **這是推測**：還沒看過新版 App 按叉叉後寫了什麼；沒對到就跟以前一樣亮著
- Claude App 自己跳的權限詢問（例如內建瀏覽器「允許 Claude 在以下位置執行 JavaScript？」）**不經過 Claude Code 的權限系統**，hooks 沒有任何事件，
  畫面上的「允許一次」也只有正在看那個對話時才讀得到 → 看 App 的紀錄檔 `%LOCALAPPDATA%\Claude\logs\main.log`（applog.go，2026-11 實測 App 4.23118）：
  `Emitted tool permission request <id> for <工具> in session local_<內部 id>` 到 `Received permission response for <id>` 之間在等你；
  `Mapping internal session local_<內部 id> to CLI session <session_id>` 對到 Claude Code 對話，那個 cc 項目亮黃燈（`AppPerms.Waiting`）。
  每次掃描讀新增的部分（第一次只讀最後 2 MB；檔案變小 = App 換新檔、從頭讀），沒回答的詢問 6 小時後不算。
  詢問被取消時（例如問你問題時你直接送了下一則訊息）沒有 Received，只有 `Permission request <id> for <工具> aborted`；`[Stop hook] Query completed for session local_<內部 id>` = 那一輪結束、那個對話的詢問全部清掉。
  1.18.0 以前不認得 aborted：之後那個對話**每次在跑都亮黃燈**（Gen 時才查 Waiting），6 小時後才好（1.18.1 修）。
  舊版 App 的側邊欄在 Code 模式沒有「等待輸入」之類的標記可看（試過）
- Claude Code hooks 不知道你在看哪個對話：Stop 與 Claude App 停止鈕消失的時間差 4 秒內 = 同一個對話（`matchClaudeApp`），
  只亮一個綠燈、切回 App 一起熄。Claude App 背景任務的「停止此任務」、預覽伺服器的「停止此伺服器」不算生成中（monitor.ps1 `$STOP_NOT_RE`；
  沒排除的話 App 那項一直是生成中，跟 Claude Code 的完成對不上，多出一顆小圓點）。
  主燈選到 `app:claude` 時，有狀態相同的 Claude Code 對話就改用它（看著它完成時 App 晚 1-2 秒完成、排在前面，不換的話 Claude Code 那項變成多餘的點）
- 正看著 Claude App 裡的 Claude Code 對話時出錯：StopFailure 跟 App 停止鈕消失配對成同一個對話，
  App 那項不要亮完成蓋掉紅燈（state.go `matchClaudeApp`），紅燈亮 8 秒
- hook 的內容可以好幾 MB（PostToolUse 帶整個工具結果，實測 2.7 MB）：上限 64 MB（`ccMaxBody`）。以前 1 MB，超過就整個事件不見，剛好是按允許後那一個時黃燈一直亮
- 題目黃燈（AskUserQuestion / ExitPlanMode）出現時就要存 cc-sessions.json：以前那條分支先 return 沒存，這時重開 AIMonitor 黃燈就不見
- hook 伺服器（127.0.0.1:47322）只收不帶 Origin、Content-Type 是 JSON 的請求，網頁送不進來（`ccRequestAllowed`）
- Claude Code 對話狀態存在 `%LOCALAPPDATA%\AIMonitor\cc-sessions.json`，重啟後讀回（等你回覆 / 允許時對話不會再送事件，不存的話黃燈會消失）；
  讀回來的「生成中」10 分鐘沒新事件就當作重啟期間已結束（`ccRestoredStale`）

- 1.19.8：(1) 紀錄檔是非同步寫入的，中斷後馬上再送一則時最後一則還是上一輪的中斷 → 比這一輪送出時間（`PromptAt`）早的中斷不算，以前新的一輪會被熄掉。
  (2) 等你允許時，別的代理（事件的 `agent_id` 不同）還在用工具不算你回答了（`AskAgent`）。同一個代理同時用好幾個工具時還是分不出來。
  (3) 註冊 `PostToolUseFailure`：以前有處理它的程式、卻沒掛這個事件。**已經連接過的要在設定視窗移除再連接一次才會有**

## Claude App 畫面與聊天

- 在 Claude App / 瀏覽器裡切換對話時停止鈕也會消失：monitor.ps1 記下生成時畫面上的對話
  （App 標題列「…，重新命名工作階段」按鈕、瀏覽器網址），換了對話就不算完成。
  今日統計：App 的完成等 4 秒，跟 Claude Code 同時完成的只算一次（state.go `flushPending`）
- Claude App 一般聊天切走後：側邊欄對話列旁有 StatusBar「執行中」（橘點），monitor.ps1 `Update-ClaudeBg` 每個背景對話回報一項
  `app:claude:bg:<標題>`（正在看的那個由 app:claude 負責；點開已完成的亮 8 秒後移除）。只在「Claude」模式（RadioButton 選取）看側邊欄；
  Code 模式的側邊欄是 Claude Code 對話（hooks 已有），改看「Claude，執行中」模式按鈕；
  切到 Code 模式時，剛才畫面上還在跑的聊天對話要轉成背景對話（`$script:chatView`），否則沒人追蹤、主燈會被別的完成蓋過。
  **Claude App 5.11492（2026-11-14 自動更新）起 Code 模式讀不到聊天狀態**：「Claude」模式按鈕的無障礙名稱不再寫「執行中」（畫面上看不出差別），
  Code 模式下整個 UIA 樹在聊天跑著 / 跑完時一模一樣（連 CSS class，每 1.2 秒傾印比對過）；App 紀錄、claude.ai 伺服器（不即時）、本機快取、Windows 通知也都不行。
  → **不猜**（試過「先當作還在跑、最多 5 分鐘」，拿掉了）。monitor.ps1 `Update-ClaudeBg`（AIMonitor 1.17.2）：切到 Code 模式時還在跑的（畫面上的 + 背景的）熄燈、記著（`away`）；
  切回聊天模式等側邊欄畫好（`sideReady`：讀到任何一列的狀態就算，最多等 3 秒；只等 3 秒的話看一眼就走判斷不到）再看：執行中 = 亮回生成中、「未讀回應」= 你不在時回答完（亮完成）、都不是 = 繼續記著、不亮（6 小時後忘掉）。
  **背景對話用工具時（實測 Claude Docs）側邊欄那一列沒有任何狀態**，點回去又有「執行中」+「停止回應」：所以聊天模式下「執行中」不見了也只是不知道（`away`），只有「未讀回應」才算完成；
  看著在跑的對話時切到別的對話，側邊欄沒標它執行中的話也先記著（`addAway`）。
  送出後馬上切走：記著的是「未命名」，你不在時改成自動標題、回答完的「未讀回應」在新標題上 → 切回來時找「離開前不是未讀、現在是未讀、沒在追蹤」的標題（`unreadPrev`），剛好一個就是它（沿用舊 key，`$s.key`）；
  新標題出現執行中（`lastNewRunAt`）= 改名後還在跑、已另外追蹤，「未命名」那項丟掉。
  記著、不亮的項目也要照常送出（待命，`Emit-ClaudeBg`）：沒送的話 AIMonitor 會忘掉它，之後送來時已經是完成，被 state.go 當成「程式剛啟動時看到的舊完成」不亮（曾經「未讀回應」對到了卻沒亮）
  所以待在 Code 模式那段聊天的燈不亮（沒有資料）。畫面上就是那個對話時交給 app:claude 的停止鈕：側邊欄對正在看的對話常常晚好幾秒才標「執行中」（實測 7 秒）。判斷「畫面上的對話在跑」也要看停止鈕（`viewStop`）。
  看過「Claude，執行中」（`modeBusySeen`）就照舊相信模式按鈕（App 加回來的話自動恢復）。
  **1.18.0 起用 claude.ai 伺服器的對話列表補上**（claudechat.go，2026-11-21 實測 App 6.6395；App 6.x 的 Code 模式一樣讀不到，每秒傾印比對過包含寫完那一刻）：
  `GET /api/organizations/<org>/chat_conversations_v2?limit=30&offset=0&archived=false&consistency=eventual`（網頁自己用的；strong 實測一樣快），每個對話的 `last_settled_at`：
  新對話生成中**沒有這個欄位**、寫完那一秒填上；續聊時 `updated_at` 先跳、`last_settled_at` 停在上次；用工具（Claude Docs）整段沒填；中途停止馬上填上。延遲約 2 秒。
  `last_settled_at` 只到秒、`updated_at` 有微秒（寫完也可能差 1 秒）→ 不比大小，「結束」= 變成跟開始追蹤時不同的非空值。`last_read_at` 幾乎都等於結束時間（你沒在看也一樣），分不出看過沒，不用。
  電腦時鐘實測比伺服器快 101 秒：時間只跟同一份回應比（`now` = Date 標頭）。
  只在有理由時每 2 秒讀（畫面上的聊天在生成、monitor 記著的背景聊天最多 10 分鐘、追蹤中的還沒結束；`Observe` / `ShouldPoll`），讀主視窗網頁（設定視窗那個，能 await 綁定）的 `__aimonConv`，
  組織用讀到額度的那個（`__aimonOrg`），只送 id / 標題 / 三個時間；連續 3 次讀不到（沒登入、斷網、欄位不見）就不用，回到 monitor 的結果。
  開始追蹤要有本機佐證：App 畫面 20 秒內說同名的聊天在跑（停止鈕或側邊欄），續聊還要同名只有一個（改名、加星號、網頁版不會被當成生成）。
  合併（`Merge`，在 mergedScan 最後）：同名的 monitor 背景項目換成伺服器的（等你允許的黃燈沿用 monitor 的）；你正看著它在跑時不送（app:claude 負責），看著已完成的送 focused（亮 8 秒）；
  key 第一次送出時決定，改名不換（換 key 會被 state.go 當成新出現的舊完成）。對話從列表消失 3 次就丟。對話 ID 只在記憶體，紀錄只寫狀態碼。設定 `noChatSync` 關掉。
  踩過：「欄位不見就停用」只檢查第一個對話 → 正在寫的新對話排第一、沒有 last_settled_at，一跑就停用（status -3）；改成任何一個有就算，一個都沒有時全部是 10 分鐘內建立的也算（帳號的第一個對話；舊對話也沒有 = 改版，照樣停用，不然追蹤中的永遠等不到結束）。
  1.18.1（外部審查）：「畫面上就是它」（去重，視窗隱藏時不算）跟「你看過了」（熄燈，還要 App 在前景 `Focused && !Hidden`）分開——以前你在別的程式、畫面停在同名聊天時，背景完成 10 秒就熄；
  App 只說「未命名」在跑時（沒有標題可比對），伺服器剛好一個候選才追蹤、同時只認一個（`viaPH`），網頁版同時開的新對話不會被認成 App 的；`chatPollLoop` 在 wv 建好、綁定完才啟動（以前讀全域 wv 有競態）。
  1.18.2（外部審查）：App 的「未命名」換成正式標題（用標題配對成功）或靠「未命名」追蹤的寫完時，那筆「未命名」佐證作廢（`localRun` / `localFirst`），不然 20 秒內網頁版的新對話會被算進來；只作廢看到標題之前的，之後又出現的「未命名」是另一個新對話。
  「欄位不見」的判斷從 ui.js 搬到 Go（`schemaOKLocked`，ui.js 只送 `hs` = 有沒有 last_settled_at）：剛建立時看過、還沒寫完的對話記在 `unsettled`，寫超過 10 分鐘也收（以前帳號第一個對話滿 10 分鐘就 -3、燈熄掉）。測試 claudechat_ui_test.go 用 node 跑真正的 ui.js。
  1.19.2（外部審查）：`unsettled` 記「連續幾次不在列表」，跟 tracks 一樣連續 3 次（`chatMissLimit`）才丟；寫完（有 last_settled_at）就丟、關掉同步清空。以前伺服器成功回一次空列表就清掉，原對話回來時已建立超過 10 分鐘 → -3、完成燈沒亮。
  App 的內建瀏覽器開著 claude.ai 時，那個網頁也有一組模式按鈕、側邊欄、停止鈕（同一個視窗、另一個 Document）：monitor.ps1 只讀最大的那個 claude.ai Document（`Get-ClaudeRoot`，App 的佔滿視窗）；monitor 把模式送給 Go（`cmode`）判斷你是不是正看著那個聊天
  同一版的其他變化：側邊欄對話列是 Button > Group > [Text 標題, StatusBar 狀態]，按鈕名稱是「<標題> <狀態>[ 其他]」（例如「… 未讀回應 包含成品」，`Get-RowTitle` 從狀態那裡整段去掉才對得上標題列）；新對話標題列叫「New chat」、側邊欄叫「未命名」（`PLACEHOLDER_RE` 當成同一個），
  生成中途才改成自動標題（也可能一直沒改），「未命名」那列不見又沒有「未讀回應」= 改名，不算完成。切新對話時標題列依序是舊標題 →「新增工作階段」（沒有重新命名鈕）→ New chat → 新標題。
  背景對話跟畫面上的對話同名（實測遇過）時不能只比標題：畫面上有停止鈕（3 秒內看過，`viewStopAt`）才是它、交給 app:claude；
  沒有停止鈕而側邊欄說同名的執行中 / 未讀回應 = 另一個同名對話，照背景對話處理（以前看著舊的那個時，新的被當成畫面上的、丟掉了）。
  曾經切到 Code 模式時帶過去的是上一個對話（畫面上明明是新對話，沒重現出來）；切回來那一項沒有「未讀回應」就不亮，不會亮出假的完成
  正在看的對話停止鈕會間歇消失（實測一次 25 秒），側邊欄說它執行中就也算生成中（`Update-Item` 的 `$busy`），否則主燈會被別的完成蓋過。
  在等你允許時側邊欄是「等待輸入」、Code 模式的模式按鈕是「Claude，正在等待您的輸入」（`$WAIT_RE`）→ 亮黃燈（`$wait`）；
  允許按鈕說法常變（「允許本次工作階段」等），`$REVIEW_RE` 認「允許 / allow」開頭的短名稱。
  背景聊天出錯（例如斷網）時側邊欄狀態只會消失，跟完成分不出來，只能當完成（對話內才有「重試」）
- **Claude App 的語音輸入小視窗**（2026-12-22 實測，App 19.x）：在任何程式裡用 Claude 的語音輸入時會跳出一個浮動視窗（網頁 `claude-ui-generated://page/so-hud/…`），變成 claude 行程的 MainWindowHandle，
  收尾 1-2 秒有一顆名稱就叫「Stop」的按鈕 → 每講一次話 app:claude 就假的「生成中 → 完成」一次（四天 109 次，綠燈誤亮、統計多算三四成）。按鈕名稱跟真的一樣，加排除字沒用 →
  monitor.ps1 `Test-ClaudeWindow`：有網頁但沒有一個是 claude.ai 的視窗不讀（一個網頁都讀不到時照舊讀）。
  驗證方法：App 的 main.log 每次語音輸入結束有一行 `[sableOtter] stt: ws close`，拿時間對 AIMonitor 紀錄的 `app:claude=working`（1.19.3 同一秒或晚一秒就亮；1.19.4 實測 12 次都沒有）
- 讀 Claude App 畫面的成本（1.19.6，2026-12-23）：UI Automation 每問一次屬性都是跨行程，CPU 主要算在 **Claude App** 頭上，看 monitor.ps1 自己的 CPU 看不出來
  → 量 Claude 主視窗那個行程的 CPU（開 / 關各量一次；`claude` 這個名稱也包含 Claude Code CLI，不要用名稱加總）。
  `Read-Claude` 一次 FindAll 把按鈕、側邊欄狀態、模式按鈕連同屬性拿回來（CacheRequest），元素用 `.Cached` 讀，**不要用 `.Current`**（又會一個一個問）。
  `Get-ButtonNames` 留給 ChatGPT / Gemini / 試算表，按鈕名稱的規則兩邊一樣，要一起改。改這裡要新舊兩版對同一個視窗比對輸出（沒有的狀態用 WPF 假視窗模擬）
