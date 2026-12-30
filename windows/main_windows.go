package main

// AIMonitor.exe — AI 狀態指示燈 Windows 程式
//
//   第一次雙擊：自動安裝到 %LOCALAPPDATA%\AIMonitor、設定開機自動執行、打開設定視窗（登入 Claude）。
//   之後：開機自動在背景執行；插上螢幕就會自動連線。再雙擊一次 = 打開設定視窗。

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const version = "1.19.19"
const releaseYear = "2026"
const author = "Jeff Lee"
const appTitle = "AI 狀態指示燈"

//go:embed ui.js
var uiJS string

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	procShowWindow    = user32.NewProc("ShowWindow")
	procSetForeground = user32.NewProc("SetForegroundWindow")
	procSetWindowLong = user32.NewProc("SetWindowLongPtrW")
	procCallWindowPrc = user32.NewProc("CallWindowProcW")
	procIsVisible     = user32.NewProc("IsWindowVisible")
)

const (
	swHide    = 0
	swShow    = 5
	swRestore = 9
	wmClose   = 0x0010
)

// ---------------- 設定（%LOCALAPPDATA%\AIMonitor\settings.json）----------------
type Settings struct {
	SaverMin   int  `json:"saverMin"`           // 螢幕保護：待命幾分鐘後進入，0 = 關閉
	SaverSec   int  `json:"saverSec,omitempty"` // 不到一分鐘的選項（30 秒）：> 0 時用這個，SaverMin 留 1 給舊韌體
	Brightness int  `json:"brightness"`         // 背光亮度 5-255
	RemindAt   *int `json:"remindAt"`
	Rotation   int  `json:"rotation"`  // 螢幕方向 0-3（×90°）   // 額度重置提醒：用量達到幾 % 才提醒，0 = 關閉（預設 90）
	Led        int  `json:"led"`       // 外接 WS2812 亮度 0-100，0 = 關閉
	NoAutoRot  bool `json:"noAutoRot"` // AMOLED 不要依陀螺儀自動轉向（預設會）
	// 不要檢查新版（預設會：啟動時與每天一次讀 GitHub 最新的 Release，appupdate_windows.go）
	NoUpdateCheck bool `json:"noUpdateCheck"`
	// 不用瀏覽器擴充功能的資料（預設會用：裝了擴充功能，網頁版背景分頁也偵測得到，ext*.go）
	NoExtension bool `json:"noExtension"`
	// 不要開機自動執行（設定頁的開關）。以前每次啟動都會把自己加回啟動清單，關掉也沒用
	NoAutostart bool `json:"noAutostart"`
	// 不要讀 claude.ai 的對話列表（預設會：Claude App 的聊天在跑時讀標題與時間，Code 模式下也看得到聊天狀態，claudechat*.go）
	NoChatSync bool `json:"noChatSync"`
	// 每塊螢幕自己的方向 / 亮度 / LED（screenset.go）；上面四項是沒設過的螢幕用的共用值
	Screens map[string]*ScreenSet `json:"screens,omitempty"`
	// AMOLED 主畫面 Clawd 位置的自訂動畫（anims 資料夾裡的 id），空的 = 原作者的 Clawd（anim*.go）
	Anim string `json:"anim,omitempty"`
}

var (
	settingsMu sync.Mutex
	settings   = Settings{SaverMin: 5, Brightness: 160}
)

func loadSettings() {
	b, err := os.ReadFile(filepath.Join(appDir, "settings.json"))
	if err != nil {
		return
	}
	settingsMu.Lock()
	json.Unmarshal(b, &settings)
	settingsMu.Unlock()
}

var saveMu sync.Mutex // 好幾個地方會同時存：一個寫完才換下一個

func saveSettings() {
	saveMu.Lock()
	defer saveMu.Unlock()
	settingsMu.Lock()
	b, err := json.MarshalIndent(settings, "", "  ")
	settingsMu.Unlock()
	if err == nil {
		err = writeFileAtomic(filepath.Join(appDir, "settings.json"), b)
	}
	if err != nil {
		logf("save settings: %v", err)
	}
}

func brightness() int {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if settings.Brightness < 5 {
		return 160
	}
	return settings.Brightness
}

func saverMin() int {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return settings.SaverMin
}

// 螢幕保護的秒數選項（0 = 用 saverMin 的分鐘數）
func saverSec() int {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return settings.SaverSec
}

var (
	diagMu       sync.Mutex
	monitorDiag  string
	usageErr     string
	usageTmp     bool          // usageErr 是 claude.ai 暫時沒有回應（不是登入或格式的問題），會自己再試
	usageSources []UsageSource // Claude 本週用量依來源分（每次讀到用量就換掉，nil = 沒有資料）
)

var (
	stats  *Stats
	appDir string
	state  = NewState()
	logMu  sync.Mutex
)

func init() { runtime.LockOSThread() } // WebView2 要在主執行緒

