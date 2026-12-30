# 電腦端程式、設定視窗與建置

改 `ui.js`、`main_windows.go`、`appupdate*.go`、開機啟動或建置方式前先讀。升版、燒錄、發佈的步驟在 `release` skill。

## 設定視窗

- （設定視窗的顏色：額度長條、今日統計、7 天圖、額度曲線都用各家品牌色 `BRAND`（跟韌體 BRANDS 同色），每週 / 長週期同色調淡、到 `remindAt` 門檻變紅；額度卡片的提示框叫 `.rtip`，`.qtip` 是額度曲線的，撞名過）
- （設定視窗有淺色 / 深色兩套（1.15.0，右上角按鈕或設定分頁「外觀」，記在 localStorage `aimonTheme`，預設深色）：顏色全用 CSS 變數（`--card` `--fg` `--gpt` 等），**不要再寫死色碼**；
  SVG 的 stroke / fill 屬性不吃 `var()`，要寫在 style。ChatGPT 的 LOGO 在 ui.js 執行時才改成 `fill:var(--gpt)`，原始碼保持白色（logogen.py 從那裡產生螢幕的 LOGO）。）
- （版面 1.19.5 重做，極簡的直式版：純白 / 近黑平面、細線分區，**不要加回**卡片外框、陰影、漸層、膠囊按鈕、「·」「●」裝飾、大標題列。
  狀態分頁：最上面寫「螢幕顯示 X」（沒接螢幕 = 螢幕未連線），下面每家一列 = 燈 + 官方 LOGO + 名稱 + 狀態，右邊兩個週期各有百分比、長條、重置時刻（不是倒數）；對話清單預設展開。
  設定分頁分四組 `details.group`，預設只展開「螢幕」。淺色主題的燈用 `.dot` 自己的鮮豔顏色，`--yel` 等是給文字用的深色（黃色當燈會變咖啡色）。
  `render()` 每秒重建清單與按鈕：不要加進場動畫，鍵盤焦點由 render 開頭 / 結尾記住再放回去）

## 啟動、更新與 WebView

- 開機自動執行：關掉時記在 settings.json `noAutostart`，啟動 / 更新時看到就不再寫登錄的 Run（1.13.33 以前每次啟動都加回去，關了也沒用）。
  從舊版升上來時沒有這個欄位：已經裝過（有 settings.json，或沒有 settings.json 但已有裝好的 AIMonitor.exe——舊版沒改過設定就不會產生這個檔）、Run 裡又沒有 = 上次執行時關掉了，啟動時補記（`autostartOff`，這時 settings 還沒讀，直接看檔案）
