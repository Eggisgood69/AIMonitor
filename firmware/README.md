# 螢幕韌體（ESP32）

給改程式的人和 AI 看的檔案說明。專案規則在 [AGENTS.md](../AGENTS.md)，序列埠協定在 [docs/notes/protocol.md](../docs/notes/protocol.md)，實作細節與踩過的坑在 [docs/notes/](../docs/notes/)。

| 檔案 | 做什麼 |
|---|---|
| `aimon/aimon.ino` | 韌體主程式（序列埠協定、BOOT 鍵、分條重畫 + 60fps 外環） |
| `aimon/ui.h` | 所有畫面（韌體與 preview 共用）；照 240 設計，S() / SI() 等比例放大到 LCD_W |
| `aimon/fonts.h` | 由 firmware/tools/fontgen.py 產生（Inter，SIL OFL；授權全文 firmware/tools/fonts/OFL.txt，散布字型要一起附上） |
| `aimon/fonts466.h` | AMOLED 用的放大字型（`fontgen.py 466`） |
| `aimon/config.h` | 兩種板子的腳位、亮度（`#if CONFIG_IDF_TARGET_ESP32S3`） |
| `aimon/sensors.h` | AMOLED 的觸控、陀螺儀（I2C） |
| `aimon/mic.h` | AMOLED 的 USB 麥克風（ES7210 + I2S + 自訂 UAC1 class driver，執行中切 TinyUSB） |
| `aimon/anim.h` | AMOLED 的自訂動畫（取代主畫面的 Clawd；FFat 存檔、PSRAM 播放、收電腦傳來的原始畫格） |
| `aimon/wifi.h` | AMOLED 的 WiFi（掃描、連線、TCP 47323 + 配對金鑰、mDNS aimon-<id 後 6 碼>.local）；1.28 吋不做 |
| `tools/mic-off.ps1` | 燒錄前讓麥克風模式的 AMOLED 重開回 hwcdc，輸出新的 COM 埠 |
| `aimon/logos.h` | 三家官方 LOGO 的小圖（今日統計頁）與大圖（主畫面取代 AI 名稱，AMOLED 的 Claude 仍是 Clawd），由 firmware/tools/logogen.py 從 windows/ui.js 的 LOGOS 產生（需要 pip install resvg-py pillow）；用官方 LOGO，不要自己畫 |
| `preview/` | 把 ui.h 渲染成 README 的預覽圖片：build-preview.ps1（zig 編譯，win/ 是不需要 SDL 的平台替身，compose/ 合成圖片）→ docs/images/（用 AMOLED 466 的畫面、透明背景加機身邊框；狀態圖用 Claude，ais.png 是三家 AI 各一張） |
| `tools/fontgen.py` / `tools/logogen.py` | 產生 `aimon/fonts.h`、`fonts466.h` / `aimon/logos.h`；要改字型或 LOGO 改這裡，不要直接改產生的檔案 |
| `aimon-usb-esp32c3.bin` / `aimon-usb-esp32s3-amoled175.bin` | 完整韌體（第一次燒錄用，隨 Release 發佈），`build.ps1` 產生 |
