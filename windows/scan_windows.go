package main

// 偵測程式：每秒讀一次桌面 App 的畫面，輸出一行 JSON 給 AIMonitor（runMonitor）。
// 跟主程式是同一個 AIMonitor.exe，用 -scan 啟動成另一個行程：讀某個 App 時可能整個卡住（那個 App 沒回應），
// 分開才能結束它重開，不會連主程式一起停住（stall.go、monmem.go）。
//
// 手動除錯：AIMonitor.exe -scan > scan.txt（沒有 -parent 就一直跑，Ctrl+C 結束）

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 桌面 App（行程名稱，不含 .exe）
var scanApps = []struct{ ai, proc string }{
	{"claude", "claude"},
	{"chatgpt", "chatgpt"},
	{"gemini", "gemini"}, // Google 的 Gemini 桌面程式（%LOCALAPPDATA%\Google\Gemini），停止鈕「停止回覆」跟網頁一樣
}

var scanBrowsers = map[string]bool{"chrome": true, "msedge": true, "brave": true, "opera": true, "vivaldi": true, "firefox": true, "arc": true}

var (
	procEnumWindows = user32.NewProc("EnumWindows")
	procGetWindow   = user32.NewProc("GetWindow")
	procIsIconic    = user32.NewProc("IsIconic")
)

const (
	gwOwner     = 4
	scanEvery   = time.Second
	scanMinRest = 50 * time.Millisecond
)

// 偵測程式每秒輸出的一行
type scanLine struct {
	Items []Item `json:"items"`
	Diag  string `json:"diag"`
	FG    string `json:"fg"`     // 前景視窗的行程名稱
	FGP   string `json:"fgPath"` // 前景是 Orca 時它的執行檔位置（用來找 orca 指令，orca.go）
	UIA   bool   `json:"uia"`
	CMode string `json:"cmode"` // Claude App 的模式（chat / code / 空的 = 讀不到），用來判斷你是不是正看著某個聊天（claudechat.go）
	Wins  string `json:"wins"`  // 記住的 App 視窗（w<ai>=<hwnd>,<hwnd>;…）：重開時交給下一個，縮到系統匣的視窗才讀得到
}

type winScanner struct {
	*scanner
	u          *uia
	appWins    map[string][]windows.HWND // 桌面 App → 看過的主視窗（隱藏後還能繼續讀）
	claudeWins map[windows.HWND]bool     // 確認過是 Claude App 聊天視窗的，不用每次再找網頁
	tracked    map[windows.HWND]bool     // 前景過的瀏覽器視窗：切走後仍持續追蹤，才能偵測到「背景完成」
	omni       map[windows.HWND]*comObj  // 瀏覽器視窗的網址列，避免每次搜尋整個畫面
	diag       []string
}

// -scan 啟動時走這裡，不會回來
func scanMain(args []string) {
	wins := ""
	for i := 0; i+1 < len(args); i += 2 {
		switch args[i] {
		case "-parent":
			if pid, err := strconv.Atoi(args[i+1]); err == nil {
				go exitWithParent(uint32(pid))
			}
		case "-wins":
			wins = args[i+1]
		}
	}
	go scanLoop(wins) // 不能用主執行緒：WebView2 套件載入時已經把它設成另一種 COM 模式
	select {}
}

func scanLoop(wins string) {
	runtime.LockOSThread()
	w := &winScanner{scanner: newScanner(), appWins: parseWins(wins), claudeWins: map[windows.HWND]bool{}, tracked: map[windows.HWND]bool{}, omni: map[windows.HWND]*comObj{}}
	for _, h := range w.appWins["browser"] {
		w.tracked[h] = true
	}
	delete(w.appWins, "browser")
	out := bufio.NewWriter(os.Stdout)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	u, err := newUIA()
	if err != nil { // 說明原因就結束，讓主程式過一會兒再開一次（留著的話只會一直回報「什麼都沒有」）
		enc.Encode(scanLine{Diag: err.Error(), Wins: wins})
		out.Flush()
		os.Exit(1)
	}
	w.u = u
	for {
		t0 := time.Now()
		line := w.scan(t0.UnixMilli())
		if enc.Encode(line) != nil || out.Flush() != nil {
			os.Exit(0) // 沒有人在讀了：主程式結束了
		}
		time.Sleep(max(scanEvery-time.Since(t0), scanMinRest))
	}
}