func logf(format string, a ...interface{}) {
	logMu.Lock()
	defer logMu.Unlock()
	p := filepath.Join(appDir, "aimonitor.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 512*1024 {
		os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

func msgBox(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(appTitle)
	windows.MessageBox(0, t, c, 0x40)
}

// ---------------- 安裝 / 單一執行個體 ----------------

// 回傳 welcome = 要打開設定視窗；updated = 取代了執行中的舊版（安靜換掉，不開視窗）
func installAndMaybeExit() (welcome, updated bool) {
	appDir = filepath.Join(os.Getenv("LOCALAPPDATA"), "AIMonitor")
	os.MkdirAll(appDir, 0o755)
	target := filepath.Join(appDir, "AIMonitor.exe")
	self, _ := os.Executable()

	for _, a := range os.Args[1:] {
		switch a {
		case "--welcome":
			welcome = true
		case "--updated":
			updated = true
		}
	}

	replacing := false // 有舊版正在執行，這次是用新版取代它
	name, _ := windows.UTF16PtrFromString(`Local\AIMonitorSingleton`)
	h, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS {
		if strings.EqualFold(filepath.Clean(self), filepath.Clean(target)) {
			// 同一份已經在執行：叫它打開視窗，自己結束
			signalShow()
			os.Exit(0)
		}
		// 從別的地方執行（例如下載的新版）：請舊的結束，再用新版取代
		replacing = true
		windows.CloseHandle(h)
		signalNamed(quitEventName)
		asked := time.Now()
		for i := 0; i < 50; i++ {
			time.Sleep(200 * time.Millisecond)
			if namedEventExists(flashingEventName) && time.Since(asked) < 10*time.Minute {
				i = 0 // 舊的正在更新螢幕韌體，寫完才會結束：不要等 10 秒就放棄
			}
			h, err = windows.CreateMutex(nil, false, name)
			if err != windows.ERROR_ALREADY_EXISTS {
				break
			}
			windows.CloseHandle(h)
		}
		time.Sleep(500 * time.Millisecond) // 等舊程式完全釋放檔案
	}
	_ = h // 保持持有直到程式結束
	autoOff := autostartOff()

	if !strings.EqualFold(filepath.Clean(self), filepath.Clean(target)) {
		// 從隨身碟 / 下載資料夾執行：複製到固定位置、設定開機自動執行，再從那裡啟動
		if err := copyFile(self, target); err != nil {
			logf("copy failed: %v", err)
			_, e := os.Stat(target)
			autoOff = autoOff || e == nil // 原本裝好的還在：開機照舊執行那份，不要指到下載資料夾
			target = self                 // 複製失敗就直接用目前這份
		}
		if !autoOff {
			setAutostart(target)
		}
		windows.CloseHandle(h)
		// 取代執行中的舊版（例如更新）：安靜換掉，不打開設定視窗；第一次安裝或舊版沒在跑：打開視窗
		arg := "--welcome"
		if replacing {
			arg = "--updated"
		}
		if !strings.EqualFold(filepath.Clean(self), filepath.Clean(target)) {
			cmd := exec.Command(target, arg)
			cmd.Dir = filepath.Dir(target) // 不要繼承啟動來源的工作目錄（一鍵更新的暫存資料夾會被占住刪不掉）
			if err := cmd.Start(); err == nil {
				os.Exit(0)
			}
		}
		h, _ = windows.CreateMutex(nil, false, name)
		welcome, updated = !replacing, replacing
	} else if !autoOff {
		setAutostart(target)
	}
	return welcome, updated
}

var copyRetries = 20 // 每次隔 0.25 秒

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// Rename 會直接取代舊檔。不要先刪舊的：換不成的話，原本能用的那份就沒了
	for i := 0; ; i++ {
		if err = os.Rename(tmp, dst); err == nil {
			return nil
		}
		if i >= copyRetries {
			os.Remove(tmp)
			return err
		}
		time.Sleep(250 * time.Millisecond) // 舊程式剛結束，它的偵測程式還沒關完、或防毒正在掃描
	}
}

// 使用者關掉了開機自動執行嗎？（這時 settings 還沒讀，直接看檔案）
// 1.13.34 以前沒有記這個設定：已經裝過（有 settings.json 或裝好的 AIMonitor.exe）、沒有 noAutostart、啟動清單裡也沒有
// = 上次執行時你關掉了（舊版每次啟動都會加回去），記下來
func autostartOff() bool {
	p := filepath.Join(appDir, "settings.json")
	m := map[string]json.RawMessage{}
	if b, err := os.ReadFile(p); err == nil {
		if json.Unmarshal(b, &m) != nil {
			return false
		}
	} else if _, err := os.Stat(filepath.Join(appDir, "AIMonitor.exe")); err != nil {
		return false // 第一次安裝（還沒有裝好的 AIMonitor.exe）：預設開機自動執行
	}
	// 沒有 settings.json 但已經裝過：舊版只有改了設定才會產生這個檔，從沒改過設定、只關了開機自動執行的人也算升級
	if v, ok := m["noAutostart"]; ok {
		return string(v) == "true"
	}
	if autostartEnabled() {
		return false
	}
	m["noAutostart"] = json.RawMessage("true")
	if nb, err := json.MarshalIndent(m, "", "  "); err == nil {
		os.WriteFile(p, nb, 0o644)
	}
	return true
}

func setAutostart(path string) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	k.SetStringValue("AIMonitor", `"`+path+`"`)
}

func removeAutostart() {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	k.DeleteValue("AIMonitor")
}

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("AIMonitor")
	return err == nil
}

const showEventName = `Local\AIMonitorShow`
const quitEventName = `Local\AIMonitorQuit`
const flashingEventName = `Local\AIMonitorFlashing` // 存在 = 正在更新螢幕韌體，等它完成才會結束

func signalShow() { signalNamed(showEventName) }

func createNamedEvent(n string) windows.Handle {
	name, _ := windows.UTF16PtrFromString(n)
	h, _ := windows.CreateEvent(nil, 0, 0, name)
	return h
}

func namedEventExists(n string) bool {
	name, _ := windows.UTF16PtrFromString(n)
	ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return false
	}
	windows.CloseHandle(ev)
	return true
}

func signalNamed(n string) {
	name, _ := windows.UTF16PtrFromString(n)
	if ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name); err == nil {
		windows.SetEvent(ev)
		windows.CloseHandle(ev)
	}
}

// ---------------- 偵測程式（scan_windows.go）----------------

func runMonitor(onScan func([]Item, string)) {
	os.Remove(filepath.Join(appDir, "monitor.ps1")) // 1.19.15 以前的 PowerShell 版
	wins := "w"                                     // 它記住的 App 視窗：重開時交給下一個，縮到系統匣的才不會漏掉
	var wait time.Duration
	for {
		started := time.Now()
		cmd := exec.Command(scanExe(), "-scan", "-parent", strconv.Itoa(os.Getpid()), "-wins", wins)
		cmd.Dir = appDir
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			logf("monitor start failed: %v", err)
			time.Sleep(10 * time.Second)
			continue
		}
		if err := killWithParent(cmd.Process.Pid); err != nil {
			logf("monitor: job object: %v", err) // 還有 exitWithParent
		}
		// 讀某個 App 的畫面時可能整個卡住（那個 App 沒回應）：不會結束、也不再輸出，三家桌面 App 的燈都停在最後一刻。
		// 太久沒輸出就結束它，下面會重新啟動
		var stall stallWatch
		scanDone := make(chan struct{})
		go func() {
			tk := time.NewTicker(stallTick)
			defer tk.Stop()
			high := false
			for {
				select {
				case <-scanDone:
					return
				case <-tk.C:
					if stall.Tick() {
						logf("monitor: no output for %v, killing it", stallTick*stallLimit)
						cmd.Process.Kill()
						return
					}
					mb := procPrivateMB(cmd.Process.Pid)
					if mb >= monMemSoft && !high {
						high = true
						logf("monitor: using %.0f MB, will restart it when idle", mb)
					}
					if monMemRestart(mb, state.MonitorQuiet()) {
						logf("monitor: using %.0f MB, restarting it", mb)
						cmd.Process.Kill()
						return
					}
				}
			}
		}()
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var d scanLine
			if json.Unmarshal([]byte(line), &d) == nil {
				stall.Beat()
				wins = d.Wins
				diagMu.Lock()
				monitorDiag = d.Diag
				if !d.UIA {
					monitorDiag = "UI Automation 載入失敗｜" + monitorDiag
				}
				diagMu.Unlock()
				if !d.UIA { // 沒讀到畫面，不是「畫面上什麼都沒有」：燈先不動，它會自己結束、下面再開一次
					logf("monitor: UI Automation failed: %s", d.Diag)
					continue
				}
				claudeCode.SetForeground(d.FG)
				extension.SetForeground(d.FG)
				orcaView.SetForeground(orcaCLI(d.FGP, fileExists))
				onScan(d.Items, d.CMode)
			}
		}
		close(scanDone)
		if sc.Err() != nil {
			cmd.Process.Kill() // 不再讀它的輸出了（例如一行太長）：不結束的話 Wait 會一直等
		}
		werr := cmd.Wait()
		wait = monRestartWait(wait, time.Since(started))
		logf("monitor exited (%v), restarting in %v", werr, wait)
		diagMu.Lock()
		monitorDiag = fmt.Sprintf("偵測程式結束（%v），重新啟動中", werr)
		diagMu.Unlock()
		time.Sleep(wait)
	}
}

