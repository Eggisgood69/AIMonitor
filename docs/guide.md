# AIMonitor 詳細說明

安裝和燈號看[首頁](../README.md)，這裡是其他細節。

## 螢幕怎麼看

<p align="center"><img src="images/states-v2.png" alt="各種狀態：需審核、生成中、完成、錯誤、待命、未連線" width="720"></p>

<p align="center"><img src="images/ais.png" alt="三家 AI：Claude 生成中、ChatGPT 需審核、Gemini 完成" width="720"></p>

- **內圈與大數字**：5 小時額度用了幾 %，到提醒門檻（預設 90%）變紅；`WEEK` 是每週額度，最下面是重置倒數。沒有 5 小時額度的方案，大數字和內圈直接顯示每週額度，下面標 `WEEK`。
- **下方小圓點**：其他對話的狀態。
- **同時有好幾個對話時**，優先顯示你還沒看到的事（等你允許 > 出錯 > 完成 > 生成中）。
- **背景完成的綠燈**會亮到你去看；Claude Code 的對話 15 分鐘沒動靜就自己熄。
- **換頁**：BOOT 鍵短按（AMOLED 左右滑）：狀態 → 額度詳細 → 今日統計 → 時鐘。
  有新版 AIMonitor 時，時鐘頁最下面會出現 `UPDATE` 和版本號，更新完就消失。
- **標為已讀**：長按 BOOT 鍵（AMOLED 按住螢幕）。
- 待命 5 分鐘進入時鐘螢幕保護，AI 一有動靜就回來。

## 偵測得到什麼

只看畫面上的「停止」「允許」按鈕，**不讀對話內容**，資料只在你的電腦裡。

- **桌面 App**：Claude、ChatGPT（含 Codex）、Gemini，不用另外設定。
  - ChatGPT App 縮到工作列或收進系統匣時也照樣偵測，寫完亮完成，等你回去看才熄。
  - ChatGPT App 的**定時任務**自己跑的那幾次不亮燈、也不算進統計，只有等你核准時亮黃燈。
  - Claude App 的一般聊天在 **Code 模式**、或在背景用工具時，App 畫面上看不到它的狀態。所以聊天在跑時，AIMonitor 會用設定視窗登入的 claude.ai
    每 2 秒讀一次**對話列表**（只讀標題與更新 / 結束時間，不讀對話內容，只在有聊天在跑時讀），寫完就亮完成。
    不想讓它讀的話，設定分頁「偵測」裡關掉「claude.ai 對話狀態」：Code 模式時聊天的燈就不亮，切回聊天模式後才照側邊欄補上。
- **Claude Code**：設定分頁「偵測」裡打開「Claude Code」（會在 `~/.claude/settings.json` 加入 hooks，關掉就移除）。
  - 在 Claude App 裡跑的 Code 對話，做完後如果在等你回答，會亮黃燈（讀 App 存在你電腦裡的狀態，只看「有沒有在等你」，不看問了什麼）；你回答或標為已讀就熄。
- **Orca**：在 [Orca](https://github.com/stablyai/orca) 裡跑的 Claude Code、Codex 與 Google 的 CLI（Antigravity / Gemini CLI，算 Gemini）也會亮燈。Codex 和 Google 的 CLI 不用設定，Claude Code 照上一項打開。你打開那個工作區看過，綠燈就熄。
- **網頁版**（claude.ai、chatgpt.com、gemini.google.com）：要裝附的瀏覽器擴充功能。
  Chrome 開 `chrome://extensions` → 開「開發人員模式」→「載入未封裝項目」→ 選 `%LOCALAPPDATA%\AIMonitor\extension`（設定視窗有按鈕直接打開）。

## 選用功能

- **好幾塊螢幕**：可以同時接，內容一樣，亮度 / 方向各自設定。
- **AMOLED 用 WiFi**：設定視窗「WiFi」分頁選網路、輸入密碼，之後接充電器就能顯示，不用插電腦（只支援 2.4 GHz）。韌體更新也可以經 WiFi。
- **AMOLED 當 USB 麥克風**：設定視窗把「麥克風」打開，電腦會多一支「AIMonitor Mic」，可以用 Win+H 語音輸入；錄音時背景會跟著說話音量淡淡亮起。
- **AMOLED 自訂動畫**：設定分頁「螢幕角色」→「新增影片…」，用自己的影片（最長 8 秒）取代 Clawd。需要先裝 ffmpeg：`winget install Gyan.FFmpeg`。
- **統計**：設定視窗「統計」分頁有今日統計、最近 7 天、額度曲線，以及 Claude 本週額度用在哪裡（Claude Code、聊天、Cowork…）。
- **重新整理**：設定視窗右上的「重新整理」（或系統匣右鍵「重新整理額度」）馬上重讀所有額度。平常會自己更新，不用一直按。
- **Antigravity 額度**：跟 Gemini 網頁的額度是分開算的，用過 Antigravity CLI 的話，設定視窗的 Gemini 那格會多一行；它在跑時，螢幕顯示的也是它自己的額度（免費方案只有每週）。
- **額度重置提醒**：用量到門檻的額度，重置前 5 分鐘和重置時各提醒一次。
- **外接 LED（WS2812）**：讓燈號從外殼透出來，接好後在設定視窗打開「外接 LED」。
  - 1.28 吋接背面排座：DIN → **RX**、VCC → **3.3V**、GND → **GND**（不要接 IO8 焊點）
  - AMOLED：DIN → **GPIO16**
- **3D 列印外殼**：設計中，在 [`enclosure/`](../enclosure/)。

## 遇到問題

- **燈號不對**：設定分頁最下面「除錯資訊」截圖，加上紀錄檔 `%LOCALAPPDATA%\AIMonitor\aimonitor.log`，開 issue 回報。
- **額度讀不到**：網站改版可能讀不到，設定視窗會顯示詳細資訊，截圖回報即可。
- **韌體更新失敗**：用首頁的網頁燒錄重燒一次就能救回。用之前先在系統匣右鍵「結束程式」（序列埠不能兩個程式同時用）。
- 工作管理員看到兩個 AIMonitor 是正常的：一個是主程式，一個專門讀畫面。

## 開發

第一次先安裝工具（Windows，PowerShell）：

```
winget install GoLang.Go
winget install ArduinoSA.CLI
arduino-cli core update-index --additional-urls https://espressif.github.io/arduino-esp32/package_esp32_index.json
arduino-cli core install esp32:esp32@2.0.9 --additional-urls https://espressif.github.io/arduino-esp32/package_esp32_index.json
arduino-cli lib install LovyanGFX@1.2.33 ArduinoJson@7.4.2
```

- 建置：`./build.ps1` 編譯兩種韌體與 `windows/AIMonitor.exe`；加 `-Flash COM5` 會直接燒進螢幕（先結束 AIMonitor，否則序列埠被占用）。
- 韌體原始碼在 `firmware/aimon/`，電腦端在 `windows/`，序列埠協定寫在 [notes/protocol.md](notes/protocol.md)，實作細節與踩過的坑在 [notes/](notes/)。