// 主程式結束就馬上跟著結束：更新時要換掉同一個 exe 檔，不能占著
func exitWithParent(pid uint32) {
	if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid); err == nil {
		windows.WaitForSingleObject(h, windows.INFINITE)
	}
	os.Exit(0)
}

func parseWins(s string) map[string][]windows.HWND {
	m := map[string][]windows.HWND{}
	for _, x := range strings.Split(strings.TrimPrefix(s, "w"), ";") {
		ai, list, _ := strings.Cut(x, "=")
		for _, h := range strings.Split(list, ",") {
			if n, err := strconv.ParseUint(h, 10, 64); err == nil && n != 0 {
				m[ai] = append(m[ai], windows.HWND(n))
			}
		}
	}
	return m
}

// 要交給下一個偵測程式的視窗：App 的和追蹤中的瀏覽器
func (w *winScanner) wins() string {
	m := map[string][]windows.HWND{"browser": w.trackedWins()}
	for ai, hs := range w.appWins {
		m[ai] = hs
	}
	return formatWins(m)
}

func (w *winScanner) trackedWins() []windows.HWND {
	hs := make([]windows.HWND, 0, len(w.tracked))
	for h := range w.tracked {
		hs = append(hs, h)
	}
	slices.Sort(hs) // 順序固定：兩個試算表時才不會每次換一個當「畫面上的」
	return hs
}

func formatWins(m map[string][]windows.HWND) string {
	var parts []string
	for _, ai := range sortedKeys(m) {
		var hs []string
		for _, h := range m[ai] {
			hs = append(hs, strconv.FormatUint(uint64(h), 10))
		}
		if len(hs) > 0 {
			parts = append(parts, ai+"="+strings.Join(hs, ","))
		}
	}
	return "w" + strings.Join(parts, ";")
}

// 執行中的行程：編號 → 小寫名稱（不含 .exe）
func processNames() map[uint32]string {
	m := map[uint32]string{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return m
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		m[e.ProcessID] = strings.TrimSuffix(strings.ToLower(windows.UTF16ToString(e.ExeFile[:])), ".exe")
	}
	return m
}

func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func windowPID(h windows.HWND) (pid uint32) {
	windows.GetWindowThreadProcessId(h, &pid)
	return pid
}

var (
	enumFound []windows.HWND // EnumWindows 的回呼用（只有掃描那條執行緒會用）
	enumCB    = syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		enumFound = append(enumFound, h)
		return 1
	})
)

// 每個行程的主視窗：最上面那個看得到、不屬於別的視窗的（跟 .NET 的 MainWindowHandle 一樣）
func mainWindows() map[uint32]windows.HWND {
	enumFound = enumFound[:0]
	procEnumWindows.Call(enumCB, 0)
	m := map[uint32]windows.HWND{}
	for _, h := range enumFound {
		if owner, _, _ := procGetWindow.Call(uintptr(h), gwOwner); owner != 0 || !windows.IsWindowVisible(h) {
			continue
		}
		if pid := windowPID(h); m[pid] == 0 {
			m[pid] = h
		}
	}
	return m
}

func (w *winScanner) scan(now int64) scanLine {
	fg := windows.GetForegroundWindow()
	fgPID := windowPID(fg)
	procs := processNames()
	fgName := procs[fgPID]
	w.diag = []string{"前景：" + fgName}
	mains := mainWindows()
	for _, a := range scanApps {
		w.scanApp(a.ai, a.proc, procs, mains, fg, now)
	}
	w.scanBrowsers(fg, scanBrowsers[fgName], procs, now)
	w.sweep(now)
	line := scanLine{Items: w.list(), Diag: strings.Join(w.diag, " ｜ "), FG: fgName, UIA: true, CMode: w.mode, Wins: w.wins()}
	if fgName == "orca" {
		line.FGP = processPath(fgPID)
	}
	return line
}

