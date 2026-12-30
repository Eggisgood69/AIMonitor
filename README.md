# AI 狀態指示燈（AIMonitor）

插在 USB 上的小圓螢幕，顯示 **Claude / ChatGPT / Gemini** 正在做什麼，以及額度用了多少。

<p align="center"><img src="docs/images/demo-v2.gif" alt="示範動畫：生成中、等你允許、完成、出錯" width="300"></p>

> **English** — A small round USB display (ESP32) that shows what Claude, ChatGPT and Gemini are doing — generating, waiting for your approval, done or failed — plus how much of your usage limit is left.
> Works with the desktop apps, the websites, Claude Code and Codex. Windows 10 / 11 only. The display is in English; the settings window and docs are in Traditional Chinese.

| 外圈燈號 | 意思 |
|---|---|
| 🟢 綠色慢呼吸 | 正在生成 |
| 🟡 黃色快呼吸 | 等你允許或回答 |
| 🟢 綠色恆亮 | 完成 |
| 🔴 紅色雙閃 | 出錯或額度用完 |
| ⚪ 暗灰 | 待命 |

大數字是 5 小時額度用了幾 %，`WEEK` 是每週額度。按 BOOT 鍵換頁，長按標為已讀（AMOLED 是左右滑、按住螢幕）。

<p align="center"><img src="docs/images/pages-v6.png" alt="狀態、額度詳細、今日統計、時鐘四個頁面" width="880"></p>

## 需要的東西

- 螢幕（二選一）：
  - **ESP32-2424S012N**：1.28 吋，便宜
  - **Waveshare ESP32-S3-Touch-AMOLED-1.75**：1.75 吋，有觸控、WiFi、麥克風
- USB-C **傳輸線**（只能充電的線不行）
- Windows 10 / 11

## 開始使用

**1. 燒錄螢幕（只要一次）**

1. 從 [Releases](https://github.com/Eggisgood69/AIMonitor/releases/latest) 下載韌體：1.28 吋用 `aimon-usb-esp32c3.bin`，AMOLED 用 `aimon-usb-esp32s3-amoled175.bin`。
2. 用 Chrome 開 <https://espressif.github.io/esptool-js/>，接上螢幕按 **Connect**。
   連不上時：按住 BOOT、按一下 RST、放開 BOOT，再試一次。
3. Flash Address 填 **0x0**，選剛下載的檔案，按 **Program**。完成後按 RST，出現 **Not Connected** 就對了。

**2. 安裝 AIMonitor**

1. 從 [Releases](https://github.com/Eggisgood69/AIMonitor/releases/latest) 下載 `AIMonitor.exe`，雙擊執行。
   出現「Windows 已保護您的電腦」時，按「其他資訊 → 仍要執行」（程式沒有付費簽章）。
2. 在設定視窗登入 Claude（ChatGPT、Gemini 要看額度也各登入一次）。
3. 插上螢幕，按「播放測試畫面」確認。

之後開機會自動執行。有新版時，螢幕的時鐘頁會顯示 `UPDATE`，設定視窗會出現更新按鈕，程式和螢幕都是按一下就更新。

<p align="center"><img src="docs/images/release-1.19.5.png" alt="設定視窗：狀態（淺色、深色）與統計" width="880"></p>

## 哪些要另外設定

- **桌面 App**（Claude、ChatGPT、Gemini）：不用設定
- **Claude Code**：在設定分頁「偵測」裡打開
- **網頁版**：要裝附的[瀏覽器擴充功能](docs/guide.md#偵測得到什麼)

不讀對話內容，資料只在你的電腦裡。

**[詳細說明](docs/guide.md)**：偵測範圍、WiFi、麥克風、自訂動畫、外接 LED、疑難排解、開發

## 授權

[MIT License](LICENSE)。螢幕的 Inter 字型（`firmware/tools/fonts/Inter-Variable.ttf`，以及由它產生的 `fonts.h`、`fonts466.h`）採用 [SIL Open Font License 1.1](firmware/tools/fonts/OFL.txt)。
