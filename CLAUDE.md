# AI 狀態指示燈（AIMonitor）— 給 Claude Code 的專案說明

使用者用繁體中文溝通，回覆、程式註解、UI 文字都用繁體中文（螢幕上的字型只有英文，螢幕字串用英文大寫）。
平台：Windows。使用者會把螢幕插在 USB 上實測，改完可以直接燒錄、執行驗證。

## 這是什麼

圓形螢幕透過 USB 序列埠，顯示 Claude / ChatGPT / Gemini 的生成狀態（外圈燈號）與額度用量。電腦端是單一執行檔 `AIMonitor.exe`。
支援兩種螢幕（同一份韌體原始碼，依編譯目標自動選，`config.h`），可以同時接好幾塊，內容一樣：
- `c3`：ESP32-2424S012N（ESP32-C3、GC9A01 1.28 吋 240×240 LCD，無觸控）
- `s3a175`：Waveshare ESP32-S3-Touch-AMOLED-1.75（ESP32-S3R8、CO5300 1.75 吋 466×466 AMOLED，QSPI；有用觸控 CST9217、陀螺儀 QMI8658、雙麥克風 ES7210（選用的 USB 麥克風）；電池 / 喇叭沒用到）

- 外圈狀態燈：生成中綠色慢呼吸、完成綠燈恆亮（不要白閃）、需審核黃色快呼吸、錯誤紅色雙閃、待命暗灰
- 額度環：5 小時額度，下方留 56° 開口，從開口左側順時針增加；每週額度只顯示文字
- 頁面（BOOT 短按；AMOLED 左右滑，使用者的 AMOLED 裝在殼裡、按不到 BOOT 鍵）：狀態 → 額度詳細 → 今日統計 → 時鐘；長按 0.7 秒（或按住螢幕不動）= 全部標為已讀
- 風格：Apple 深色、純黑底、Inter 字型。**使用者試過液態玻璃風格，覺得太花，已改回，不要再加花俏背景**

## 目錄