// ---------------- USB 螢幕（可以同時接好幾個，每個埠一條連線，畫面同時送給所有螢幕）----------------

// 一個連線中的螢幕
type screenConn struct {
	stat serialStatus // 受 serMu 保護
	out  chan []byte  // 要送給這個螢幕的畫面
}

var (
	serMu     sync.Mutex
	screens   = map[string]*screenConn{} // 連線中（含還沒回應）的螢幕，以埠名稱為 key；受 serMu 保護
	demoUntil time.Time
	demoMu    sync.Mutex
)

// 各埠的連線狀態（serialLoop 與各埠的連線共用，受 portMu 保護）
var (
	portMu    sync.Mutex
	running   = map[string]bool{}        // 這個埠正在連線中（不要重複開）
	skipPort  = map[string]time.Time{}   // 不回應的埠（其他 USB 裝置）暫時跳過
	quietPort = map[string]bool{}        // 試過、沒回應的埠：已經有螢幕連上時就不再去開它，直到拔掉重插
	openErr   = map[string]string{}      // 每個埠上次開啟失敗的原因（一樣的錯誤只記一次）
	rescue    = map[string]*portRescue{} // 每個埠的自動重置紀錄（portrescue.go）；拔掉也不清：重置時板子會從 USB 消失一下
	scrStats  = map[string]*screenStats{}
)

// 螢幕收得到資料、卻沒在解析（畫面顯示 Disconnected）時，寫入不會失敗，只能靠定時打招呼發現
const (
	pingEvery     = 15 * time.Second // 連線中每 15 秒打一次招呼
	noAnswerAfter = 40 * time.Second // 這麼久都沒回應 = 螢幕沒在解析資料
)

