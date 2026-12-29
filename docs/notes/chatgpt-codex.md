# ChatGPT App 與 Codex 的偵測

改 `codex.go`、`scan*.go` 裡 ChatGPT 的部分前先讀。

- ChatGPT App（Microsoft Store 套件 `OpenAI.Codex`，行程還是 `ChatGPT`；ChatGPT / Codex 合一，「切換模式，目前模式：Codex」，2026-11 實測）：
  生成中停止鈕「停止」，畫面上的對話 = Document 名稱（對話標題）。側邊欄對話列是 ListItem > Group > Button（標題），在跑時 Button 底下有 StatusBar「處理中」；
  等你核准時出現「允許一次」「拒絕」「核准選項」，而且**停止鈕與「處理中」都會消失**，對話列名稱變成「<標題>待核准」（沒點開的完成是「未讀<標題>」）
  → scan_gpt.go `gptSide`：「處理中」或「待核准」都算在跑，否則等核准時先算一次完成；背景對話 `app:chatgpt:bg:<那一列的編號>`（跟 Claude App 同樣的規則）。
  2026-12-29 的 App 改版：對話列變成 ListItem > Button（標題）> StatusBar，少一層 Group，1.19.14 因此完全抓不到背景對話（切走後還可能誤標完成）。
    1.19.15 改成一次把列、按鈕、狀態、圖示照畫面順序拿回來，依序對（`gptRead`），不寫死隔幾層
  **不要用標題認對話**（1.19.15 一開始這樣做，外部審查找到 8 個會認錯的情況）：標題會變（你打的那句話 → 寫到一半換成自動標題 → 寫完後可能再改一次，實測），同名的對話也很常見。
    改用那一列的編號（UI Automation 的 RuntimeId）：改名、寫完、側邊欄收合再打開都不變，只有剛送出約 1.4 秒內換一次（標題一樣；`gptRelink` 接回來，只認開始跑的 10 秒內、那一列還在跑或剛寫完的）。
    正在看的那一列：標題按鈕的 AriaProperties 有 `current=page`。App 重開後編號會不會變沒測過，所以不存檔
  看不到那一列（側邊欄收起來、讀取失敗）= 不知道，1.5 秒後熄燈、記著，再看到時接著判斷：在跑就亮回來、「未讀」= 寫完了、都不是 = 你看過了。
    整個畫面一顆按鈕都沒有（讀取失敗、重新載入）時，正在看的那個也一樣：熄燈，不算完成
  開好幾個視窗（`gptPick`）：畫面上的對話看前景那個視窗的，側邊欄固定看同一個視窗的（同一個對話在每個視窗編號不同）；不能把一個視窗的停止鈕算到另一個視窗的對話上
  對話標題可能叫「停止…」「允許…」：標題按鈕（側邊欄的、對話最上面的）不當成控制按鈕（`uiNode.title`）
  切到別的對話：編號不同就確定是切走了，`app:chatgpt` 馬上重新開始，不等 1.5 秒（等的話 Codex 會把切過去的那個對話配成在跑的那個，背景完成被當成看過）
  背景對話出錯時那一列多一個圖示「任務失敗」→ 紅燈（1.19.15）
  專案那一列的 ListItem 名稱是底下所有對話接起來，要比對這一列自己的 Button 才不會誤認。英文介面、雲端 / 已排程任務都還沒實測
  - 出錯（紅燈）：聊天模式生成失敗時停止鈕消失、出現「再試一次」（有時還有「重試」、圖片「任務失敗」）。舊訊息上的會一直留著 →
    生成結束時「再試一次」**比開始時多**才算出錯（`retryRE`）；捲到畫面外的也要算（`buttonNames` 加 `~` 前綴），只算畫面上的話縮小 / 捲動時數量會變，曾經誤亮紅燈。
    **Claude 不用**（`update` 看 `ai`）：Claude 對話模式每則回答下面本來就有「重試」圖示、回答完才出現，以前套到 Claude App 時正常回答完也閃一下紅燈（1.13.39 修）。1.13.39 一度改成只給 ChatGPT 用，Gemini 桌面版出錯時的「Try again」就不亮紅燈了（1.13.42 改回 Gemini 也算）。
    ChatGPT 圖片回覆下面那排動作圖示的 ↻ 也叫「再試一次」（文字回覆的叫「重新產生回覆」），每生成一張圖多一個 → class 含 `button-icon` 的不算（`buttonNames`，1.13.40 修）
    Codex 模式斷網只顯示「正在重新連線 n /5」「Reconnecting... waiting for network」，停止鈕還在，網路回來自己接著做完，不是錯誤
  - 縮小到工作列也讀得到，但看下一條；按 X 是**隱藏**視窗（縮到系統匣）：MainWindowHandle 變 0，但用原本的 handle 還讀得到（scan_windows.go `appWins` 記住看過的視窗，Claude App 也適用）。
    不過隱藏後 Chromium 不再更新給 UI Automation 的畫面，停在隱藏那一刻（Codex 15:21:27 就完成，畫面到 15:22:03 重新打開才變）→ Codex 改看紀錄檔（下一條）
  - **縮小、隱藏時 App 不會把畫面變化送給 UI Automation**（2026-12-29 實測：縮小時早就寫完了，90 秒後還是「處理中」；2026-11 只測到讀得到，沒發現是舊的）。
    聊天模式沒有紀錄，燈會一直停在生成中 → 1.19.15 每次讀完對網頁視窗（class `Chrome_RenderWidgetHostHWND`，元素編號的第二段就是它的 hwnd；隱藏時它不在主視窗底下）
    做一次 `accHitTest`（`nudge`：只問「這個位置是什麼」，不點、不動滑鼠），App 就會把累積的變化送出來，縮小、收進系統匣都在寫完 2 秒內亮完成。
    （主視窗 `Chrome_WidgetWin_1` 縮小時大小是 0，問不到。）Claude App 沒有這樣做（有伺服器補位）