```
firmware/aimon/aimon.ino   韌體主程式（序列埠協定、BOOT 鍵、分條重畫 + 60fps 外環）
firmware/aimon/ui.h        所有畫面（韌體與 preview 共用）；照 240 設計，S() / SI() 等比例放大到 LCD_W
firmware/aimon/fonts.h     由 firmware/tools/fontgen.py 產生（Inter，SIL OFL；授權全文 firmware/tools/fonts/OFL.txt，散布字型要一起附上）
firmware/aimon/fonts466.h  AMOLED 用的放大字型（`fontgen.py 466`）
firmware/aimon/config.h    兩種板子的腳位、亮度（`#if CONFIG_IDF_TARGET_ESP32S3`）
firmware/aimon/sensors.h   AMOLED 的觸控、陀螺儀（I2C）
firmware/aimon/mic.h       AMOLED 的 USB 麥克風（ES7210 + I2S + 自訂 UAC1 class driver，執行中切 TinyUSB）
firmware/aimon/anim.h      AMOLED 的自訂動畫（取代主畫面的 Clawd；FFat 存檔、PSRAM 播放、收電腦傳來的原始畫格）
firmware/aimon/wifi.h      AMOLED 的 WiFi（掃描、連線、TCP 47323 + 配對金鑰、mDNS aimon-<id 後 6 碼>.local）；1.28 吋不做
firmware/tools/mic-off.ps1 燒錄前讓麥克風模式的 AMOLED 重開回 hwcdc，輸出新的 COM 埠
firmware/aimon/logos.h     三家官方 LOGO 的小圖（今日統計頁）與大圖（主畫面取代 AI 名稱，AMOLED 的 Claude 仍是 Clawd），由 firmware/tools/logogen.py 從 windows/ui.js 的 LOGOS 產生（需要 pip install resvg-py pillow）；使用者要官方 LOGO，不要自己畫
firmware/preview/          把 ui.h 渲染成 README 的預覽圖片：build-preview.ps1（zig 編譯，win/ 是不需要 SDL 的平台替身，compose/ 合成圖片）→ docs/images/（用 AMOLED 466 的畫面、透明背景加機身邊框；狀態圖用 Claude，ais.png 是三家 AI 各一張）
windows/                   Go 程式（Windows only，WebView2）
  main_windows.go          進入點、設定、序列埠連線（每個埠一條，runScreen）、指令（onCmd）、狀態 JSON（uiStatusJSON）
  state.go                 偵測結果 → 送給螢幕的 Frame（可跨平台測試）
  monitor.ps1              UI Automation 偵測桌面 App（Claude / ChatGPT / Gemini）與 Claude for Sheets 的「停止」「允許」按鈕
  ext.go / ext_windows.go  網頁版：收「AIMonitor 網頁偵測」擴充功能送來的分頁狀態（127.0.0.1:47322/ext）
  extension/               那個擴充功能（MV3，embed 進 exe，啟動時解開到 %LOCALAPPDATA%\AIMonitor\extension 讓使用者載入）
  providers.js / providers_windows.go   ChatGPT（wham/usage）與 Gemini（gemini.google.com/usage）用量
  ui.js                    設定視窗（注入到 claude.ai 頁面上畫出來，因為要用 claude.ai 的登入 cookie 讀 Claude 用量）
  claudecode*.go           Claude Code hooks（http hook → 127.0.0.1:47322/cc）
  claudechat*.go           Claude App 一般聊天的伺服器狀態（ui.js `__aimonConv` 讀 claude.ai 對話列表 → 併進偵測結果，見 docs/notes/claude-detect.md）
  anim.go / anim_windows.go   自訂動畫：動畫庫（%LOCALAPPDATA%\AIMonitor\anims，<id>.raw + <id>.json）、ffmpeg 轉檔、選檔視窗、傳給螢幕（serveScreen 裡的 animMaybeUpload）
  wifi.go / wifiscreen_windows.go   螢幕的 WiFi：設定指令（wscan / wifi / wforget）、沒插 USB 時用 TCP 連到螢幕（跟 USB 共用 serveScreen）
  codex.go                 Codex 對話紀錄（~/.codex/sessions 的 rollout-*.jsonl）→ cx:<id> 項目，跟 ChatGPT App 畫面項目配對去重
  orca.go / orca_windows.go   Orca（使用者主要在這裡跑 Claude Code / Codex，但不是每個人都用）：問它你正在看哪個工作區、裡面的 Google CLI（Antigravity / Gemini CLI）狀態
  stall.go                 偵測程式（monitor.ps1）太久沒輸出就重開
  portrescue.go            哪些序列埠不碰、卡住時要不要自動重置（可跨平台測試）
  fileutil.go              `writeFileAtomic`（先寫暫存檔再改名），settings.json / stats.json 用
  reminder.go / notify_windows.go   額度重置提醒 + Windows Toast
  quotahist.go             額度歷史（quotahist.json，7 天；數字變了才記、沒變每 10 分鐘一點），統計分頁的額度曲線（`aimonQuotaHist`，只在那頁開著時每分鐘讀一次）
  stats.go                 今日統計（stats.json，保留 7 天）；`Week()` 回傳複製的 map（設定視窗解鎖後才編 JSON，共用會並行讀寫、整個程式當掉）
  tray_windows.go          系統匣圖示
  appupdate.go / appupdate_windows.go   電腦端新版檢查（GitHub releases/latest）與一鍵更新（下載 + SHA256 驗證；可跨平台的部分有 go test）
  flasher.go / fwupdate_windows.go  一鍵更新韌體（ESP32 ROM 燒錄協定，只寫 0x10000 的 app；先確認晶片跟韌體相符；S3 寫完再清 otadata）
  fwtarget.go              韌體更新 / 失敗後重試要燒哪一塊螢幕（可跨平台測試）
  fwgate.go                燒錄、程式更新、結束程式的互斥，更新中的埠保留（可跨平台測試）
  ota.go                   經 WiFi 更新 AMOLED 的韌體（協定在 docs/notes/wifi-ota.md；螢幕端 wifi.h `wifiOta`）
  fw/aimon-<hw>.bin, fw/version.txt  內建到 exe 的兩種韌體（c3 / s3a175，build.ps1 會自動更新）
enclosure/                 3D 列印外殼（使用者自己用 SolidWorks 畫，設計中），每種螢幕一個資料夾：
  lcd128/ amoled175/       原始檔、export/ 匯出檔、reference/ 板子參考模型（amoled175 是 Waveshare 官方 STEP，公開；lcd128 的來源不明，.gitignore 排除）
