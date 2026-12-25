# AMOLED 的 WiFi 與 WiFi 更新韌體

改 `wifi.h`、`wifi.go`、`wifiscreen_windows.go`、`ota.go` 前先讀。

- AMOLED 的 WiFi（2026-11-11，wifi.h / wifi.go / wifiscreen_windows.go）：使用者要「不用一直插著電腦」，只做 AMOLED（C3 單核心、記憶體少）。
  設定走 USB（設定視窗 WiFi 分頁：螢幕掃描、選 SSID、輸入密碼）；密碼只存在螢幕 NVS，電腦只存配對金鑰 `wkey`、最後回報的 IP `wip`、`wssid`（settings.json screens.<id>）。
  電腦端每 3 秒看設定過 WiFi、沒插 USB 的螢幕：先連記下的 IP，不行用 mDNS 名稱：**自己送查詢**（wifi.go `mdnsLookup`，QU 單播回應）——Windows 內建解析實測找不到（螢幕有回答，Resolve-DnsName / GetAddrInfo 都說不存在）；連不上 10 → 80 秒退避。
  WiFi 不能當麥克風：USB 麥克風是 USB 音訊裝置，經 WiFi 要在 Windows 裝虛擬音訊驅動程式才會多一支麥克風（沒做）。
  同一塊螢幕插著 USB 時 WiFi 那條斷掉（`usbHasID`）。WiFi 連線的 screens key 是 `wifi:<id>`、Port「WiFi <IP>」、`Net = true`：不送 mic / mg；韌體 1.12.0 起（hello 的 `ota`）一鍵更新韌體改走 WiFi（下面），更舊的 `pickFirmwareTarget` 說要插 USB。
  韌體：`WiFi.setSleep(false)`（省電模式收資料晚 100-300 ms）、自己管重連（`setAutoReconnect(false)`，掃描時不能同時在連線）；
  USB 接的是充電器時寫 Serial 會卡住 → 狀態只在 USB 60 秒內有收到資料時才主動送（`g_usbRxMs`）。沒連上電腦時畫面最下面顯示「WIFI <IP>」等（ui.h `g_netHint`）。
  已驗證：掃描（實機 17 個 WiFi、開 WiFi 後剩餘記憶體 185 → 169 KB）；實測正常：連線、拔 USB 改接充電器（約 17 秒接上）、插回自動切 USB、WiFi 開著時 USB 麥克風（Win+H）；mDNS 182 ms 找到螢幕
- 舊 IP 被別的裝置拿走（1.19.7，wifi.go `wifiTry`）：DHCP 把 A 的舊 IP 給了另一塊 AMOLED B 時，B 的 47323 也連得上，但 A 的金鑰不對、直接斷線。以前只看 TCP 連不連得上，
  所以每 30 秒連一次 B、永遠不用 mDNS 找，還顯示要插 USB 重新設定。現在金鑰沒通過就在同一輪接著用名稱找；舊 IP 每一輪仍然先試（螢幕可能只是正被別台電腦連著，或 mDNS 被擋）。
  新 IP 不在 TCP 連上時存，等螢幕回 hello 後的 `wst` 才存（`noteWifiState`）。只有 mDNS 說就是這塊螢幕、它又不接受金鑰時，才顯示「螢幕不接受這台電腦」（路由器的 DNS 可能是舊的，不算）。
  連上後 12 秒沒回 hello 就放棄（`wifiHelloWait`）：舊 IP 上的別種裝置可能不斷線，以前會一直卡在那裡。
  測試用假的螢幕涵蓋（wifi_test.go `TestWifiTry`），還沒用兩塊 AMOLED 實測
- 經 WiFi 更新韌體（2026-11-12，韌體 1.12.0 / AIMonitor 1.16.0，ota.go、wifi.h `wifiOta`）：設定視窗的更新按鈕對 WiFi 連線的螢幕也能按。
  電腦先讓 WiFi 那條一般連線斷掉（`fwPort` = 「WiFi <IP>」，runWifiScreen 的 stop 看到就讓出來；`wifiLoop` 在 fwPort 清掉前不重連），另開一條 TCP：
  auth → `{"ota":{"n","sha"}}` → 螢幕 `Update.begin` 後回 `{"ota":"rdy"}` → 直接送 n 個位元組 → 螢幕比對 SHA256、`Update.end()`（映像檔驗證：晶片 ID、校驗和）→ `{"ota":"ok"}` 後重開。
  寫進另一個 app 區（app0 / app1 各 3 MB 輪流），驗證沒過不切換、舊版照常開機。收的時候螢幕整個 loop 停在 `wifiOta`（畫面只畫進度：藍色環 + 百分比，每 10% 整張重畫一次，外環不動）；15 秒沒資料就放棄。
  **USB 一鍵更新只寫 0x10000（app0）**：OTA 過一次後是從 app1 開機，所以 S3 燒完 app0 要把 otadata（0xe000、8 KB）清成 0xFF（flasher.go `writeRegion`），bootloader 才會開 app0（之後 bootloader 自己寫一筆 seq 1、狀態 VALID = app0；2026-11-12 實測：WiFi 更新到 app1 → USB 重新寫入 → 讀 0xe000 是 seq 1）。
  實測 WiFi 傳 1.3 MB 約 6 秒，重開後約 6 秒經 WiFi 接回。更新完成的訊息 15 秒後收掉（`fwDoneAt`；以前一直蓋住「重新寫入」，要重開程式）
  arduino-cli / esptool 燒錄會一起寫 boot_app0.bin 到 0xe000，不受影響。只有已驗證配對金鑰的連線能送（wifiGate）
  - **新版確認有效（1.12.1）**：bootloader 有開回退（S3 sdkconfig `CONFIG_BOOTLOADER_APP_ROLLBACK_ENABLE`），但 Arduino 核心的 initArduino 預設在 setup() 前就
    `esp_ota_mark_app_valid_cancel_rollback`（1.12.0 被外部審查抓到，新版初始化就當機的話會一直重開、不會退回）。→ aimon.ino 覆寫 `verifyRollbackLater()` 回 true，
    第一次回 hello 之後才 `otaConfirm`（WiFi 要先過配對金鑰）；確認前重開 → bootloader 開回舊版；開機 2 分鐘還沒確認 → `esp_ota_mark_app_invalid_rollback_and_reboot`。
    hello 的 `app`（從 app0 / app1 開機）、`pv`（還沒確認；回 hello 之後才確認，所以第一次回的是 1），電腦端紀錄寫成「app1 pending」。
    2026-11-12 實測（AIMonitor 關掉、用腳本走同一個協定，esptool 的 RTS 重置當作當機 / 斷電）：正常更新 → 第一次 hello pv=1、之後 0，重置後還是新版；
    更新後 2 分鐘沒電腦 → 自己退回另一區；傳到 50% 重置 → 舊版照常開機；更新完、確認前重置 → 開回舊版。真的拔電源也測過：慢慢送（40 秒），傳到約 40% 時使用者拔掉 USB、插回 → app1、1.12.1、沒有 pending