func (w *winScanner) scanApp(ai, proc string, procs map[uint32]string, mains map[uint32]windows.HWND, fg windows.HWND, now int64) {
	count := 0
	var pids []uint32
	for pid, n := range procs {
		if n == proc {
			count++
			if mains[pid] != 0 {
				pids = append(pids, pid)
			}
		}
	}
	var hs []windows.HWND
	have := map[windows.HWND]bool{}
	add := func(h windows.HWND) {
		if !have[h] {
			have[h] = true
			hs = append(hs, h)
		}
	}
	slices.Sort(pids)
	for _, pid := range pids {
		add(mains[pid])
	}
	for _, h := range w.appWins[ai] {
		// 視窗隱藏（例如按 X 縮到系統匣、App 還在背景跑）後就不是主視窗了，但用原本的 handle 還讀得到整個畫面：
		// 記住看過的視窗，還在、還是這個 App 的就繼續讀（縮小到工作列不受影響）
		if windows.IsWindow(h) && procs[windowPID(h)] == proc {
			add(h)
		}
	}
	w.appWins[ai] = hs
	if ai == "claude" {
		for h := range w.claudeWins {
			if !windows.IsWindow(h) {
				delete(w.claudeWins, h)
			}
		}
		var chat []windows.HWND
		for _, h := range hs {
			if w.isClaudeChat(h) {
				chat = append(chat, h)
			}
		}
		hs = chat
	}
	// 全部視窗都隱藏了：讀到的畫面可能停在隱藏那一刻（Chromium 不再更新，ChatGPT App 靠 nudge），讓 AIMonitor 知道（Codex 改看紀錄）。
	// 收起來或縮到工作列後，Windows 有時還說前景是它（2026-12-29 實測）：畫面上沒有就不算正在看，不然完成燈會自己熄
	hidden, shown := true, false
	for _, h := range hs {
		if windows.IsWindowVisible(h) {
			small, _, _ := procIsIconic.Call(uintptr(h))
			hidden, shown = false, shown || small == 0
		}
	}
	w.diag = append(w.diag, fmt.Sprintf("%s App：行程 %d 個、視窗 %d 個", ai, count, len(hs)))
	if len(hs) == 0 {
		if ai == "claude" {
			clear(w.bg)
		} else if ai == "chatgpt" {
			w.gptForget(nil)
		}
		return
	}
	focused := shown && procs[windowPID(fg)] == proc
	var names []string
	var it *scanItem
	switch ai {
	case "claude":
		var rows []sideRow
		for _, h := range hs {
			n, r := w.readClaude(h)
			names, rows = append(names, n...), append(rows, r...)
		}
		view, viewStop := viewTitle(names), false
		for _, n := range names {
			viewStop = viewStop || isStop(n)
		}
		busy, wait := w.claudeSide(rows, focused, view, now, viewStop)
		w.diag = append(w.diag, w.sideNote)
		it = w.update("app:claude", ai, focused, names, now, view, busy, wait)
	case "chatgpt":
		var wins []gptWin
		for _, h := range hs {
			wins = append(wins, newGPTWin(uintptr(h), h == fg, w.readGPT(h)))
		}
		p := w.gptPick(wins, now)
		w.diag = append(w.diag, gptNote(p.rows))
		it = w.gptApp(p, focused, hidden, now)
	default:
		for _, h := range hs {
			names = append(names, w.readButtons(h)...)
		}
		it = w.update("app:"+ai, ai, focused, names, now, viewTitle(names), false, false)
	}
	it.Hidden = hidden
}