// 所有連線中的螢幕（依埠名稱排序）
func screenList() []serialStatus {
	serMu.Lock()
	defer serMu.Unlock()
	out := make([]serialStatus, 0, len(screens))
	for _, sc := range screens {
		out = append(out, sc.stat)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func anyScreenConnected() bool {
	serMu.Lock()
	defer serMu.Unlock()
	return len(screens) > 0
}

func verifiedScreens() int {
	n := 0
	for _, s := range screenList() {
		if s.Verified {
			n++
		}
	}
	return n
}

// 每 2 秒看一次插著哪些埠，沒在連線的就開一條連線
func serialLoop() {
	for {
		ports := findDisplayPorts()
		haveScreen := verifiedScreens() > 0
		var start []string
		portMu.Lock()
		present := map[string]bool{}
		for _, p := range ports {
			present[p] = true
		}
		for p := range quietPort {
			if !present[p] { // 拔掉了：重插時再試
				delete(quietPort, p)
			}
		}
		for p := range skipPort {
			if !present[p] {
				delete(skipPort, p)
			}
		}
		for _, p := range ports {
			if running[p] || fwHeld.held(p) { // 正在更新韌體的埠不要碰
				continue
			}
			// 其他 USB 裝置（例如 CH340 的別的板子）：有螢幕在用時不去打擾它
			if quietPort[p] && haveScreen {
				continue
			}
			if until, bad := skipPort[p]; bad && time.Now().Before(until) {
				continue
			}
			running[p] = true
			start = append(start, p)
		}
		portMu.Unlock()
		for _, p := range start {
			go runScreen(p, len(ports) > 1)
		}
		time.Sleep(2 * time.Second)
	}
}

// 一個埠的連線：打招呼、送畫面、收螢幕的回應，斷線就結束（serialLoop 會再開）
func runScreen(port string, multi bool) {
	defer func() {
		portMu.Lock()
		delete(running, port)
		portMu.Unlock()
	}()
	sp, err := openSerial(port)
	portMu.Lock()
	if err != nil {
		// 例如另一個 USB 裝置被別的程式占用：每 2 秒都會失敗，只在原因改變時記一次
		if openErr[port] != err.Error() {
			openErr[port] = err.Error()
			logf("open %s: %v", port, err)
		}
		portMu.Unlock()
		return
	}
	delete(openErr, port)
	portMu.Unlock()

	logf("connected %s", port)
	sc := &screenConn{stat: serialStatus{Connected: true, Port: port}, out: make(chan []byte, 16)}
	serMu.Lock()
	screens[port] = sc
	serMu.Unlock()
	sp.Write([]byte("{\"hello\":1}\n"))
	sendFrameNow()
	why, openedAt := serveScreen(sc, sp, port, multi, nil)
	sp.Close()
	serMu.Lock()
	delete(screens, port)
	verified := sc.stat.Verified
	serMu.Unlock()
	logf("disconnected %s after %s (%s)", port, time.Since(openedAt).Round(time.Second), why)
	recoverSerial(port, why, openedAt, verified)
}

// 一塊螢幕的連線（USB 序列埠或 WiFi 的 TCP）
type screenLink interface {
	Write([]byte) error
	Read([]byte) (int, error) // 沒資料時最多等約 60 ms，回傳 0, nil
}

// 收送一塊螢幕的資料（USB 與 WiFi 共用）：打招呼、送畫面、收回應，斷線就回傳原因與開始的時間。
// multi：有好幾個序列埠時，12 秒沒回應的跳過（可能不是螢幕）；stop：回傳非空字串就結束（WiFi：同一塊螢幕插上 USB 了）
func serveScreen(sc *screenConn, sp screenLink, port string, multi bool, stop func() string) (why string, openedAt time.Time) {
	lastAnswer := time.Now() // 螢幕最後一次回應 hello 的時間
	sent := 0                // 上次回應之後送了幾個畫面（沒回應時記在紀錄裡）

	buf := make([]byte, 512)
	line := []byte{}
	ok := true
	lastHello := time.Now()
	openedAt = time.Now()
	for ok {
		if fwHeld.held(port) {
			why = "paused for firmware update"
			break
		}
		if stop != nil {
			if why = stop(); why != "" {
				break
			}
		}
		serMu.Lock()
		ver := sc.stat.Verified
		serMu.Unlock()
		// 有好幾個序列埠、這個 12 秒都沒回應：可能不是螢幕，先跳過
		if !ver && multi && time.Since(openedAt) > 12*time.Second {
			portMu.Lock()
			skipPort[port] = time.Now().Add(quietSkip)
			quietPort[port] = true
			portMu.Unlock()
			why = "did not answer, skipping"
			break
		}
		// 還沒收到螢幕回覆：每 5 秒再打一次招呼
		if !ver && time.Since(lastHello) > 5*time.Second {
			sp.Write([]byte("{\"hello\":1}\n"))
			lastHello = time.Now()
		}
		if ver && time.Since(lastHello) > pingEvery {
			sp.Write([]byte("{\"hello\":1}\n"))
			lastHello = time.Now()
		}
		if ver && time.Since(lastAnswer) > noAnswerAfter {
			why = fmt.Sprintf("screen not answering for %s, %d frames sent meanwhile", time.Since(lastAnswer).Round(time.Second), sent)
			break
		}
		// 送出所有待送的畫面
	drain:
		for {
			select {
			case b := <-sc.out:
				if err := sp.Write(b); err != nil {
					ok = false
					why = "write: " + err.Error()
					break drain
				}
				sent++
			default:
				break drain
			}
		}
		if !ok {
			break
		}
		// AMOLED 上沒有選的那份自訂動畫：傳過去（傳的時候螢幕不回 hello，傳完算有回應）
		if ver && animMaybeUpload(sc, sp) {
			lastAnswer, sent = time.Now(), 0
			continue
		}
		n, err := sp.Read(buf)
		if err != nil {
			why = "read: " + err.Error()
			break
		}
		if n > 0 {
			serMu.Lock()
			sc.stat.RX += n
			serMu.Unlock()
		}
		for _, c := range buf[:n] {
			if c == '\n' || c == '\r' {
				if handleDeviceLine(sc, string(line)) {
					lastAnswer, sent = time.Now(), 0
				}
				line = line[:0]
			} else if len(line) < 8192 { // WiFi 掃描結果一行可能 1-2 KB
				line = append(line, c)
			}
		}
	}
	return why, openedAt
}

// USB 連線斷了之後：螢幕卡住（一連上就寫入逾時，畫面全黑）、沒在解析資料（畫面 Disconnected）就重開它。
// 沒回過 hello 的埠可能是別的板子，只救一次（portrescue.go）
func recoverSerial(port, why string, openedAt time.Time, verified bool) {
	quickFail := strings.HasPrefix(why, "write:") && time.Since(openedAt) < 5*time.Second
	notAnswering := strings.HasPrefix(why, "screen not answering")
	portMu.Lock()
	r := rescue[port]
	if r == nil {
		r = &portRescue{}
		rescue[port] = r
	}
	last := r.last
	reset, skip := r.closed(time.Now(), verified, quickFail, notAnswering)
	if skip {
		skipPort[port] = time.Now().Add(quietSkip)
	}
	portMu.Unlock()
	switch {
	case reset && notAnswering:
		logf("%s: resetting the screen (not answering)", port)
		resetScreen(port)
	case reset:
		logf("%s is not reading, resetting the screen", port)
		resetScreen(port)
	case notAnswering:
		logf("%s: still not answering, already reset %s ago; reconnecting only", port, time.Since(last).Round(time.Second))
	case skip:
		logf("%s is still not reading, may not be a screen; not resetting it again, retry in %s", port, quietSkip)
	}
	time.Sleep(time.Second)
}

// 螢幕回報的負荷統計（韌體 1.7.2 起隨 hello 回應帶上；每個埠一份，受 portMu 保護）
type screenStats struct {
	have              bool
	up, bad, long     float64   // 上一次的開機秒數、累計解析失敗行數、累計過長丟掉的行數
	winLoop, winStrip float64   // 這 10 分鐘內最長的 loop / 一條畫面重畫（毫秒）
	winHeap           float64   // 這 10 分鐘內最少的剩餘記憶體
	lastSummary       time.Time // 上次寫摘要的時間
}

// 只在有意義時寫紀錄：螢幕重開機、有資料被丟掉、每 10 分鐘一行摘要
func noteScreenStats(port string, m map[string]interface{}) {
	portMu.Lock()
	defer portMu.Unlock()
	scr := scrStats[port]
	if scr == nil {
		scr = &screenStats{}
		scrStats[port] = scr
	}
	num := func(k string) float64 { v, _ := m[k].(float64); return v }
	up, loop, strip, bad, long, heap := num("up"), num("loop"), num("strip"), num("bad"), num("long"), num("heap")
	if scr.have && up+5 < scr.up {
		logf("%s: screen rebooted (was up %s, now %s)", port, time.Duration(scr.up)*time.Second, time.Duration(up)*time.Second)
		scr.bad, scr.long = 0, 0 // 重開機後累計歸零
	}
	if scr.have && (bad > scr.bad || long > scr.long) {
		logf("%s: screen dropped data: %.0f bad line(s), %.0f too long (since boot: %.0f / %.0f)", port, bad-scr.bad, long-scr.long, bad, long)
	}
	scr.up, scr.bad, scr.long = up, bad, long
	if loop > scr.winLoop {
		scr.winLoop = loop
	}
	if strip > scr.winStrip {
		scr.winStrip = strip
	}
	if heap > 0 && (scr.winHeap == 0 || heap < scr.winHeap) {
		scr.winHeap = heap
	}
	if !scr.have || time.Since(scr.lastSummary) >= 10*time.Minute {
		ps := ""
		if _, ok := m["ps"]; ok { // AMOLED（韌體 1.13.0 起）：PSRAM 剩多少、最大一塊，自訂動畫放不放得下看這個
			ps = fmt.Sprintf(", PSRAM free %.0fKB (largest %.0fKB)", num("ps"), num("psb"))
		}
		logf("%s: screen load: max loop %.0fms, max strip %.0fms, min free heap %.0fKB%s, up %s", port, scr.winLoop, scr.winStrip, scr.winHeap/1024, ps, time.Duration(up)*time.Second)
		scr.winLoop, scr.winStrip, scr.winHeap, scr.lastSummary = 0, 0, 0, time.Now()
	}
	scr.have = true
}

// 讓螢幕重新開機（先進燒錄模式再 RTS 重置，見 flasher.go rebootToApp），等它開機
func resetScreen(port string) {
	if s, err := openSerial(port); err == nil {
		usbJTAG := true
		for _, p := range findDisplayPortInfos() {
			if p.Name == port {
				usbJTAG = p.VID == "VID_303A"
			}
		}
		rebootToApp(s, usbJTAG)
		s.Close()
	}
	time.Sleep(3 * time.Second) // 等螢幕開機
}

// 處理螢幕送來的一行；回傳 true = 這是 hello 的回應（螢幕還在正常解析資料）
func handleDeviceLine(sc *screenConn, l string) (answered bool) {
	l = strings.TrimSpace(l)
	if !strings.HasPrefix(l, "{") {
		return false
	}
	var m map[string]interface{}
	if json.Unmarshal([]byte(l), &m) != nil {
		return false
	}
	if _, ok := m["aimon"]; ok {
		answered = true
		serMu.Lock()
		if !sc.stat.Verified {
			fw, _ := m["fw"].(string)
			hw, _ := m["hw"].(string)
			extra := "" // AMOLED 從哪個 app 區開機、是不是剛經 WiFi 更新還沒確認的新版（韌體 1.12.1 起，除錯用）
			if app, ok := m["app"].(float64); ok {
				extra = fmt.Sprintf(", app%d", int(app))
				if m["pv"] == 1.0 {
					extra += " pending"
				}
			}
			logf("%s: screen answered (fw %s, hw %s%s)", sc.stat.Port, orDash(devFW(fw)), orDash(devHW(hw)), extra)
		}
		sc.stat.Verified = true
		// 只收韌體真的會送的格式（devinfo.go）：這些字串會顯示在設定視窗
		if fw, ok := m["fw"].(string); ok {
			sc.stat.FW = devFW(fw)
		}
		if hw, ok := m["hw"].(string); ok {
			sc.stat.HW = devHW(hw)
		}
		if id, ok := m["id"].(string); ok {
			sc.stat.ID = devID(id)
		}
		sc.stat.WF = m["wf"] == 1.0
		sc.stat.OTA = m["ota"] == 1.0
		v, ok := m["av"].(float64)
		sc.stat.Anim = ok
		if ok {
			sc.stat.AV = uint32(v)
		}
		mic, micx := m["mic"] == 1.0, m["micx"] == 1.0
		if mic != sc.stat.Mic || micx != sc.stat.MicX {
			if mic || micx || sc.stat.Mic {
				logf("%s: screen mic=%v blocked=%v", sc.stat.Port, mic, micx)
			}
			sc.stat.Mic, sc.stat.MicX = mic, micx
		}
		port := sc.stat.Port
		serMu.Unlock()
		if _, ok := m["up"]; ok { // 韌體 1.7.2 起才有
			noteScreenStats(port, m)
		}
	}
	if v, ok := m["wst"]; ok {
		noteWifiState(sc, v)
	}
	if v, ok := m["wscan"]; ok {
		scan := parseWifiScan(v, m["err"] == 1.0, time.Now().Unix())
		serMu.Lock()
		sc.stat.Scan = &scan
		serMu.Unlock()
	}
	if m["ev"] == "btn" {
		answered = true           // 按鍵事件也代表螢幕活著
		claudeCode.AckQuestions() // 「等你回覆」的黃燈也標為已讀
		state.Acknowledge()
		rescan()
	}
	return answered
}

// 畫面送給所有連線中的螢幕（測試畫面用；一般畫面用 queueFrameEach，每塊帶自己的設定）
func queueFrame(b []byte) {
	serMu.Lock()
	defer serMu.Unlock()
	for _, sc := range screens {
		enqueue(sc, b)
	}
}

func enqueue(sc *screenConn, b []byte) {
	select {
	case sc.out <- b:
	default: // 佇列滿了（螢幕沒在讀）：丟掉最舊的
		select {
		case <-sc.out:
		default:
		}
		select {
		case sc.out <- b:
		default:
		}
	}
}

// 共用的方向 / 亮度 / LED / 自動轉向（沒設過的螢幕用這個）；呼叫時要拿著 settingsMu
func defaultScreenEff() screenEff {
	b := settings.Brightness
	if b < 5 {
		b = 160
	}
	return screenEff{Bri: b, Rot: settings.Rotation & 3, Led: settings.Led, ARot: !settings.NoAutoRot, MG: micGainDefault}
}

func screenEffFor(key string) screenEff {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return defaultScreenEff().with(settings.Screens[key])
}

// 同一張畫面送給每塊螢幕，各自換上自己的方向 / 亮度 / LED
func queueFrameEach(f Frame) {
	type target struct {
		sc         *screenConn
		key, board string
		net        bool
	}
	serMu.Lock()
	ts := make([]target, 0, len(screens))
	for _, sc := range screens {
		ts = append(ts, target{sc, sc.stat.Key(), sc.stat.Board(), sc.stat.Net})
	}
	serMu.Unlock()
	for _, t := range ts {
		e := screenEffFor(t.key)
		g := f
		g.Bri, g.Rot, g.Led, g.ARot = e.Bri, e.Rot, e.Led, 0
		if e.ARot {
			g.ARot = 1
		}
		// 麥克風只有 AMOLED 有；一鍵更新前先關掉（螢幕重開回一般 USB 才能燒錄）。
		// WiFi 連線不送：USB 麥克風要插著電腦才有用，接充電器時切過去沒意義
		if t.board == "s3a175" { // 自訂動畫：要顯示哪一份（0 = Clawd）
			av := animWant()
			g.AV = &av
		}
		if t.board == "s3a175" && !t.net {
			mic := 0
			if e.Mic && !micHeldOff(t.key) {
				mic = 1
			}
			g.Mic = &mic
			mg := e.MG
			g.MG = &mg
		}
		b, _ := json.Marshal(g)
		enqueue(t.sc, append(b, '\n'))
	}
}

// 設定視窗用：每塊螢幕的狀態加上它實際用的設定
type screenView struct {
	serialStatus
	Key string    `json:"key"`
	Set screenEff `json:"set"`
}

func screenViews(scs []serialStatus) []screenView {
	out := make([]screenView, 0, len(scs))
	for _, s := range scs {
		out = append(out, screenView{s, s.Key(), screenEffFor(s.Key())})
	}
	return out
}

var (
	lastFrameMu   sync.Mutex
	lastFrameJSON string
	lastFrameSent time.Time
	lastFrame     Frame
	lastLights    string // 受 lastFrameMu 保護
)

func sendFrameNow() { pushFrame(true) }

// 畫面偵測、hook、擴充功能、每秒的心跳都會送畫面：算好到送出要一次做完，
// 不然先算好的舊畫面可能比新的晚送出，螢幕閃回上一個狀態（最多一秒）
var pushMu sync.Mutex

func pushFrame(force bool) {
	pushMu.Lock()
	defer pushMu.Unlock()
	demoMu.Lock()
	inDemo := time.Now().Before(demoUntil)
	demoMu.Unlock()
	if inDemo {
		return
	}
	f := state.BuildFrame()
	l := state.Lights() // 誰亮著、亮什麼（主燈只記顏色，分不出是哪一項）
	lastFrameMu.Lock()
	if l != lastLights {
		lastLights = l
		logf("lights: %s", l)
	}
	lastFrameMu.Unlock()
	f.Saver = saverMin()
	f.SaverSec = saverSec()
	f.Red = redThreshold()
	f.Bri = brightness()
	settingsMu.Lock()
	f.Rot = settings.Rotation & 3
	if !settings.NoAutoRot {
		f.ARot = 1
	}
	f.Led = settings.Led
	settingsMu.Unlock()
	f.Note, f.NK = currentNote(f.quota)
	f.Upd = updateAvailable()
	if stats != nil {
		f.D = stats.Today()
	}
	// 比較時忽略 now/age（每秒都會變）
	cmp := f
	cmp.Now, cmp.Age = 0, 0
	cb, _ := json.Marshal(cmp)
	lastFrameMu.Lock()
	changed := string(cb) != lastFrameJSON
	if changed || force || time.Since(lastFrameSent) > 3*time.Second {
		if f.AI != lastFrame.AI || f.St != lastFrame.St { // 主燈變化記下來（追查燈號用）
			logf("frame: %s %s o=%v", f.AI, f.St, f.O)
		}
		lastFrameJSON = string(cb)
		lastFrameSent = time.Now()
		lastFrame = f
		lastFrameMu.Unlock()
		queueFrameEach(f)
		return
	}
	lastFrameMu.Unlock()
}

func playDemo() {
	demoMu.Lock()
	demoUntil = time.Now().Add(13 * time.Second)
	demoMu.Unlock()
	now := time.Now().Unix()
	f := func(s string) { queueFrame([]byte(s + "\n")) }
	go func() {
		f(fmt.Sprintf(`{"ai":"claude","st":"working","p5":45,"pw":63,"r5":%d,"age":12,"now":%d,"o":[["claude","review"],["chatgpt","error"],["gemini","done"],["claude","working"],["claude","working"]]}`, now+7800, now))
		time.Sleep(3 * time.Second)
		f(fmt.Sprintf(`{"ai":"claude","st":"review","p5":45,"pw":63,"r5":%d,"age":3,"now":%d,"o":[["claude","done"],["gemini","working"]]}`, now+7800, now))
		time.Sleep(3 * time.Second)
		f(fmt.Sprintf(`{"ai":"chatgpt","st":"done","age":5,"now":%d,"o":[["gemini","working"]]}`, now))
		time.Sleep(3 * time.Second)
		f(fmt.Sprintf(`{"ai":"claude","st":"error","msg":"Usage limit","p5":97,"pw":80,"r5":%d,"age":1,"now":%d,"o":[]}`, now+1500, now))
		time.Sleep(3 * time.Second)
		demoMu.Lock()
		demoUntil = time.Time{}
		demoMu.Unlock()
		sendFrameNow()
	}()
}

// ---------------- 視窗（WebView2，停在 claude.ai 上以便查額度）----------------

const restURL = "https://claude.ai/api/organizations" // 很輕量的頁面；狀態頁會畫在它上面
const loginURL = "https://claude.ai/login"

var (
	wv          webview2.WebView
	hwnd        uintptr
	oldWndProc  uintptr
	loginState  = "unknown" // unknown / in / out
	loginMu     sync.Mutex
	loginMode   bool
	lastUsageOK time.Time
)

func showWindow() {
	procShowWindow.Call(hwnd, swRestore)
	procShowWindow.Call(hwnd, swShow)
	procSetForeground.Call(hwnd)
}

func hideWindow() { procShowWindow.Call(hwnd, swHide) }

func windowVisible() bool {
	r, _, _ := procIsVisible.Call(hwnd)
	return r != 0
}

// 關閉視窗 = 隱藏（程式繼續在背景執行）
func subclassClose() {
	cb := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		if msg == wmClose {
			procShowWindow.Call(h, swHide)
			return 0
		}
		r, _, _ := procCallWindowPrc.Call(oldWndProc, h, msg, wp, lp)
		return r
	})
	gwlpWndProc := ^uintptr(3) // -4
	oldWndProc, _, _ = procSetWindowLong.Call(hwnd, gwlpWndProc, cb)
}

