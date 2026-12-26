# 螢幕連線、USB 燒錄與韌體更新

改序列埠連線、多螢幕、`portrescue.go`、`flasher.go`、`fwupdate_windows.go`，或遇到 Disconnected、螢幕全黑時先讀。

## 連線

- 好幾塊螢幕：serialLoop 每 2 秒看插著的埠，每個埠一個 `runScreen` 連線，`queueFrameEach` 把同一張畫面送給每塊螢幕；設定視窗每塊一行（方向 / 亮度 / LED 用「調整哪塊螢幕」選單切換，只接一塊時不顯示選單）。
  方向 / 亮度 / 外接 LED / 自動轉向每塊分開（settings.json 的 `screens`，key = hello 的 `id`，舊韌體用埠名稱；screenset.go）：
  frame 裡的 rot / bri / led / arot 依螢幕換掉；沒設過的項目用共用值（`rotation` / `brightness` / `led` / `noAutoRot`）。設定視窗指令 `scr:<key>:<bri|rot|led>:<值>`（rot 可以是 `auto`）
  12 秒沒回應的埠（例如 COM3 的 CH340 別的裝置）記成 `quietPort`：已經有螢幕連上時就不再去開它，直到拔掉重插
  別的板子不要亂碰（1.19.6，portrescue.go）：有人同時插著另一塊 ESP32（303A:1001，USB ID 跟螢幕一樣）沒在讀序列埠 → 每次 1 秒就寫入逾時，等不到 12 秒的跳過，連續 3 次就被重置，
  而且重置時板子從 USB 消失一下、`quietPort` 又被清掉 → 每 12 秒重置一次、共 134 次。現在沒回過 hello 的埠只救一次（可能真的是卡住的螢幕），之後每 2 分鐘連連看、不重置；回過 hello 才重新算，重置最多每 2 分鐘一次。
  `rescue` 拔掉也不清（同上原因）。`notScreens` = 一定不是螢幕的 USB ID，完全不開：3.5 吋電腦監控螢幕 1A86:5722（UsbMonitor）
- USB 接收緩衝要設大（`Serial.setRxBufferSize`，在 begin 之前；1.28 吋 2048，AMOLED 24576，因為自訂動畫一段 16 KB，協定在 protocol.md）：一行畫面資料 400-600 位元組，預設 256；
  畫一條畫面時沒人讀 USB（韌體 1.8.2 前最重 177-220 ms，現在約 15 ms），緩衝小就會截斷那一行（舊韌體 Disconnected 的主因）。
  負荷數字寫在 AIMonitor 紀錄：`screen load`（每 10 分鐘）、`screen dropped`、`screen rebooted`
- 螢幕顯示 Disconnected = 有收到資料但 20 秒沒解析到畫面（寫入不會失敗）：serialLoop 每 15 秒送 hello，
  40 秒沒回應就記錄「screen not answering」並 `resetScreen`（最多每 2 分鐘一次）
- 螢幕 hello 的 `fw` / `hw` / `id` 會顯示在設定視窗（注入在 claude.ai 頁面上，`innerHTML` 拼字串）：任何會回 hello 的 USB 裝置都能送字串，
  所以 Go 端只收韌體會送的格式（devinfo.go：`x.y.z`、小寫英數、12 碼 hex），ui.js 再用 `H()` 跳脫（螢幕 key 在選擇器裡用 `CSS.escape`）。新增外來字串進 innerHTML 時一樣要過 `H()`

## 燒錄與一鍵更新

- 韌體更新只用已連線並回應 hello 的埠（`pickFirmwareTarget`），依 `hw` 選韌體，只暫停那個埠（`fwPort`）；
  `FlashApp` 先讀 ROM magic 暫存器（0x40001000）比對映像檔標頭的晶片 ID（C3 = 5、S3 = 9），不符就不擦除
- 燒錄（flasher.go）：**不要送 FLASH_END(1)**，它會讓 ROM 直接跳進韌體、螢幕卡在全黑；
  寫完用 `rebootToApp`（先進燒錄模式再 RTS 重置）。Windows usbser.sys 只改 RTS 不會送出，
  `SetRTS` 之後要再設一次 DTR（esptool 同樣做法）。卡住的韌體單純 RTS 重置救不回來
- 韌體更新失敗後「再試一次」（指令 `fwretry`，fwtarget.go `fwRetryTarget`）要對同一塊螢幕，COM 埠可能會變，不能當成身分：
  - 還會回 hello：用 `id` 找它現在的埠，走一般更新。還沒擦除就失敗、原本的埠換成別塊螢幕：不燒，設定視窗收掉錯誤
  - 擦除後才失敗（例如 USB 被拔掉）：螢幕回不了 hello，1.19.9 前重試一定被「沒有連線」拒絕。現在允許沒回 hello 的埠（原本的埠；不在的話，同廠商 ID 剛好只有一個），
    擦除前讀 eFuse 的晶片 MAC 核對（`FlashGuard`），跟上次擦除前讀到的不同就不動 Flash
  - MAC 位址同 esptool（C3 0x60008844、S3 0x60007044，+4 是高 16 位元）；hello 的 `id` 直接印 `ESP.getEfuseMac()`，位元組順序跟一般 MAC 寫法相反
  - 紀錄只在記憶體裡：失敗後把 AIMonitor 關掉就不能一鍵重試，要用完整韌體重新燒錄
- 燒錄中不能更新或結束程式（fwgate.go `workGate`，1.19.9）：系統匣選項變灰、設定視窗說明原因；程式更新中也不開始燒錄。
  從別處執行新版 exe（`AIMonitorQuit` 事件）時，舊版寫完才結束，新版看到 `AIMonitorFlashing` 事件會繼續等（最多 10 分鐘；1.19.8 以前的新版只等 10 秒）
- 更新中的埠用計數保留（`portHolds`）：以前只記一個埠，第一塊完成後 3 秒內更新第二塊，第一塊的收尾會把第二塊的保留清掉，一般連線就去搶那個埠
- AMOLED 經 WiFi 更新過後可能從 app1 開機：一鍵更新只寫 app0，所以要清 otadata，細節在 `wifi-ota.md`
- 設定視窗的 `fwupdate:<埠>`（指定螢幕）也要先確認（以前只比對 `fwupdate`，一按就燒），確認框寫出是哪塊螢幕

## 外接 LED

- 外接 WS2812 接背面 4-pin 排座（GND / 3.3V / TX / RX）的 RX（GPIO20，不用旁邊的 IO8 焊點：它是 strapping pin，被拉低會讓一鍵更新進不了燒錄模式）。
  韌體同時聽 USB 與 UART0（CH340 板），所以只有從內建 USB 收到 `led>0` 才 `Serial0.end()` 接管 RX；
  顏色亮度照 `ringParams()`（gamma 2），但綠 / 紅換成純色 0x00FF00 / 0xFF0000（系統色在 LED 上偏藍、偏粉紅），待命 / 沒連線熄燈，用 `neopixelWrite()`（RMT）