// 視窗裡符合的元素。讀不到（視窗剛好關掉）就是空的
func (w *winScanner) read(h windows.HWND, cond, cache *comObj) []*comObj {
	root, err := w.u.window(h)
	if err != nil {
		return nil
	}
	defer root.release()
	els, _ := w.u.find(root, cond, cache)
	return els
}

func nodes(els []*comObj) []uiNode {
	out := make([]uiNode, len(els))
	for i, e := range els {
		out[i] = e.node()
	}
	return out
}

func (w *winScanner) readButtons(h windows.HWND) []string {
	els := w.read(h, w.u.btn, w.u.itemCache)
	defer releaseAll(els)
	return buttonNames(nodes(els))
}

// 這個視窗是不是 Claude App 的聊天視窗。App 的語音輸入有一個浮動小視窗（網頁是 claude-ui-generated://page/so-hud/…），
// 在別的程式裡講話時也會跳出來、變成行程的主視窗，講完那 1-2 秒上面有一顆就叫「Stop」的按鈕（2026-12-22 實測）：
// 照樣讀它的按鈕的話，每講一次話就多一次「生成中 → 完成」（綠燈誤亮、今日統計多算）。按鈕名稱跟真的停止鈕一樣，只能看視窗。
// 有網頁但都不是 claude.ai = 不是聊天；一個網頁都讀不到（剛打開）就照舊讀整個視窗
func (w *winScanner) isClaudeChat(h windows.HWND) bool {
	if w.claudeWins[h] {
		return true
	}
	docs := w.read(h, w.u.doc, w.u.docCache)
	defer releaseAll(docs)
	other := false
	for _, d := range docs {
		url := d.cachedStr(propValue)
		if claudeURLRE.MatchString(url) {
			w.claudeWins[h] = true
			return true
		}
		other = other || url != ""
	}
	return !other
}

// Claude App 自己的畫面 = 視窗裡最大的 claude.ai 網頁：App 的內建瀏覽器開著 claude.ai 時，那個網頁也有一組「Claude / Code」模式按鈕、
// 側邊欄、停止鈕，混進來會讀錯（2026-11-21 實測：兩組模式按鈕一組選 Code、一組選 Claude）。兩個都是 claude.ai，只能看大小：App 的佔滿整個視窗
func (w *winScanner) readClaude(h windows.HWND) (names []string, rows []sideRow) {
	names, rows, err := w.readClaudeOnce(h, w.u.claude)
	if err == nil {
		return names, rows
	}
	// 剛好在換頁：重新找網頁，按鈕和側邊欄分開讀，一邊讀不到不會連另一邊也沒有（停止鈕連續讀不到 1.5 秒就會誤亮完成）
	names, _, _ = w.readClaudeOnce(h, w.u.btn)
	_, rows, _ = w.readClaudeOnce(h, w.u.side)
	return names, rows
}

func (w *winScanner) readClaudeOnce(h windows.HWND, cond *comObj) (names []string, rows []sideRow, err error) {
	win, err := w.u.window(h)
	if err != nil {
		return nil, nil, err
	}
	defer win.release()
	docs, _ := w.u.find(win, w.u.doc, w.u.docCache)
	defer releaseAll(docs)
	root, best := win, 0.0
	for _, d := range docs {
		if a := d.area(); a > best && claudeURLRE.MatchString(d.cachedStr(propValue)) {
			root, best = d, a
		}
	}
	els, err := w.u.find(root, cond, w.u.itemCache)
	if err != nil {
		return nil, nil, err
	}
	defer releaseAll(els)
	ns := nodes(els)
	for i, n := range ns {
		if n.typ == uiButton {
			continue
		}
		r := sideRow{typ: n.typ, name: n.name, sel: n.sel}
		if needTitle(n.typ, n.name) {
			r.title = w.u.claudeRowTitle(els[i], n.name)
		}
		rows = append(rows, r)
	}
	return buttonNames(ns), rows, nil
}

