# AI 狀態指示燈（AIMonitor）— 給所有 AI 的共同專案規則

使用者用繁體中文溝通，回覆、程式註解、UI 文字都用繁體中文（螢幕上的字型只有英文，螢幕字串用英文大寫）。
平台：Windows。使用者會把螢幕插在 USB 上實測，改完可以直接燒錄、執行驗證。

## 共同規則（每個 AI 都照這份）

- **這份是唯一的專案規則**：Codex、Antigravity / Gemini CLI 直接讀，Claude Code 由 `CLAUDE.md` 的 `@AGENTS.md` 引用。要改規則只改這裡，不要另外建各家自己的複本。
- 用繁體中文（台灣用語）回覆，先講結論、用白話、保持精簡；出錯、沒做完、有風險的事一定要講。
- **commit、push、發 Release 每次都要使用者同意。**
- 升版、建置、燒錄、安裝、發佈照 `.claude/skills/release/SKILL.md` 做（一般的說明文件，哪個 AI 都能讀）。建置成功後自己安裝、燒錄，再請使用者看螢幕確認。
- 動手前先 `git fetch` 比對 `origin/main`，並看 `git status`：可能有別的 AI 或別的工作區還沒 commit 的改動，不是自己改的不要動、不要還原。
- push 前把 `README.md` 和這份更新成跟程式一致；push 後等 GitHub Actions 通過才能發版。
- 這是公開專案：密碼、金鑰、email、帳號 ID、含使用者名稱的本機路徑都不能寫進檔案、紀錄、commit 或圖片。

## 這是什麼

圓形螢幕透過 USB 序列埠，顯示 Claude / ChatGPT / Gemini 的生成狀態（外圈燈號）與額度用量。電腦端是單一執行檔 `AIMonitor.exe`。
支援兩種螢幕（同一份韌體原始碼，依編譯目標自動選，`config.h`），可以同時接好幾塊，內容一樣：
- `c3`：ESP32-2424S012N（ESP32-C3、GC9A01 1.28 吋 240×240 LCD，無觸控）
- `s3a175`：Waveshare ESP32-S3-Touch-AMOLED-1.75（ESP32-S3R8、CO5300 1.75 吋 466×466 AMOLED，QSPI；有用觸控 CST9217、陀螺儀 QMI8658、雙麥克風 ES7210（選用的 USB 麥克風）；電池 / 喇叭沒用到）

- 外圈狀態燈：生成中綠色慢呼吸、完成綠燈恆亮（不要白閃）、需審核黃色快呼吸、錯誤紅色雙閃、待命暗灰
- 額度環：5 小時額度，下方留 56° 開口，從開口左側順時針增加；每週額度只顯示文字（只有每週額度的方案例外：大字和環改用每週的）
- 頁面（BOOT 短按；AMOLED 左右滑，使用者的 AMOLED 裝在殼裡、按不到 BOOT 鍵）：狀態 → 額度詳細 → 今日統計 → 時鐘；長按 0.7 秒（或按住螢幕不動）= 全部標為已讀
- 風格：Apple 深色、純黑底、Inter 字型。**使用者試過液態玻璃風格，覺得太花，已改回，不要再加花俏背景**

## 檔案地圖

找檔案先看這裡，每個檔案的細節在各資料夾的 `README.md`。換版本、搬資料夾、新增主要檔案時同一次更新；跟實際檔案不符時以檔案為準，並修正這裡。

| 要做什麼 | 去哪裡 |
|---|---|
| 電腦端程式（Go，Windows、WebView2） | `windows/`，檔案說明在 `windows/README.md` |
| 主燈亮什麼、顯示哪一家 | `windows/state.go`（規則在下面「主燈規則」） |
| 桌面 App 偵測 | `windows/monitor.ps1`、`claudechat*.go`、`applog.go` |
| Claude Code / Codex / Orca 偵測 | `windows/claudecode*.go`、`codex.go`、`orca*.go` |
| 網頁版偵測 | `windows/ext*.go`、`windows/extension/`（現用的瀏覽器擴充功能） |
| 額度 | `windows/ui.js`（Claude）、`providers*`、`chatgpt.go`、`agy*.go`（Antigravity CLI） |
| 設定視窗 | `windows/ui.js`、`main_windows.go` |
| 連螢幕、更新韌體 | `windows/serial_windows.go`、`wifi*.go`、`flasher.go`、`fw*.go`、`ota.go` |
| 韌體（兩種螢幕共用） | `firmware/aimon/`，檔案說明在 `firmware/README.md`；畫面在 `ui.h` |
| README 預覽圖 | `firmware/preview/build-preview.ps1` → `docs/images/` |
| 3D 列印外殼（使用者自己用 SolidWorks 畫） | `enclosure/README.md` |
| 建置、發版 | `build.ps1`、`.claude/skills/release/SKILL.md` |
| 踩過的坑、還沒做的提案 | `docs/notes/`（該讀哪份看下面「改之前先讀」） |
| 自動測試 | `.github/workflows/test.yml`（Linux 跑 `go vet` + `go test`） |

第一輪搜尋先跳過：
- 自動產生、**現用不能刪也不要手改**：`firmware/aimon/fonts.h`、`fonts466.h`、`logos.h`（由 `firmware/tools/` 產生）、`windows/fw/`、`firmware/aimon-usb-*.bin`（由 `build.ps1` 產生）、`windows/rsrc_windows_amd64.syso`（圖示）、`build/`（不進版控）
- 舊版：`extension-mac-legacy/`（Mac 用的舊擴充功能，現用程式沒有引用、已不維護，不要跟 `windows/extension/` 搞混）
- 沒有人引用的舊檔：`firmware/platformio.ini`（只有 1.28 吋，現在用 `build.ps1` 編譯）、`icon-preview.png`
- `docs/images/release-*.png`：各版 Release 說明的附圖，`release-1.19.5.png` 首頁 `README.md` 還在用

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

## 版本規則（改了就要升版）

- 韌體：`firmware/aimon/aimon.ino` 的 `FW_VERSION`。電腦端會比對 `fw/version.txt`，不同就顯示「可更新」
- 電腦端：`windows/main_windows.go` 的 `const version`
- 目前：AIMonitor 1.19.12、韌體 1.13.1（兩種螢幕共用版本號）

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
  看著的兩家都待命時顯示「這裡」最近用過的那家（`recentViewed` / `Item.usedAt`，1.19.12：中間去看 ChatGPT 網頁再回 Orca，以前會一直停在 ChatGPT），一樣近才看 `lastView`（1.19.8；以前 Claude 的綠燈一熄，終端機裡沒跑過的 Codex 對話會把主畫面搶走）。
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
- Claude Code 對話 15 分鐘沒動靜，還沒看的綠燈就自己熄（只在內部記得這裡用過 Claude，`quiet`，不亮燈也不列出來）：維持這樣，不要改成一直留著（2026-12-26 問過：對話多，螢幕塞不下那麼多燈）。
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