extension-mac-legacy/      舊的 Chrome 擴充功能（Mac 選用，直接連 USB，已不維護；Windows 的是 windows/extension/）。以前叫 extension/，容易跟 windows/extension/ 搞混才改名
.github/workflows/test.yml 每次 push / PR 在 GitHub Actions（Linux）跑 `go vet` + `go test`：只編得到非 *_windows.go 的檔案，新的可測邏輯放在沒有 build tag 的檔案
```

## 建置（Windows，PowerShell）

一次性安裝：
- Go 1.22+：`winget install GoLang.Go`
- arduino-cli：`winget install ArduinoSA.CLI`，然後
  ```
  arduino-cli core update-index --additional-urls https://espressif.github.io/arduino-esp32/package_esp32_index.json
  arduino-cli core install esp32:esp32@2.0.9 --additional-urls https://espressif.github.io/arduino-esp32/package_esp32_index.json
  arduino-cli lib install LovyanGFX@1.2.33 ArduinoJson@7.4.2
  ```

日常：
- `./build.ps1`：編譯兩種韌體（`build/firmware/<hw>/`）→ 更新 `windows/fw/` 與 `firmware/aimon-usb-*.bin` → 測試並編譯 `windows/AIMonitor.exe`
- `./build.ps1 -Flash COM5`：另外直接把韌體燒進螢幕，用 esptool chip_id 自動判斷種類（或 `-Board s3a175`）。先在 AIMonitor 系統匣按「結束程式」，否則序列埠被占用。
- 只改電腦端：`cd windows; go test ./...; go build -trimpath -ldflags "-H windowsgui -s -w" -o AIMonitor.exe .`
- 升版、燒錄、安裝、發佈照 `release` skill 做。發佈前一定要使用者同意

## 版本規則（改了就要升版）

- 韌體：`firmware/aimon/aimon.ino` 的 `FW_VERSION`。電腦端會比對 `fw/version.txt`，不同就顯示「可更新」
- 電腦端：`windows/main_windows.go` 的 `const version`
- 目前：AIMonitor 1.19.9、韌體 1.13.0（兩種螢幕共用版本號）

## 序列埠協定（115200，每行一個 JSON）

電腦 → 螢幕：`{ai, st, msg, p5, pw, red, r5, rw, age, now, tz, saver, ss, bri, rot, arot, led, mic, mg, o:[[ai,st]], d:[[ai,次數,秒]], note, nk}`（`note` 只送目前主畫面那家 AI 的重置提醒（別家的不顯示：以前字前面加名字，太長被截成「CHATGPT 5H RESETS ...」，試過放小 LOGO 使用者覺得太複雜）；`saver` = 螢幕保護分鐘數，`ss` = 秒數（設定視窗的「30 秒」：送 `saver:1, ss:30`，韌體 1.10.47 起有 ss 就用它，舊韌體當 1 分鐘）；`red` = 額度幾 % 以上變紅，0 = 不變紅，沒送 = 90；`led` = 外接 WS2812 亮度 0-100；`arot` = 1 時有陀螺儀的螢幕自動轉向、不理 `rot`；`mic` 只送給 s3a175：1 = 切成 USB 麥克風、0 = 重開回 hwcdc，也可以單獨一行 `{"mic":0}`；`mg` = 麥克風增益 0-14，ES7210 的暫存器值，10 = 30 dB）
WiFi（只有 AMOLED，韌體 1.11.0 起）：`{"wscan":1}` → 螢幕回 `{"wscan":[[ssid,rssi,0 開放|1 密碼|2 企業版],...]}`（失敗加 `"err":1`）；`{"wset":{"s","p","k"}}` 存進 NVS 並連線（`s` 空白 = 忘記）；
螢幕回 `{"wst":{"st":0 沒設定|1 連線中|2 已連線|3 密碼可能不對|4 找不到,"ssid","ip","rssi","r"}}`（回 hello 後、狀態變了時送）。WiFi 的 TCP 連線第一行要是 `{"auth":"<配對金鑰>"}`（回 `{"auth":1}`），不對就斷線
自訂動畫（只有 AMOLED）：畫面的 `av` = 要顯示哪一份（CRC32，0 = Clawd），hello 回 `"av"` = 螢幕上存的那份。不一樣就傳：`{"anim":{"w":140,"h":114,"n","ms","crc","len"}}` → 螢幕回 `{"anim":"rdy"}`（第一次要格式化 FFat，可能十幾秒），
之後這條連線改收 `len` 個位元組的原始 RGB565（不是 JSON），每 16 KB 回 `{"ak":已收}`，電腦收到才送下一段（hwcdc 的接收緩衝滿了會直接丟資料，所以 AMOLED 的 `Serial.setRxBufferSize` 是 24 KB）；收完驗 CRC32 回 `{"anim":"ok","crc","saved"}` 或 `{"anim":"bad","why":"size|mem|crc"}`；5 秒沒資料就放棄、回去收 JSON
螢幕 → 電腦：`{"aimon":2,"fw":"x.y.z","hw":"c3|s3a175","id":"晶片 MAC","up":開機秒數,"loop":最長迴圈ms,"strip":最長一條重畫ms,"bad":解析失敗行數,"long":過長丟掉行數,"heap":剩餘記憶體,"gen":Generating 的光兩次更新最長間隔 ms,"full":整張重畫次數}`（回應 `{"hello":1}`，最長值回報後歸零；AMOLED 另有 `"te"` TE 脈衝數、`"ring"` 最長一格外環 ms、`"push"` 最長一次整張送出 ms（只算 SPI）、`"prep"` 送出前準備 ms（外環、轉向）、`"fb"` 整張緩衝、`"tp"` / `"imu"` 有沒有找到觸控 / 陀螺儀、`"arot"`、`"rot"` 目前方向、`"acc"` 加速度（8192 = 1 g）、`"roam"` 螢幕保護的 Clawd 兩步之間最長 ms（正常 50）、`"mic"` 麥克風模式中、`"micx"` 上次在麥克風模式下當機（這次不進）、`"mpk"` / `"mgap"` / `"mms"` 麥克風送了幾包（正常每秒約 1000）/ 兩包最長間隔 ms / 錯過幾包、`"mg"` 目前的麥克風增益、`"mfx"` 補回幾次 USB 中斷遮罩（見 docs/notes/mic.md）、`"vgn"` / `"vgi"` / `"vgt"` 說話光暈更新幾次 / 最長間隔 ms / 最長一次 ms、`"ps"` / `"psb"` PSRAM 剩多少 / 最大一塊 KB（韌體 1.13.0 起，AIMonitor 紀錄的 screen load 那行）；韌體 1.9.0 前沒有 `hw` = c3；`id` 韌體 1.10.6 起才有）、`{"ev":"btn"}`（長按 BOOT）

## 主燈規則

- 主燈規則（state.go `rank`）：「你沒看到的事」優先——背景需審核 > 正在看的需審核 > 背景錯誤 > 背景完成 >
  背景生成中 > 正在看的生成中 > 背景完成（1 分鐘後降到這裡）> 看過的錯誤 / 完成（8 秒）> 待機。**不跳 Windows 通知**（使用者不要，已移除）。
  正在看的是另一個 AI 時，主燈跟著你看的 AI（需審核、錯誤除外）。
  跟著你看的 AI 時用那家 AI 裡最需要注意的一項，不是畫面上那一項：以前 Codex 剛在背景完成、你在 Claude App 看著待機的對話、另一個 Claude Code 對話在跑時，主燈變成 Claude 待機、在跑的變小圓點（呼吸燈不亮，1.14.0 修）。
  可能同時看著兩家（Orca 工作區裡有 Claude Code 也有 Codex，都算正在看）：主燈已經是其中一家就不換，不是的話用這兩家裡最需要注意的一項；`lastView` 記螢幕顯示的那家。
  以前看到另一家就換過去、再被 `lastView` 換回待命的 Claude，背景有 Claude 在跑時主燈是待命（1.19.5 修）。
  看著的兩家都待命時也留在上次那家（1.19.8；以前 Claude 的綠燈一熄，終端機裡沒跑過的 Codex 對話會把主畫面搶走）。
  大家都待命、你切到別的程式 / 網站時，主畫面留在你最後看的 AI（`State.lastView`）：以前同分時照名稱排，`app:chatgpt` 在 `app:claude` 前面，一點別的視窗就跳成 GPT（1.13.32 修）

## 改之前先讀（踩過的坑）

細節在 `docs/notes/`，都是實測結果和試過不行的做法。**動到哪一塊就先讀那一份**，不用全讀：

| 要改的東西 | 先讀 |
|---|---|
| 螢幕畫面、外環、額度環、轉場、觸控、自動轉向、Clawd、自訂動畫 | `docs/notes/display.md` |
| USB 麥克風、說話光暈 | `docs/notes/mic.md` |
| WiFi 連線、經 WiFi 更新韌體 | `docs/notes/wifi-ota.md` |
| 序列埠、多塊螢幕、USB 燒錄、一鍵更新、外接 LED；螢幕 Disconnected 或全黑 | `docs/notes/screens-firmware.md`（動到 AMOLED 的更新再加 `wifi-ota.md`） |
| Claude App、Claude Code 的燈號 | `docs/notes/claude-detect.md` |
| ChatGPT App、Codex 的燈號 | `docs/notes/chatgpt-codex.md` |
| 網頁擴充功能、Orca、Gemini 桌面版、Claude for Sheets | `docs/notes/web-orca-gemini.md` |
| 額度、用量統計、重置提醒、背景 WebView | `docs/notes/quota.md` |
| 設定視窗、開機啟動、自動更新、建置、合併偵測結果（`applyScan`）、看紀錄追查燈號 | `docs/notes/app.md` |
| 還沒做的提案 | `docs/notes/backlog.md` |

新踩到的坑寫進對應那一份，不要寫回這裡。這裡只放下面兩種：使用者明講的喜好，和違反就會壞掉的規則。

## 使用者明講過的（不要改回去）

- **不猜狀態**：沒有可靠訊號就不亮燈，不要用「先當作還在跑」這類推測。現有的伺服器補位（`claudechat.go`）和幾秒的去抖不是猜，要留著。
- 燈號變化和新版更新都**不跳 Windows 通知**（額度重置提醒除外）。
- Codex 定時任務的那一輪不亮燈、不算統計，只有等你核准時亮黃燈。
- 沒有額度資料時顯示 `--`，不要改成顯示經過時間。
- 螢幕底部的提醒只顯示主畫面那一家的，不加 AI 名稱或小 LOGO，不出現被截斷的字：放不下就跟 WEEK 換行，再放不下只留放得下的完整單字（不加「…」、不拆兩行）。
- 點一下螢幕只叫醒螢幕保護，不換頁。字離圓環要留空隙（至少 5 設計像素）。
- AMOLED 換 AI 用淡出淡入，滑動或按 BOOT 換頁用滑的，不要改回硬切。在狀態頁換 AI 時，額度數字從上一家捲到這一家。
- 設定視窗要極簡：不要加回卡片外框、陰影、漸層、膠囊按鈕、「·」「●」裝飾、大標題列。
- 先不做：WiFi 麥克風、Fable 用量、Claude Duet 額度、ChatGPT 的 Dot、額度跨過門檻當下提醒。

## 違反就會壞掉的

- 燒錄**不要送 FLASH_END(1)**，寫完用 `rebootToApp`；Windows 改 RTS 之後要再設一次 DTR 才會送出。少一樣螢幕都會卡在全黑。
- 一鍵更新只燒已回應 hello 的螢幕（唯一例外：擦到一半失敗的那塊按「再試一次」，擦除前要核對晶片 MAC），依 `hw` 選韌體，擦除前核對 ROM 的晶片 ID。COM 埠會變，不能當成螢幕的身分，重試前先確認是同一塊。
- 1.28 吋的外環不要跟著 sprite 一起推。C3 沒有 FPU，每像素運算用整數。
- AMOLED 直接寫螢幕的 x、y、寬、高都要是偶數，每次寫入要超過 64 位元組，不開 DMA，否則會畫壞。方向不用面板的硬體旋轉。
- 經 `g_rotBuf` 送的區塊（`pushRect`、`redrawRect`）最多 `W × BAND_H` 個像素，大的要分段；整張畫面走 `pushFrame`，不受此限。
- 麥克風開關不要存 NVS，`enableReboot(false)` 不能拿掉，ES7210 的 I2C 寫入要 ≤ 50 kHz。
- S3 的一鍵更新只寫 app0，寫完要清 otadata，否則從 app1 開機的螢幕還是跑舊版（完整映像和 arduino-cli 會自己寫 boot_app0，不用）。
- WiFi 更新的新版要等第一次回 hello 才確認有效，`verifyRollbackLater()` 不能拿掉，否則壞掉的新版不會自動退回。
- 合併偵測結果和套用要在同一把鎖裡做完（`applyScan`），否則同一次完成會算兩次。
- 沒回過 hello 的埠不要一直重置，可能是使用者的另一塊 ESP32。
- 建立 WebView2 視窗都用 `newWebView`。背景視窗的頁面不能 await Go 的綁定函式。
- `ui.js` 的外來字串進 `innerHTML` 前要過 `H()`；介面顏色用 CSS 變數，不寫死色碼（官方 LOGO 的 SVG 例外：ChatGPT 的原始碼要保持白色，`logogen.py` 靠它產生螢幕圖）；`render()` 每秒重建，不加進場動畫。
- `Read-Claude` 的元素用 `.Cached` 讀，不要用 `.Current`。
- 公開專案：exe 用 `-trimpath`、韌體用 `-fmacro-prefix-map` 編譯，不帶本機路徑；紀錄和額度原文不寫入 email、帳號 ID、對話內容（背景聊天的標題只留在本機紀錄）。exe 不進版控。