// ChatGPT App 整個畫面一次拿回來（照畫面順序，scan_gpt.go 靠順序認每一列）
func (w *winScanner) readGPT(h windows.HWND) []uiNode {
	els := w.read(h, w.u.gpt, w.u.gptCache)
	defer releaseAll(els)
	out := make([]uiNode, len(els))
	web := windows.HWND(0)
	for i, e := range els {
		out[i] = e.gptNode()
		if web == 0 && out[i].id != "" {
			web = webWindow(out[i].id)
		}
	}
	if web != 0 {
		nudge(web)
	}
	return out
}

// 瀏覽器：只剩 Google 試算表裡的 Claude 側欄要看
func (w *winScanner) scanBrowsers(fg windows.HWND, fgBrowser bool, procs map[uint32]string, now int64) {
	if fgBrowser {
		w.tracked[fg] = true
	}
	const key = "web:claude:sheets"
	found, focused, view := false, false, ""
	var names []string
	for _, h := range w.trackedWins() {
		if !windows.IsWindow(h) || !scanBrowsers[procs[windowPID(h)]] {
			w.untrack(h)
			continue
		}
		url := w.browserURL(h)
		short := []rune(schemeRE.ReplaceAllString(url, ""))
		w.diag = append(w.diag, fmt.Sprintf("瀏覽器視窗 %d：%s", h, string(short[:min(40, len(short))])))
		if !sheetsRE.MatchString(url) {
			if h != fg {
				w.untrack(h) // 背景視窗已經不是 AI 網頁：不再追蹤
			}
			continue
		}
		if !found {
			view = sheetsCutRE.ReplaceAllString(url, "") // 換工作表、選儲存格會改 #gid= / range=，不算換對話
		}
		found, focused = true, focused || h == fg
		names = append(names, sheetsButtons(w.readButtons(h))...)
	}
	if found {
		w.update(key, "claude", focused, names, now, view, false, false)
	}
}

func (w *winScanner) untrack(h windows.HWND) {
	w.omni[h].release()
	delete(w.omni, h)
	delete(w.tracked, h)
}

func (w *winScanner) browserURL(h windows.HWND) string {
	if e := w.omni[h]; e != nil {
		if s, err := e.currentStr(propValue); err == nil {
			return s
		}
		e.release()
		delete(w.omni, h)
	}
	els := w.read(h, w.u.edit, w.u.docCache)
	var pick *comObj
	url := ""
	for _, e := range els {
		v := e.cachedStr(propValue)
		if hostRE.MatchString(v) || sheetsRE.MatchString(v) {
			pick, url = e, v
			break
		}
		if pick == nil && addrRE.MatchString(v) {
			pick, url = e, v
		}
	}
	for _, e := range els {
		if e != pick {
			e.release()
		}
	}
	if pick != nil {
		w.omni[h] = pick
	}
	return url
}

// 偵測程式跟著主程式一起結束，就算主程式當掉或被強制結束（Windows 幫忙關）
func killWithParent(pid int) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&scanJobInfo)), uint32(unsafe.Sizeof(scanJobInfo))); err == nil {
		var h windows.Handle
		if h, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
			err = windows.AssignProcessToJobObject(job, h)
			windows.CloseHandle(h)
		}
	}
	if err != nil {
		windows.CloseHandle(job)
		return err
	}
	if scanJob != 0 {
		windows.CloseHandle(scanJob) // 上一個已經結束了
	}
	scanJob = job // 一直開著：主程式結束時 Windows 會關掉它，偵測程式就跟著結束
	return nil
}

var (
	scanJob windows.Handle
	// 放全域變數：SetInformationJobObject 收的是 uintptr，區域變數的位址呼叫途中可能被 Go 搬走
	scanJobInfo = windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE}}
)

func scanExe() string {
	self, err := os.Executable()
	if err != nil {
		return filepath.Join(appDir, "AIMonitor.exe")
	}
	return self
}