// 建立 WebView2 視窗時先暫停垃圾回收：go-webview2 把資料夾路徑的指標轉成整數交給 WebView2Loader，GC 看不到還有人在用，
// 剛好在那時候回收的話路徑會變成別的內容。2026-11-09 發生過一次：%LOCALAPPDATA%\AIMonitor 多了一個亂碼資料夾
// （名稱是當時正在讀的 Claude 紀錄），那次等於全新的瀏覽器、每一家都變成沒登入。建立完（一兩秒）就恢復
func newWebView(o webview2.WebViewOptions) webview2.WebView {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	return webview2.NewWithOptions(o)
}

func pollUsage() {
	if wv == nil {
		return
	}
	wv.Dispatch(func() { wv.Eval("window.__aimonPoll && window.__aimonPoll()") })
}

func onUsage(raw string) {
	var d struct {
		Login  *bool           `json:"login"`
		Usage  json.RawMessage `json:"usage"`
		Now    string          `json:"now"` // 伺服器的 Date 標頭
		Status int             `json:"status"`
		Error  string          `json:"error"`
		Diag   json.RawMessage `json:"diag"`
	}
	if json.Unmarshal([]byte(raw), &d) != nil {
		return
	}
	if d.Error != "" {
		logf("usage error: %s", d.Error)
		diagMu.Lock()
		usageErr, usageTmp = "JS 錯誤："+d.Error, false
		diagMu.Unlock()
		return
	}
	if d.Login == nil && d.Status != 0 {
		// claude.ai 暫時出錯（429、5xx）：不知道有沒有登入，維持原本的狀態，下次再讀
		logf("usage: claude.ai HTTP %d, will retry", d.Status)
		diagMu.Lock()
		usageErr, usageTmp = fmt.Sprintf("HTTP %d", d.Status), true
		diagMu.Unlock()
		return
	}
	if d.Login == nil {
		return
	}
	loginMu.Lock()
	wasLoginMode := loginMode
	if *d.Login {
		loginState = "in"
		loginMode = false
	} else {
		loginState = "out"
	}
	loginMu.Unlock()
	if !*d.Login {
		diagMu.Lock()
		usageSources = nil
		diagMu.Unlock()
	}
	if *d.Login {
		q, ok := Quota{}, false
		if len(d.Usage) > 0 && string(d.Usage) != "null" {
			q, ok = parseClaudeUsage(d.Usage)
			q.toLocalClock(d.Now, time.Now())
		}
		diagMu.Lock()
		usageTmp = false
		if ok {
			usageErr = ""
		} else {
			raw := string(d.Diag)
			if raw == "" {
				raw = string(d.Usage)
			}
			if len(raw) > 900 {
				raw = raw[:900]
			}
			usageErr = fmt.Sprintf("HTTP %d：%s", d.Status, raw)
			// 原始回應有組織名稱、帳號 ID，只留在設定視窗，不寫進紀錄
			var tried []struct {
				Status int `json:"status"`
			}
			json.Unmarshal(d.Diag, &tried)
			logf("usage failed: HTTP %d, tried %v", d.Status, tried)
		}
		diagMu.Unlock()
		if ok {
			logQuotaChange("claude", q, "")
			state.SetQuota("claude", q)
			quotaUpdated("claude", q)
			lastUsageOK = time.Now()
			src := parseUsageSources(d.Usage) // 沒有這項資料時是 nil，設定視窗的卡片跟著消失
			diagMu.Lock()
			usageSources = src
			diagMu.Unlock()
			pushFrame(false)
		}
	}
	if *d.Login && wasLoginMode {
		// 剛登入完成：回到狀態頁
		wv.Dispatch(func() { wv.Navigate(restURL) })
	}
}

