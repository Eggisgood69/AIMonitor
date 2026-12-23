# AMOLED 的 USB 麥克風與說話光暈

改 `mic.h`、USB 切換、光暈（`vg*`）前先讀。這裡的數值多半是實測或使用者調過的，不要憑感覺改。

- AMOLED 的 USB 麥克風（mic.h，2026-11 實測，核心 2.0.9 不用升級）：
  - 平常開機一定是 hwcdc（硬體 USB，韌體當掉也還在；使用者的 AMOLED 裝在殼裡按不到 BOOT）。電腦送 `mic:1` 才在執行中 `USB.begin()` 切 TinyUSB：
    USBCDC（新 COM 埠，PID 0x81A1）+ 自訂 UAC1 class driver（`usbd_app_driver_get_cb` 弱符號 + `tinyusb_enable_interface(USB_INTERFACE_CUSTOM)`）。
    開關存在電腦端（settings.json `screens.<id>.mic`），**不要存 NVS**；`mic:0` 用 esp_restart 回 hwcdc。電腦端用 hello 的 `id` 認回同一塊螢幕
  - ES7210（I2C 0x40）的 **I2C 寫入要 ≤ 50 kHz**：100 / 400 kHz 時每個位元要前一位元也是 1 才寫得進去（讀沒問題，初始化後也一樣）→ 寫的時候暫時 `Wire.setClock(50000)`。
    要 4 槽 TDM（REG12 = 0x02）：槽 0 = MIC1、槽 2 = MIC2（槽 1 喇叭回授、槽 3 空），標準 I2S 兩聲道讀不到。增益 30 dB：環境 -63 dBFS、講話 -45 dBFS。
    增益由設定視窗調（`mg`，每塊螢幕各自記住，`micSetGain` 錄音中直接寫 REG43-46）：喇叭播同一段語音 24 dB ≈ -55、30 dB ≈ -49、37.5 dB ≈ -41 dBFS
  - TinyUSB CDC 預設把 DTR/RTS 切換（關開 COM 埠）當成「重開進燒錄模式」→ 設了 RTC_CNTL_OPTION1 FORCE_DOWNLOAD_BOOT，之後 RTS 重置都停在 `waiting for download`、
    esptool 的 stub 也跑不起來（`--no-stub` 可以）→ 一定要 `enableReboot(false)`。救法：`esptool --no-stub write_mem 0x6000812C 0` 再 hard_reset
  - 軟體重開後 RTC_CNTL_USB_CONF（PHY 選擇）與 USB_SERIAL_JTAG_CONF0（上拉）還是 TinyUSB 時的設定（只有斷電清）：只清 PHY 電腦以為還是舊裝置、沒恢復上拉電腦看不到板子，都要拔線。
    → 切過去前在 RTC_NOINIT 記 magic，開機最前面 `micBootCheck` 看到就關 OTG、D-/D+ 拉低 300 ms 逼重新列舉、照 `usb_phy_ll_int_jtag_enable` 設回（那個標頭檔 C++ 編不過）。
    重開原因不是 SW（= 當機）就這次開機不再進麥克風（`micx`，避免一直當機重開）
  - TinyUSB 0.15 的 dcd 不幫 ISO IN 設奇偶 frame、也不處理錯過的同步封包（DWC2 一直掛著，串流整個停住）。沒畫面的測試韌體剛好每 2 ms 一包，
    正式韌體推 QSPI 時常錯過（錄 10 秒只拿到 1.7 秒、或完全卡住）→ 送之前設下一個 frame 的奇偶、`micUsbWatch` 4 ms 沒送出就停用端點 + 清 FIFO + `dcd_event_xfer_complete(FAILED)`；
    每包送「距離上一包的時間」那麼多格再依緩衝水位微調。`USB.begin()` 要在 core 0 的任務裡呼叫（中斷配置在呼叫的 core，core 1 的 loop 推畫面會拖延它）
  - 那個 dcd 也**沒有 `dcd_edpt_close`**（`usbd_edpt_close` 什麼都不做），每次 `usbd_edpt_open` 又多配置一塊 TX FIFO：
    每次開始錄音（SET_INTERFACE alt 1）就重開端點的話，第一次正常、第二次起一半封包錯過、電腦收不到任何資料，序列埠也會卡住（使用者用 Win+H 時遇到）。
    → ISO 端點只開一次（bus reset 前不再開），停止錄音（alt 0）時用 `uacAbort` 停掉掛著的那包；看門狗、切 alt、排封包共用 `g_uacLock`
  - **TinyUSB 0.15 dcd_esp32sx 的 TX FIFO 配置錯誤**（2026-11-09 找到，麥克風模式整塊不穩的根本原因）：dcd_edpt_open 給 IN 端點的 TXFNUM 是「第幾個開的」，
    大小 / 起點卻寫進 `dieptxf[端點號碼 - 1]` → 序列埠資料端點（EP4，FIFO 1）、麥克風（EP3，FIFO 2）的 FIFO 停在預設值（起點 512 / 768 字，這顆晶片 FIFO 只有 200 字，GHWCFG3）疊在一起，
    兩邊同時傳輸時序列埠送出壞資料 → Windows 序列埠驅動要求重置裝置（USB 追蹤：bulk URB 0xC0000001 → USBHUB3「Client Initiated Recovery Action」）→ 聲音斷、重新列舉失敗、裝置消失要拔插。
    通知端點（EP5）還拿到不存在的 FIFO 5。→ `usbFixFifos`：列舉完成、開麥克風端點後照實際 TXFNUM 重排（RX 0-51、EP0 52-67、序列埠 16、麥克風 100、通知 16，共 200）。
    修正後錄音 3 分鐘都不再重置
  - **同一個 dcd 的「TX FIFO 空了」中斷遮罩（DIEPEMPMSK，`USB0.dtknqr4_fifoemptymsk`）沒有鎖**（2026-11-10）：`dcd_edpt_xfer` 在呼叫它的工作裡 `|=`（序列埠是 core 1 的 loop、usbd 工作沒綁 core），
    中斷（core 0，麥克風每毫秒一次）`&= ~`。撞在一起時新設的位元被蓋掉 → 那筆資料永遠不會放進 FIFO、端點一直「傳送中」：序列埠的話螢幕 → 電腦整個方向停掉
    （螢幕還收得到、麥克風正常、關開 COM 埠沒用；光暈 + AIMonitor + 錄音時約 1-2 分鐘一次）。→ `usbMaskRepair`（micUsbWatch 每 1 ms）：端點啟用中、還有資料沒進 FIFO、遮罩卻是關的，連續兩次看到就補回去。
    實測 5 分鐘補了序列埠 1 次、麥克風 1 次，沒有再停（hello 的 `mfx` = 開機以來補了幾次）
  - Arduino 的 `(bool)USBCDC` 要 DTR **和 RTS** 都開才是 true，AIMonitor 開埠時 RTS 是關的 → 判斷「電腦開著 COM 埠」要用 `tud_cdc_n_connected(0)`（只看 DTR）。2026-11-09 加過三個靠它把關的保護（送不出去 / TX 卡住 / 收不到資料就重開），其實從沒生效，原因找到後拿掉了
  - `periph_module_enable / disable` 有計數（uint8）：`micBootCheck` 以前沒 enable 過就 disable，計數 0 → 255，之後 TinyUSB 的 enable 看到不是 0 就**不開時脈** →
    USB.begin() 一碰 USB 暫存器整顆卡死、中斷看門狗重開、麥克風被擋住（`micx`）。所以「mic:0 或自動重開之後再開麥克風」必當（關了再開、看門狗重開後 AIMonitor 再開都是）。→ 先 enable 再 reset、disable。
    這種當機沒有 core dump（硬體看門狗重置）；找法：兩個 core 各一個工作每 20 ms 把狀態寫進 RTC_NOINIT，重開後開機時搬進 NVS、hello 印出來看停在哪（查完已拿掉）。
    時脈沒開時讀 USB0 暫存器也會卡死（診斷程式自己踩過）→ 先看 `SYSTEM_PERIP_CLK_EN0_REG` bit 23
  - 軟體重開（esp_restart、當機）只重置 CPU，I2S 與 DMA 照舊在跑、繼續寫上一輪的緩衝 → 開機時 `periph_module_reset` I2S0 / GDMA，重開前先停 I2S 接收（`micRestart`）。預防性質，沒有證實出過事
  - 留下的保護（都是重開回 hwcdc，電腦端會照設定再開麥克風，`micRestart`）：15 秒沒被電腦認到、列舉完成後又收到 bus reset（這個 dcd 重新列舉會失敗）、錄音中 3 秒沒有任何一包送到。
    USB 層的查法：`logman` 開 Microsoft-Windows-USB-USBHUB3 / UCX / USBXHCI 追蹤（要系統管理員），`Get-WinEvent -Path x.etl -Oldest` 看出事那幾毫秒
  - 麥克風模式下序列埠偶爾掉一行（約每分鐘 1 行，紀錄 `screen dropped data`，原因沒查清楚），下一張畫面就補上
  - Arduino 的函式原型產生器會弄壞 `extern "C" usbd_class_driver_t const* f()`，要寫成 `extern "C" { const usbd_class_driver_t* f() … }`
  - 一鍵更新：目標在麥克風模式時先強制送 `mic:0`（`fwMicOff`），等同一個 id 從 hwcdc 的埠回應再燒（`micOffForUpdate`）
  - 切過去後 Windows 要約 10 秒才把麥克風放進 waveIn 清單；安靜時錄到 -90 dB（板上量到 -63），應該是 Windows 的麥克風增強
  - 說話光暈（aimon.ino `vg*`，使用者要「整個背景、淡淡的、看得到就好」）：有程式在錄音（`micListening` = alt 1）時背景隨音量亮起，
    -56 dBFS 以下 = 0、-36 dBFS = 最亮（品牌色 85%，`VG_MAX`；一開始 -58 ~ -30、22%，之後 45%、65% 使用者都覺得太暗），越大聲半徑越大（45% → 100%，只到額度環內側 S(104)）；強度分 128 階（`VG_STEPS`，32 階時慢慢淡掉看得到一階一階跳，使用者說太卡）；兩條包絡取大的（`vgSmooth`）：快的跟著每個字起伏（變亮 50 ms、變暗 250 ms；20 ms / 80 ms 時講話中光一直閃），慢的記住剛才的音量、停 0.6 秒後以 1.6 秒的時間常數淡掉，只用 60% 當底（講完約 4 秒消失；底 45%、停 0.2 秒 + 0.6 秒，以及停 0.4 秒 + 1 秒時使用者都覺得消失太快）。調過的：只有一條、350 ms 就暗 → 消失太快；停 0.4 秒 + 1.2 秒 → 反應慢；停 0.2 秒 + 0.6 秒 → 字與字之間不變暗，「沒有很跟嘴」。
    **不重畫畫面**（整張重畫 150 ms 以上，也會搶 CPU 讓麥克風掉封包）：g_fb 保持原樣，送出前才用加法混色加上去——整張送出時跟轉向一起搬到 g_fbRot（`composeFrame`，0° 時也用 g_fbRot，`g_fbOut` 記住送的是哪張），
    熄滅時要連調色盤快取 `g_vgPalQ` 一起作廢，否則聲音回到熄滅前同一階時範圍一直是 0、光亮不起來（GPT 審查抓到，1.13.41 也有）。小範圍更新在 `pushRect` 裡加同一張的光（不然 Clawd、Generating 的光那一塊會變黑底）。RGB565 太暗會一圈一圈 → 4×4 Bayer 抖動。
    音量變了最多每 33 ms 只重送中間光照得到的圓（`vgPushGlow`：舊範圍 ∪ 新範圍；先用 `vgComposeGlow` 加光、轉向寫進 g_fbRot（距離平方逐點遞增、黑底查表 `g_vgBlk`），每段 8 列，段太高方塊角會碰到外環）。
    **送出時機：跟在掃描線後面**（2026-11-10 使用者確認沒有切線了）：半徑 98 送 4.6 ms，大約跟面積成正比，最大的圓約 20 ms，比面板掃過那塊的 15 ms 慢。
    從 TE 開始送（搶在掃描線前面）圓大時會被追過 → 一條切線，四種送出方向都一樣。現在等掃描線過了這塊頂端（TE 後 `a0 × 一列時間` + 1.5 ms）才由上往下送；
    送得比掃描快時（圓小）再多等「掃描時間 - 預估送出時間」，免得追過掃描線；送出速度每次量了更新（`rate`）。只要在下一次掃描追上來前送完就不撕裂。
    整張換頁「20 ms 從 TE 送還是撕裂」應該是同一個道理（沒改，現在用轉場）
    以前每次整張送（外環 + 整張加光 + 送出），每秒只更新 6-12 次，改成慢慢淡掉後使用者說「很卡」（量法：hello 的 `vgn` 次數、`vgi` 最長間隔、`vgt` 最長一次 ms）。整張重畫中、轉場中不送；螢幕保護時照舊整張送（關掉光）。
    螢幕保護時不亮：Clawd 亂跑用另一張底圖，整張送 g_fb 會留下殘影。所以講話時直接離開螢幕保護（1.10.47，使用者選的）：慢的那條包絡超過 `VG_WAKE`（0.25 ≈ -51 dBFS）就當作有動靜（`g_lastActiveMs`），
    走原本的淡出淡入回主畫面、光暈照常；安靜後照設定的分鐘數再進螢幕保護