- Codex 對話紀錄（codex.go，2026-11）：`%USERPROFILE%\.codex\sessions\YYYY\MM\DD\rollout-*.jsonl`（`CODEX_HOME` 可改），一個對話一個檔，每行一個 JSON。
  第一行 `session_meta`（id、cwd、`originator` 含 desktop 是 ChatGPT App（舊對話「Codex Desktop」、新開的「codex_work_desktop」，只認前者時新對話配不上、亮兩個燈）、`source` 含 `subagent` 是子代理 / guardian，不單獨亮燈；這行含整份系統提示，很長）；
  `event_msg` 的 `task_started` / `task_complete` / `turn_aborted`（你中斷，不算完成）。**沒有等你核准的事件**：看得到畫面時黃燈看畫面的「待核准」；
  視窗隱藏時（monitor 送 `hidden`）改看紀錄：`turn_context.approvals_reviewer` = user（「要求核准」；auto_review =「代我核准」不算）時，
  `custom_tool_call` / `function_call` 的 input 含 `tools.request_permissions(` 或 `sandbox_permissions:"require_escalated"`、1.5 秒後還沒有同 call_id 的 `*_output` = 在等你（`cxAskMarks`、`logReview`）。
  按過「一律允許」的指令不會再問、但紀錄分不出來，所以看得到畫面時不用這招。紀錄裡也沒有對話標題
  （`session_index.jsonl` 只有新對話，App 更新時搬進來的舊對話標題在 sqlite）→ 用「畫面上開始生成的 5 秒內有 Codex 對話也開始」配對（`cxPairWindow`），
  配對後畫面那項（app:chatgpt / app:chatgpt:bg:<編號>，偵測程式送 `conv` = 那一列的編號；看不到側邊欄時用 `view` = 畫面上的標題）不送出，cx 項目借它的「正在看」「待核准」。
  新對話生成到一半標題會從第一句話換成自動產生的標題：同一次生成（key@GenSince，只在生成中）也認得（`genPairs`）。
  AIMonitor 重開時配對不見、開始時間也對不上：畫面上沒配對的生成中、紀錄裡沒配對的生成中各只有一個時直接配（兩個以上不猜；畫面上比紀錄早 5 秒以上就在跑的不是它：聊天在跑時剛好有 Codex 或定時任務開始，配錯的話聊天的燈會不見，1.19.15 修）。
  已經配好的，只有畫面上那一項還在才算數（`paired`）：側邊欄收著時只有標題，寫完改名再問一次，對不上舊標題又不重新配，會亮兩個燈、算兩次（1.19.15 修）。
  續聊較早建立的對話時紀錄寫回建立那天的資料夾：每 3 秒只看最近三天的資料夾，另外每 15 秒把整個 sessions 列一次、收 10 分鐘內有寫入的（`cxOldEvery` / `cxOldRecent`）。
  首行 `session_meta` 整行寫完才算讀過（`metaLocked` 回 false = 下次再讀）：以前先標成讀過，剛好掃到空檔 / 半行的對話之後一直沒燈。
  App 更新時會把舊對話搬成新檔（同一天幾十個、好幾 MB、裡面上千個舊 task 事件）：第一次只讀最後 256 KB；生成中 30 分鐘沒寫紀錄當作已結束（`cxStale`）。
  **Codex App 26.12 起寫紀錄時檔案修改時間停在建立那一刻**（大小照樣變大，2026-12-12 實測）：以前 cxStale 看修改時間，配對過的對話建立 30 分鐘後再生成，一開始就被判成結束、呼吸燈不亮（1.19.1 修）。
  → 「最後動靜」= 修改時間、自己看到檔案變大的時間、最後一筆事件時間取最晚（`cxThread.active`）；整個 sessions 列一次時也記大小，變大了就收（續聊修改時間很舊的舊對話）。
  1.19.2（外部審查）兩個漏洞：
  (1) 兩次整個列一次（15 秒）之間開始又完成的一輪，第一次讀到就已經完成，被 State 當成「程式剛啟動時看到的舊完成」不亮、不算統計 →
  每個對話記 `liveFrom`（上次列資料夾的時間 - 2 秒；啟動時 = 啟動那一刻），完成事件時間在它之後 = `finLive`，Item 帶不公開欄位 `freshFin`，
  State 只在項目第一次出現時看它（照樣亮燈、統計秒數用紀錄的開始到完成）。跟畫面去重（`cxUITurn`）：畫面已經看到這一輪完成 → 不再算；
  畫面還停在這一輪的生成中（視窗隱藏、畫面比紀錄晚）→ 配對、由紀錄亮完成。已知邊界：畫面完成後 15 秒內切到別的 ChatGPT 對話又跑完一輪，可能多算一次。
  (2) AIMonitor 重開時修改時間很舊、正在生成的舊對話找不到（第一次列沒有上次大小可比；而且以前「太久沒動靜就丟」排在讀檔之前，讀到事件前就被刪）→
  只在啟動後第一次整個列一次時，對還沒追蹤的舊檔讀結尾 8 KB（最後一行太長才 64 KB，`cxPeekLast`）取最後一行時間，cxStale（30 分鐘）內才收、用它當最後動靜；「丟掉」改成讀完才判斷。
  實測 43 個紀錄檔：啟動第一次掃描約 5 → 7 ms，之後每 15 秒仍約 2 ms。限制（以前就有）：重開時這一輪已經寫超過 256 KB 的話讀不到 task_started，不會亮生成中。
  紀錄檔被 Codex 開著，PowerShell 的 `[IO.File]::ReadLines` 會說被占用，Go 的 os.Open / Get-Content 可以讀
  1.19.4：
  (1) **定時任務**：`task_started` 的 `turn_attribution.turn_trigger` 是誰開始這一輪（`composer` = 你送的、`automation_heartbeat_scheduled` = 定時、`remote_ios` = 手機）。
  `automation` 開頭的那一輪不亮燈、不算統計，只有等你核准時亮黃燈（定時任務跑得勤時會佔掉統計的大部分）。看的是輪次不是對話（`cxThread.auto`）：
  同一個對話你自己送的照常亮，還沒看的完成也不會被定時的那輪熄掉。配對照樣要做，只是不送出：直接丟掉 cx 項目的話，畫面側邊欄的「處理中」會接手亮燈。
  (2) **匯入的舊對話**：Codex App 會把別處的對話搬進來（`turn_id` = `external-import-turn-N`），事件時間是匯入那一刻、輪次是以前的 → 整個略過。1.19.2 的 `finLive` 看事件時間，把它們當成剛完成（一次亮 5 顆）。
  (3) `Desktop` 只認 `codex…desktop`：Orca 開的 Codex 是 `orca_desktop`，以前含 desktop 就算、被拿去跟 ChatGPT 的畫面配對。Codex CLI 現在跟 Claude Code 一樣，終端機在前景就算正在看。