func onCmd(cmd string) string {
	switch cmd {
	case "demo":
		playDemo()
	case "poll":
		pollUsage()
	case "fwupdate":
		startFirmwareUpdate("")
	case "fwretry":
		retryFirmwareUpdate()
	case "login:chatgpt":
		showProvider("chatgpt")
	case "login:gemini":
		showProvider("gemini")
	case "refresh":
		go refreshAll()
	default:
		if strings.HasPrefix(cmd, "bri:") {
			if n, err := strconv.Atoi(strings.TrimPrefix(cmd, "bri:")); err == nil && n >= 5 && n <= 255 {
				settingsMu.Lock()
				settings.Brightness = n
				settingsMu.Unlock()
				saveSettings()
				sendFrameNow()
			}
		}
		if strings.HasPrefix(cmd, "remind:") {
			if n, err := strconv.Atoi(strings.TrimPrefix(cmd, "remind:")); err == nil && n >= 0 && n <= 100 {
				settingsMu.Lock()
				settings.RemindAt = &n
				settingsMu.Unlock()
				saveSettings()
			}
		}
		if strings.HasPrefix(cmd, "rot:") {
			if n, err := strconv.Atoi(strings.TrimPrefix(cmd, "rot:")); err == nil && n >= 0 && n <= 3 {
				settingsMu.Lock()
				settings.Rotation = n
				settingsMu.Unlock()
				saveSettings()
				sendFrameNow()
			}
		}
		// 每塊螢幕的設定：scr:<key>:<bri|rot|led>:<值>（screenset.go applyScreenSetting）
		if strings.HasPrefix(cmd, "scr:") {
			if p := strings.SplitN(cmd, ":", 4); len(p) == 4 {
				settingsMu.Lock()
				if settings.Screens == nil {
					settings.Screens = map[string]*ScreenSet{}
				}
				ok := applyScreenSetting(settings.Screens, p[1], p[2], p[3])
				settingsMu.Unlock()
				if ok {
					saveSettings()
					sendFrameNow()
				}
			}
		}
		if cmd == "arot-on" || cmd == "arot-off" {
			settingsMu.Lock()
			settings.NoAutoRot = cmd == "arot-off"
			settingsMu.Unlock()
			saveSettings()
			sendFrameNow()
		}
		if strings.HasPrefix(cmd, "led:") {
			if n, err := strconv.Atoi(strings.TrimPrefix(cmd, "led:")); err == nil && n >= 0 && n <= 100 {
				settingsMu.Lock()
				settings.Led = n
				settingsMu.Unlock()
				saveSettings()
				sendFrameNow()
			}
		}
		if animCmd(cmd) { // 自訂動畫（anim_windows.go）
			return "ok"
		}
		if r, ok := wifiCmd(cmd); ok { // WiFi 分頁（wifiscreen_windows.go）
			return r
		}
		if strings.HasPrefix(cmd, "fwupdate:") { // 更新指定的螢幕（埠名稱）
			startFirmwareUpdate(strings.TrimPrefix(cmd, "fwupdate:"))
		}
		if cmd == "ext-on" || cmd == "ext-off" {
			setExtEnabled(cmd == "ext-on")
		}
		if cmd == "ext-folder" {
			openExtFolder()
		}
		if cmd == "cc-on" || cmd == "cc-off" {
			ccCmd(cmd == "cc-on")
		}
		if strings.HasPrefix(cmd, "toast-test") {
			showToast("額度重置提醒測試", "通知功能正常。額度重置前 5 分鐘和重置時會像這樣提醒你。")
		}
		if strings.HasPrefix(cmd, "saver:") {
			v := strings.TrimPrefix(cmd, "saver:")
			if v == "30s" { // 30 秒：新韌體看 ss，舊韌體只看得懂分鐘 → 當 1 分鐘
				settingsMu.Lock()
				settings.SaverMin, settings.SaverSec = 1, 30
				settingsMu.Unlock()
				saveSettings()
				sendFrameNow()
			} else if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 240 {
				settingsMu.Lock()
				settings.SaverMin, settings.SaverSec = n, 0
				settingsMu.Unlock()
				saveSettings()
				sendFrameNow()
			}
		}
	case "hide":
		wv.Dispatch(hideWindow)
	case "login":
		loginMu.Lock()
		loginMode = true
		loginMu.Unlock()
		wv.Dispatch(func() { wv.Navigate(loginURL) })
	case "logout-status":
		wv.Dispatch(func() { wv.Navigate(restURL) })
	case "autostart-on":
		self, _ := os.Executable()
		setAutostart(self)
		settingsMu.Lock()
		settings.NoAutostart = false
		settingsMu.Unlock()
		saveSettings()
	case "autostart-off":
		removeAutostart()
		settingsMu.Lock()
		settings.NoAutostart = true
		settingsMu.Unlock()
		saveSettings()
	case "appupdate":
		startAppUpdate()
	case "appcheck":
		kickUpdateCheck()
	case "updchk-on", "updchk-off":
		setUpdateCheck(cmd == "updchk-on")
	case "chatsync-on", "chatsync-off":
		setChatSync(cmd == "chatsync-on")
	case "quit":
		if !work.tryQuit() {
			return "flashing" // 設定視窗會說明要等韌體更新完
		}
		wv.Dispatch(func() { trayRemove(); wv.Terminate() })
	}
	return "ok"
}