- 更新：從專案資料夾啟動新版、取代執行中的舊版時加 `--updated`，安靜換掉不開設定視窗；第一次安裝或舊版沒在跑才 `--welcome` 開視窗
- 電腦端自動更新（1.12.0 起，appupdate*.go）：啟動 20 秒後、之後每天一次讀 `api.github.com/repos/Eggisgood69/AIMonitor/releases/latest`
  （失敗一小時後再試；只送 `User-Agent: AIMonitor/<版本>`）。有新版只在設定視窗上方、系統匣 tooltip / 右鍵選單、螢幕的時鐘頁（`upd`，1.19.19）提示，**不跳通知**，按了才更新。
  下載到 `%LOCALAPPDATA%\AIMonitor\update\<版本>\`，比對 Release 的 `AIMonitor.exe.sha256`（`<hash>  AIMonitor.exe`），通過才從那裡啟動新版 →
  走上面的取代流程（新版啟動後刪掉 update 資料夾）；一分鐘內沒被新版結束就顯示「新版沒有啟動成功」。
  設定 `noUpdateCheck`（設定分頁「檢查更新」開關）= 完全不連 GitHub。只認非草稿、非預先發行、tag 是 `v<x.y.z>`、附了這兩個檔案的 Release
- 建立 WebView2 視窗都要用 `newWebView`（main_windows.go，建立期間暫停 GC）：go-webview2 把資料夾路徑的指標轉成 uint64 交給從記憶體載入的 DLL，GC 看不到。
  2026-11-09 發生過一次：`%LOCALAPPDATA%\AIMonitor` 多了一個亂碼資料夾（名稱是當時正在讀的 Claude 紀錄），等於全新的瀏覽器、全部變成沒登入。原因是從那個資料夾推斷的，沒有重現
- 合併偵測結果與套用要一次鎖著做完（`applyScan`）：畫面偵測、hook、擴充功能各自掃描，沒鎖的話舊結果晚到、同一次完成算兩次
- 送畫面也要一次做完（`pushMu`，1.19.8）：好幾個 goroutine 同時送時，先算好的舊畫面可能晚送出，螢幕閃回上一個狀態
- 偵測程式 = 同一個 AIMonitor.exe 用 `-scan` 開的另一個行程（工作管理員會看到兩個 AIMonitor，1.19.15）。規則在 scan.go（不碰 Windows，有測試）、讀畫面在 uia_windows.go、每秒一次的迴圈在 scan_windows.go：
  - 以前是 PowerShell（monitor.ps1）＋ .NET 的 UI Automation：**每拿回一個元素漏約 0.2 KB，GC、逐個 Dispose、換 MTA 都收不回來**，每秒讀幾百個，2026-12-29 發現時開 20 小時吃掉 4.8 GB。
    只拿屬性不拿元素（`AutomationElementMode.None`）不漏；直接呼叫 COM 的 UI Automation、用完 Release 也不漏，還快三倍 → 改成後者。不要再用 .NET 那套長時間讀畫面
  - COM 物件傳位址要直接寫在 `call(…)` 的參數裡（`//go:uintptrescapes`），先存成 uintptr 變數的話 Go 可能把它搬走。掃描不能用主執行緒：go-webview2 載入時已經把它設成 STA
  - 主程式結束它一定要跟著結束（`killWithParent` 的 Job + `exitWithParent`）：占住 exe 的話更新換不掉檔案
  - 更新換檔用 `os.Rename` 直接取代、失敗就重試，**不要先刪舊的**：換不成時原本能用的那份就沒了
  - UI Automation 初始化失敗：送一行 `uia:false` 後結束，主程式不拿它更新燈號（那不是「畫面上什麼都沒有」），過一會兒再開；一直失敗就越等越久，最多 1 分鐘（`monRestartWait`）
  - 記憶體保險（monmem.go）：超過 200 MB 寫紀錄、沒事時重開；超過 600 MB 直接重開。記住的隱藏視窗用 `-wins` 交給下一個
- 讀某個 App 的畫面時可能整個卡住（不結束、也不輸出），三家桌面 App 的燈會停在最後一刻 → 1 分鐘沒輸出就結束它重開（`stallWatch`，1.19.8）
- 追查燈號看紀錄：`frame:` 只記主燈顏色，`lights:`（state.go `Lights`）記每個沒在待命的項目「key=狀態」，`*` = 正在看；
  背景聊天的 key 含對話標題，只記前 6 個字（`logKey`，1.19.15）；ChatGPT App 的背景聊天只有編號，沒有標題

## 建置

- 並行問題用 `go test -race`：要 64 位元 gcc（`winget install BrechtSanders.WinLibs.POSIX.UCRT`；PATH 上的 `C:\MinGW` 是 32 位元，會說 `64-bit mode not compiled in`），
  跑之前設 `$env:CC` 指到 WinLibs 的 `mingw64\bin\gcc.exe`、`$env:CGO_ENABLED="1"`（`.rsrc merge failure` 警告可以不管）
- 雙擊新的 AIMonitor.exe 會自動取代執行中的舊版並安裝到 `%LOCALAPPDATA%\AIMonitor`
- **exe 不進版控**（.gitignore，1.13.0 之後）：以前每版 commit 10 MB 的 exe，repo 漲到 155 MB。exe 只放在 Release；`windows/fw/*` 與 `firmware/aimon-usb-*.bin` 照樣 commit（exe 編譯時內嵌、第一次燒錄要用）
- 公開專案：exe 一定要用 `-trimpath` 編譯（否則會內嵌 `C:/Users/<使用者>/go/...` 路徑）；紀錄 / 額度原文不要寫入 email、帳號 ID；額度原文只留認得的欄位和字（ChatGPT `quotaFields`、Gemini `usageWords`，1.19.15）：遮掉「看起來像帳號的」會漏（回應被截斷、多包一層引號），Gemini 的是畫面上的文字、可能連側邊欄的對話標題一起讀到。Claude 額度讀取失敗只記狀態碼。
  韌體同理：Arduino 核心的 `__FILE__` 會留下 `C:\Users\<使用者>\AppData\...`，build.ps1 用 `-fmacro-prefix-map` 換成 `~`，
  編完檢查韌體檔裡還有路徑就 `--clean` 重編（舊的編譯快取不會因為參數改了就重編）
- go.mod 用 `replace golang.org/x/sys => github.com/golang/sys`（原開發環境擋 golang.org，在你的電腦上也能正常用）