func uiStatusJSON() string {
	scs := screenList()
	var ss serialStatus // 舊的單一螢幕欄位：第一個螢幕
	if len(scs) > 0 {
		ss = scs[0]
	}
	loginMu.Lock()
	ls := loginState
	loginMu.Unlock()
	lastFrameMu.Lock()
	lf := lastFrame
	lastFrameMu.Unlock()
	q := state.GetQuota("claude")
	var qj interface{}
	if q != nil {
		qj = map[string]interface{}{"p5": q.P5, "pw": q.PW, "r5": q.R5, "rw": q.RW, "age": int(time.Since(q.T).Seconds())}
	}
	diagMu.Lock()
	md, ue, ut := monitorDiag, usageErr, usageTmp
	srcs := append([]UsageSource{}, usageSources...) // 複製：解鎖後才編 JSON
	diagMu.Unlock()
	b, _ := json.Marshal(map[string]interface{}{
		"version": version, "releaseYear": releaseYear, "author": author, "serial": ss, "screens": screenViews(scs), "login": ls, "quota": qj,
		"items": state.Snapshot(), "frame": lf, "autostart": autostartEnabled(),
		"monitor": md, "usageErr": ue, "usageTmp": ut, "saverMin": saverMin(), "saverSec": saverSec(), "brightness": brightness(), "remindAt": int(remindThreshold()), "today": statsToday(), "week": statsWeek(), "claudeCode": claudeCodeStatus(), "rotation": rotation(), "autoRot": autoRot(), "led": ledPct(),
		"providers": providersStatus(), "firmware": firmwareStatus(), "appUpdate": appUpdateStatus(), "extension": extensionStatus(),
		"wifi": wifiStatusList(), "anim": animStatus(), "chatSync": claudeChats.Status(), "usageSources": srcs, "agy": agyStatus(), "refresh": refresh.view(time.Now(), quotaReadAt),
	})
	return string(b)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-scan" {
		scanMain(os.Args[2:]) // 偵測程式：同一個 exe 的另一個行程，不會回來
	}
	welcome, updated := installAndMaybeExit()
	loadSettings()
	claudeChats.SetEnabled(chatSyncEnabled())
	refreshAnimSel()
	logf("start v%s welcome=%v updated=%v", version, welcome, updated)

	evName, _ := windows.UTF16PtrFromString(showEventName)
	showEv, _ := windows.CreateEvent(nil, 0, 0, evName)
	qName, _ := windows.UTF16PtrFromString(quitEventName)
	quitEv, _ := windows.CreateEvent(nil, 0, 0, qName)
	go func() { // 新版要取代：結束自己
		windows.WaitForSingleObject(quitEv, windows.INFINITE)
		logf("quit requested by new version")
		for !work.tryQuit() { // 燒錄中：寫完才結束，否則螢幕會停在寫到一半
			time.Sleep(200 * time.Millisecond)
		}
		state.hist.Save()
		os.Exit(0)
	}()

	stats = NewStats(filepath.Join(appDir, "stats.json"))
	state.LoadQuotas(filepath.Join(appDir, "quota.json")) // 重開前最後讀到的額度（15 分鐘內），重開後第一分鐘也有額度
	state.hist = NewQuotaHist(filepath.Join(appDir, "quotahist.json"))
	startClaudeCodeServer()
	go serialLoop()
	go wifiLoop()
	go runMonitor(func(items []Item, cmode string) {
		claudeChats.Observe(items, cmode)
		afterScan(applyScan(items), false)
	})
	go orcaLoop()
	go func() { // 每秒重算（經過時間、綠燈過期），變化才送；至少每 3 秒送一次當心跳
		for range time.Tick(time.Second) {
			pushFrame(false)
		}
	}()

	wv = newWebView(webview2.WebViewOptions{
		DataPath:      filepath.Join(appDir, "WebView2"),
		AutoFocus:     true,
		WindowOptions: webview2.WindowOptions{Title: appTitle, Width: 460, Height: 700, Center: true},
	})
	if wv == nil {
		logf("WebView2 not available")
		msgBox("找不到 Microsoft Edge WebView2 執行環境，無法登入 Claude 查詢額度。\n\n燈號功能仍會正常運作。\n若需要額度，請安裝 WebView2 Runtime（Windows 11 已內建）。")
		select {} // 沒有視窗也繼續跑燈號
	}
	hwnd = uintptr(wv.Window())
	if !welcome {
		hideWindow()
	}
	subclassClose()

	wv.Bind("aimonUsage", func(raw string) string { onUsage(raw); return "ok" })
	wv.Bind("aimonConv", func(raw string) string { onConv(raw); return "ok" })
	go chatPollLoop(wv) // wv 建好、綁定完才開始（以前先啟動、每半秒讀全域 wv，跟這裡的寫入沒有同步）
	wv.Bind("aimonCmd", onCmd)
	wv.Bind("aimonStatus", func() string { return uiStatusJSON() })
	// 統計分頁的額度曲線：只在那一頁開著時每分鐘讀一次（資料比較多，不放進每秒的狀態）
	wv.Bind("aimonQuotaHist", func(ai string, days int) string {
		if days < 1 || days > 7 {
			days = 1
		}
		now := time.Now()
		b, _ := json.Marshal(map[string]interface{}{"now": now.Unix(), "samples": state.hist.Get(ai, now.Add(-time.Duration(days)*24*time.Hour))})
		return string(b)
	})
	wv.Init(uiJS)
	wv.Navigate(restURL)

	// ChatGPT / Gemini 的背景視窗（登入後讀取用量）
	createProviders()
	go providerLoop()
	go agyLoop()
	trayInit()
	registerToastApp()
	go reminderLoop()
	go updateLoop()

	// 第二次雙擊 → 打開視窗
	go func() {
		for {
			windows.WaitForSingleObject(showEv, windows.INFINITE)
			wv.Dispatch(func() {
				wv.Navigate(restURL)
				showWindow()
			})
		}
	}()
	// 額度：每 2 分鐘；等待登入時每 5 秒檢查一次
	go func() {
		t := 0
		for range time.Tick(5 * time.Second) {
			t += 5
			loginMu.Lock()
			lm := loginMode
			loginMu.Unlock()
			if lm || t%120 == 0 {
				pollUsage()
			}
		}
	}()

	_ = unsafe.Sizeof(0)
	wv.Run()
	state.hist.Save()
	trayRemove()
	logf("exit")
}

func statsToday() interface{} {
	if stats == nil {
		return nil
	}
	return stats.Today()
}

func statsWeek() interface{} {
	if stats == nil {
		return nil
	}
	return stats.Week()
}

func rotation() int {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return settings.Rotation & 3
}

func autoRot() bool {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return !settings.NoAutoRot
}

func ledPct() int {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return settings.Led
}
