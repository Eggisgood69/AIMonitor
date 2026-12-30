package main

// Codex（ChatGPT App 的 Codex 模式、Codex CLI、IDE 擴充）：讀 ~/.codex/sessions 底下每個對話的紀錄檔（rollout-*.jsonl），
// task_started = 開始、task_complete = 完成、turn_aborted = 你中斷了（不算完成），轉成偵測項目（Key = "cx:<id 後 8 碼>"）。
// 為什麼不只看畫面：ChatGPT App 視窗關掉（縮到系統匣）後，UI Automation 讀到的畫面會停在關掉那一刻，
// 停止鈕、「處理中」一直都在，做完了也以為還在生成（2026-11 實測：晚了 36 秒，重新打開視窗才知道）。
// 紀錄裡沒有「等你核准」的事件，需審核還是看畫面（側邊欄「待核准」），視窗關掉時就沒有黃燈。
//
// ChatGPT App 畫面上的對話（app:chatgpt、app:chatgpt:bg:<編號>）跟紀錄是同一件事，不能亮兩個燈：
// 紀錄裡沒有對話標題，所以用「同時開始生成」配對（畫面上的對話開始生成的 5 秒內有 Codex 對話也開始）。
// 配對後畫面那一項不送出，改由紀錄這一項亮燈，只借用畫面的「正在看」和「待核准」。ChatGPT 聊天模式不寫紀錄，照舊看畫面。

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cxPairWindow = 5 * time.Second  // 畫面上開始生成跟紀錄裡 task_started 差多少以內算同一個對話
	cxStale      = 30 * time.Minute // 生成中卻這麼久沒寫紀錄：App 當掉或被關掉，當作已經結束（不亮完成）
	cxKeep       = 12 * time.Hour   // 最後一次動靜超過這麼久的對話不再追蹤
	cxTail       = 256 << 10        // 第一次看到的紀錄檔只讀最後這麼多（App 更新時搬進來的舊對話有好幾 MB）
	cxListEvery  = 3 * time.Second  // 多久重新列一次資料夾（新對話）
	cxAskGrace   = 1500 * time.Millisecond
	// 續聊較早的對話：紀錄寫回對話建立那天的資料夾，上面只看最近三天找不到。
	// 隔一段時間把整個 sessions 列一次（61 個檔約 26 ms），只收最近有寫入的
	cxOldEvery  = 15 * time.Second
	cxOldRecent = 10 * time.Minute
	// 紀錄的事件時間是寫入前產生的：比上次列資料夾早一點點的也算這次才寫的
	cxLiveSlack = 2 * time.Second
	// 啟動時看一眼舊紀錄檔最後一行的時間：先讀結尾 8 KB，最後一行太長（實測最長約 5 KB）才讀 64 KB
	cxPeekSmall = 8 << 10
	cxPeekLarge = 64 << 10
)

type cxThread struct {
	ID         string
	Cwd        string
	Desktop    bool // ChatGPT App 裡的 Codex（originator 是 codex… desktop）：才會跟畫面配對
	Orca       bool // Orca 裡的 Codex（originator 是 orca_desktop）
	Sub        bool // 子代理、guardian 審查：不單獨亮燈（主對話本身就還在跑）
	Gen        bool
	GenSince   int64
	FinishedAt int64
	// 這一輪（或剛結束的那輪）是定時任務自己跑的：不亮燈、不算統計，只有等你核准時亮黃燈。
	// 同一個對話裡你自己送的那幾輪照常亮，所以是看輪次、不是看對話
	auto    bool
	autoEnd int64 // 定時的那一輪什麼時候結束：畫面上同一輪也不要亮（不能記在 FinishedAt，會被當成新的完成）
	off     int64 // 讀到檔案的哪裡
	mod     time.Time
	size    int64     // 上次看到的檔案大小
	grewAt  time.Time // 自己看到檔案變大的時間（不是第一次讀）
	lastEvt int64     // 讀到的最後一筆事件時間（ms）
	// 事件時間在這之後的完成是 AIMonitor 還沒機會看到的（上次列資料夾之後才寫的）；啟動時看到的 = 啟動那一刻，之前的都是舊完成
	liveFrom int64
	finLive  bool             // FinishedAt 是 liveFrom 之後的完成：第一次送出就已經完成時，State 照樣亮燈、算統計
	started  bool             // 已經讀過開頭的 session_meta
	midLine  bool             // 從檔案中間開始讀：第一行不完整，跳過
	reviewer string           // 這一輪的 approvals_reviewer：user =「要求核准」、auto_review =「代我核准」
	asks     map[string]int64 // 要你核准的工具呼叫（call_id → 送出時間），有結果就移除
}

type Codex struct {
	mu      sync.Mutex
	dir     string // ~/.codex/sessions
	now     func() time.Time
	threads map[string]*cxThread // 紀錄檔路徑 → 狀態
	pairs   map[string]string    // ChatGPT App 的對話標題 → Codex 對話 id
	// 畫面項目的這一次生成（key@開始時間）→ Codex 對話 id：新對話生成到一半標題會從第一句話換成自動產生的標題，
	// 只靠標題的話配對就斷了、亮兩個燈（2026-11 實測）
	genPairs map[string]string
	listAt   time.Time
	oldAt    time.Time             // 上次整個 sessions 列一次（找續聊的舊對話）
	termFg   func() bool           // 前景是終端機 / 編輯器（claudecode.go），nil = 不知道
	viewing  func(cwd string) bool // 你正在 Orca 裡看這個資料夾的對話嗎（orca.go），nil = 不支援
	sizes    map[string]int64      // 整個列一次時每個紀錄檔的大小：變大了就是有人在寫（修改時間不可靠，見 active）
}

func NewCodex(dir string) *Codex {
	return &Codex{dir: dir, now: time.Now, threads: map[string]*cxThread{}, pairs: map[string]string{}, genPairs: map[string]string{}}
}

// 最後一次動靜：檔案修改時間、自己看到檔案變大的時間、紀錄裡最後一筆事件，取最晚的。
// Codex App 26.12（2026-12-12 實測）寫紀錄時檔案修改時間停在建立那一刻、大小照樣變大，
// 只看修改時間的話生成中一開始就被 cxStale 當成「30 分鐘沒寫」結束掉，呼吸燈不亮
func (t *cxThread) active() time.Time {
	a := t.mod
	if t.grewAt.After(a) {
		a = t.grewAt
	}
	if t.lastEvt > 0 {
		if e := time.UnixMilli(t.lastEvt); e.After(a) {
			a = e
		}
	}
	return a
}

// 每次掃描時呼叫：讀新的紀錄，把 Codex 對話加進偵測結果，拿掉跟它重複的 ChatGPT App 畫面項目
func (c *Codex) Merge(list []Item) []Item {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshLocked()
	return c.mergeLocked(list)
}

func (c *Codex) refreshLocked() {
	now := c.now()
	if c.dir == "" {
		return
	}
	if now.Sub(c.listAt) >= cxListEvery {
		live := cxLiveSince(c.listAt, now)
		c.listAt = now
		// 資料夾是對話開始的日期（本地時間）：今天、昨天、前天（跨午夜還在用的對話）
		for d := 0; d < 3; d++ {
			t := now.AddDate(0, 0, -d)
			day := filepath.Join(c.dir, t.Format("2006"), t.Format("01"), t.Format("02"))
			files, _ := filepath.Glob(filepath.Join(day, "rollout-*.jsonl"))
			for _, f := range files {
				if _, ok := c.threads[f]; ok {
					continue
				}
				if fi, err := os.Stat(f); err == nil && now.Sub(fi.ModTime()) < cxKeep {
					c.threads[f] = &cxThread{liveFrom: live}
				}
			}
		}
	}
	if now.Sub(c.oldAt) >= cxOldEvery {
		live := cxLiveSince(c.oldAt, now)
		c.oldAt = now
		first := c.sizes == nil
		sizes := map[string]int64{}
		filepath.WalkDir(c.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			sizes[p] = fi.Size()
			if _, ok := c.threads[p]; ok {
				return nil
			}
			// 修改時間最近，或上次列的時候就在、現在變大了（新版 Codex 的修改時間不會變）。
			// 兩次列之間開始又完成的一輪，第一次讀到就已經完成：liveFrom 讓它照樣亮燈（不然被當成舊完成）
			prev, had := c.sizes[p]
			if now.Sub(fi.ModTime()) < cxOldRecent {
				c.threads[p] = &cxThread{liveFrom: live}
			} else if !first && (!had || prev != fi.Size()) {
				c.threads[p] = &cxThread{grewAt: now, liveFrom: live} // 算一次動靜：不然修改時間很舊、還沒讀到事件，下面就先刪掉了
			} else if first {
				// 啟動（或更新後重開）：修改時間不可靠，也沒有上次的大小可比，正在生成的舊對話要看紀錄最後一行的時間。
				// 超過 cxStale 沒寫的就算在生成也會被當成結束，不用收；看不出時間的（最後一行太長）讀一次再說
				if ts, ok := cxPeekLast(p, fi.Size()); !ok {
					c.threads[p] = &cxThread{liveFrom: live}
				} else if now.Sub(ts) < cxStale {
					c.threads[p] = &cxThread{lastEvt: ts.UnixMilli(), liveFrom: live}
				}
			}
			return nil
		})
		c.sizes = sizes
	}
	for path, t := range c.threads {
		fi, err := os.Stat(path)
		if err != nil {
			delete(c.threads, path)
			continue
		}
		if t.started && fi.Size() != t.size {
			t.grewAt = now
		}
		t.size = fi.Size()
		// 先讀再決定要不要丟掉：啟動時看不出最後一行時間的舊對話要讀過才知道（讀過、沒變的不會再讀）
		if fi.Size() != t.off || !fi.ModTime().Equal(t.mod) {
			c.readLocked(path, t, fi.Size())
			t.mod = fi.ModTime()
		}
		if t.Gen && now.Sub(t.active()) > cxStale {
			t.Gen = false
		}
		if now.Sub(fi.ModTime()) > cxKeep && now.Sub(t.active()) > cxKeep && !t.Gen {
			delete(c.threads, path)
		}
	}
}

// 上次列資料夾的時間（留 cxLiveSlack）；第一次（剛啟動）= 現在：啟動前的完成都是舊的
func cxLiveSince(prev, now time.Time) int64 {
	if prev.IsZero() {
		return now.UnixMilli()
	}
	return prev.Add(-cxLiveSlack).UnixMilli()
}

// 紀錄檔最後一行（看得到開頭的）的時間。每行開頭都是 {"timestamp":"…"；只讀結尾一小段
func cxPeekLast(path string, size int64) (time.Time, bool) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	prefix := []byte(`{"timestamp":"`)
	for _, n := range []int64{cxPeekSmall, cxPeekLarge} {
		off := size - n
		if off < 0 {
			off = 0
		}
		buf := make([]byte, size-off)
		m, _ := f.ReadAt(buf, off)
		buf = buf[:m]
		var best time.Time
		for i := 0; i < len(buf); {
			if (i > 0 || off == 0) && bytes.HasPrefix(buf[i:], prefix) {
				rest := buf[i+len(prefix):]
				if q := bytes.IndexByte(rest, '"'); q > 0 {
					if ts, err := time.Parse(time.RFC3339Nano, string(rest[:q])); err == nil && ts.After(best) {
						best = ts
					}
				}
			}
			nl := bytes.IndexByte(buf[i:], '\n')
			if nl < 0 {
				break
			}
			i += nl + 1
		}
		if !best.IsZero() {
			return best, true
		}
		if off == 0 {
			break
		}
	}
	return time.Time{}, false
}

// 讀紀錄檔新增的部分（只處理完整的行；寫到一半的那行等下次）
func (c *Codex) readLocked(path string, t *cxThread, size int64) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	if !t.started {
		// 第一行是 session_meta（對話 id、資料夾、是不是子代理）；很長（含整份系統提示），只讀到換行。
		// 整行寫完才算讀過：剛建立的空檔、只寫了半行時下次再讀（以前先標成讀過，剛好掃到空檔的對話之後一直沒燈）
		r := bufio.NewReaderSize(f, 64<<10)
		line, err := r.ReadSlice('\n')
		if (err != nil && err != bufio.ErrBufferFull) || !c.metaLocked(t, line, r) {
			return
		}
		t.started = true
		if size > cxTail {
			t.off, t.midLine = size-cxTail, true // 舊對話只看最後一段：只需要知道最後的狀態
		}
	}
	if size < t.off {
		t.off = 0 // 檔案變短（被重寫）：從頭讀
	}
	if _, err := f.Seek(t.off, io.SeekStart); err != nil {
		return
	}
	buf, err := io.ReadAll(io.LimitReader(f, size-t.off))
	if err != nil {
		return
	}
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		return
	}
	t.off += int64(end + 1)
	for i, line := range bytes.Split(buf[:end+1], []byte{'\n'}) {
		if i == 0 && t.midLine {
			continue
		}
		c.lineLocked(t, line)
	}
	t.midLine = false
}

// 回傳 false = 這一行還沒寫完（下次再讀）；寫完但不是 session_meta 也回傳 true（不再重試）
func (c *Codex) metaLocked(t *cxThread, first []byte, r *bufio.Reader) bool {
	// session_meta 那行可能超過緩衝區：把剩下的接起來（最多 4 MB）
	line := append([]byte(nil), first...)
	for len(line) < 4<<20 && !bytes.HasSuffix(line, []byte{'\n'}) {
		more, err := r.ReadSlice('\n')
		line = append(line, more...)
		if err != nil && err != bufio.ErrBufferFull {
			break
		}
	}
	if !bytes.HasSuffix(line, []byte{'\n'}) && len(line) < 4<<20 {
		return false
	}
	var m struct {
		Type    string `json:"type"`
		Payload struct {
			ID         string          `json:"id"`
			Cwd        string          `json:"cwd"`
			Originator string          `json:"originator"`
			Source     json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &m) != nil || m.Type != "session_meta" {
		return true
	}
	t.ID, t.Cwd = m.Payload.ID, m.Payload.Cwd
	// 舊對話是「Codex Desktop」，2026-11 新開的對話是「codex_work_desktop」。Orca 開的是「orca_desktop」（2026-12-22 實測）：
	// 只看有沒有 desktop 的話會被當成 ChatGPT App 的對話，拿去跟 ChatGPT 的畫面配對
	org := strings.ToLower(m.Payload.Originator)
	t.Desktop = strings.HasPrefix(org, "codex") && strings.Contains(org, "desktop")
	t.Orca = strings.HasPrefix(org, "orca")
	t.Sub = bytes.Contains(m.Payload.Source, []byte(`"subagent"`))
	return true
}

// 要你核准的工具呼叫：要求權限（例如連網路、寫外部資料夾），或要在沙箱外執行指令（2026-11 實測的寫法）
var cxAskMarks = []string{"tools.request_permissions(", `sandbox_permissions:"require_escalated"`, `"sandbox_permissions":"require_escalated"`}

func (c *Codex) lineLocked(t *cxThread, line []byte) {
	// 快速過濾：只解析會用到的行（其他行很多、很長）
	if !bytes.Contains(line, []byte(`"task_`)) && !bytes.Contains(line, []byte(`"turn_aborted"`)) &&
		!bytes.Contains(line, []byte(`"turn_context"`)) && !bytes.Contains(line, []byte(`"call_id"`)) {
		return
	}
	var e struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Payload   struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Input     string `json:"input"`     // custom_tool_call
			Arguments string `json:"arguments"` // function_call
			Reviewer  string `json:"approvals_reviewer"`
			TurnID    string `json:"turn_id"`
			Attr      struct {
				Trigger string `json:"turn_trigger"` // 這一輪是誰開始的：composer = 你送的、automation_… = 定時任務
			} `json:"turn_attribution"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	ts, err := time.Parse(time.RFC3339Nano, e.Timestamp)
	if err != nil {
		return
	}
	ms := ts.UnixMilli()
	// 匯入的舊對話（Codex App 把別的地方的對話搬進來，2026-12-21 實測一次 5 個）：事件時間是匯入的那一刻、裡面的輪次是以前的，
	// 不是現在完成的。以前每個都亮一顆綠燈、算一次完成
	if strings.HasPrefix(e.Payload.TurnID, "external-import-turn") {
		return
	}
	if ms > t.lastEvt {
		t.lastEvt = ms
	}
	p := e.Payload
	switch e.Type {
	case "turn_context":
		t.reviewer = p.Reviewer
		return
	case "response_item":
		switch p.Type {
		case "custom_tool_call", "function_call":
			for _, m := range cxAskMarks {
				if p.CallID != "" && (strings.Contains(p.Input, m) || strings.Contains(p.Arguments, m)) {
					if t.asks == nil {
						t.asks = map[string]int64{}
					}
					t.asks[p.CallID] = ms
					break
				}
			}
		case "custom_tool_call_output", "function_call_output":
			delete(t.asks, p.CallID) // 有結果了：你回答了（或不用問）
		}
		return
	case "event_msg":
	default:
		return
	}
	switch p.Type {
	case "task_started":
		auto := strings.HasPrefix(p.Attr.Trigger, "automation")
		if !t.Gen || t.auto != auto {
			t.Gen, t.GenSince = true, ms
		}
		t.auto, t.asks = auto, nil
	case "task_complete":
		if t.auto {
			t.autoEnd = ms
		} else if t.Gen || t.FinishedAt == 0 {
			// 沒看到開始（只讀到最後一段）時也記下完成時間：舊的完成不會亮燈（finLive 是 false）
			t.FinishedAt, t.finLive = ms, ms >= t.liveFrom
		}
		t.Gen, t.asks = false, nil
	case "turn_aborted":
		t.Gen, t.asks = false, nil // 你中斷的：不算完成
	}
}

// 紀錄看起來在等你核准：「要求核准」模式下，要求權限 / 沙箱外執行的呼叫送出 cxAskGrace 後還沒有結果。
// 「代我核准」大多自動判斷、不會問你，不算。按過「一律允許」的指令不會再問、但紀錄分不出來，
// 所以只在看不到畫面時用（視窗關掉、Codex CLI），看得到畫面時以畫面上的「待核准」為準
func (t *cxThread) logReview(nowMs int64) (bool, int64) {
	if !t.Gen || t.reviewer != "user" {
		return false, 0
	}
	var since int64
	for _, at := range t.asks {
		if nowMs-at >= cxAskGrace.Milliseconds() && (since == 0 || at < since) {
			since = at
		}
	}
	return since != 0, since
}

func cxShort(id string) string {
	if len(id) > 8 {
		return id[len(id)-8:] // 前幾碼是時間，同一分鐘開的對話都一樣
	}
	return id
}

// ChatGPT App 畫面上的同一輪（開始 / 結束時間跟紀錄差不到 cxPairWindow）：
// done = 畫面已經看到它完成；不是的話 title 不是空的 = 畫面還停在它的生成中。title = 那個畫面項目的標題（可能讀不到）
func cxUITurn(list []Item, genSince, finishedAt int64) (done bool, title string) {
	w := cxPairWindow.Milliseconds()
	near := func(a, b int64) bool { return a != 0 && b != 0 && a-b > -w && a-b < w }
	for _, it := range list {
		if !strings.HasPrefix(it.Key, "app:chatgpt") {
			continue
		}
		if !it.Gen && near(it.FinishedAt, finishedAt) {
			return true, chatgptUIConv(it)
		}
		if it.Gen && near(it.GenSince, genSince) {
			title = chatgptUIConv(it)
		}
	}
	return false, title
}

// ChatGPT App 畫面項目是哪個對話：側邊欄的編號；看不到側邊欄時用標題。空的 = 還是空白的新對話，不知道
func chatgptUIConv(it Item) string {
	if it.Conv != "" {
		return "#" + it.Conv
	}
	if !strings.HasPrefix(it.Key, gptBgKey) {
		if it.View == "ChatGPT" { // 空白新對話的畫面標題：每個新對話都一樣，不能拿來認
			return ""
		}
		return it.View
	}
	return strings.TrimPrefix(it.Key, gptBgKey)
}

func (c *Codex) mergeLocked(list []Item) []Item {
	nowMs := c.now().UnixMilli()
	byID := map[string]*cxThread{}
	cx := map[string]*Item{}
	var order []string
	// 已經配好、畫面上那一項現在還在的。以前配的對不上了（側邊欄收起來只剩標題、標題又改了）就重新配，不然會亮兩個燈、算兩次
	here, paired := map[string]bool{}, map[string]bool{}
	for _, it := range list {
		if strings.HasPrefix(it.Key, "app:chatgpt") {
			here[chatgptUIConv(it)] = true
		}
	}
	for title, id := range c.pairs {
		if here[title] {
			paired[id] = true
		}
	}
	for _, t := range c.threads {
		if t.ID == "" || t.Sub || (t.GenSince == 0 && t.FinishedAt == 0) {
			continue
		}
		last := t.GenSince
		if t.FinishedAt > last {
			last = t.FinishedAt
		}
		if !t.Gen && nowMs-last > cxKeep.Milliseconds() {
			continue
		}
		label := "Codex"
		if t.Cwd != "" {
			label += " · " + filepath.Base(strings.ReplaceAll(t.Cwd, "\\", "/"))
		}
		byID[t.ID] = t
		rv, rvSince := t.logReview(nowMs)
		if t.auto && t.Desktop && !t.Gen && !paired[t.ID] {
			// 定時的那一輪第一次讀到就已經跑完：畫面上那一項（處理中、剛完成）也是它，配對起來才不會由畫面亮燈
			if _, title := cxUITurn(list, t.GenSince, t.autoEnd); title != "" && c.pairs[title] == "" {
				c.pairs[title], paired[t.ID] = t.ID, true
			}
		}
		if t.finLive && t.Desktop {
			done, genTitle := cxUITurn(list, t.GenSince, t.FinishedAt)
			if done {
				t.finLive = false // ChatGPT App 畫面已經亮過、算過這一輪（兩邊沒同時在生成，配對不起來）
			} else if genTitle != "" && c.pairs[genTitle] == "" && !paired[t.ID] {
				// 畫面還停在這一輪的生成中（視窗隱藏、畫面停住，或畫面比紀錄晚）：配對，由紀錄這一項亮完成，畫面那項不送
				c.pairs[genTitle], paired[t.ID] = t.ID, true
			}
		}
		// ChatGPT App 的對話要跟畫面配對才知道你是不是正在看；Orca 裡的問 Orca，其他的（Codex CLI、編輯器）跟 Claude Code 一樣看終端機
		focused := false
		if !t.Desktop {
			focused = c.viewing != nil && c.viewing(t.Cwd) || !t.Orca && c.termFg != nil && c.termFg()
		}
		cx[t.ID] = &Item{Key: "cx:" + cxShort(t.ID), AI: "chatgpt", Focused: focused, Gen: t.Gen, GenSince: t.GenSince, FinishedAt: t.FinishedAt,
			Review: rv, ReviewSince: rvSince, Buttons: []string{label}, freshFin: t.finLive && t.FinishedAt != 0}
		order = append(order, t.ID)
	}
	for title, id := range c.pairs {
		if byID[id] == nil {
			delete(c.pairs, title)
		}
	}
	for g, id := range c.genPairs {
		if byID[id] == nil {
			delete(c.genPairs, g)
		}
	}
	// AIMonitor 剛重開（例如裝新版）時正在生成的對話：開始時間是重開前，對不上。
	// 畫面上沒配對的生成中只有一個、紀錄裡也只有一個時，就是同一個（兩個以上分不出來，不猜）。
	// 畫面上比紀錄早很多就在跑的不是它：是 ChatGPT 聊天，剛好有 Codex（或定時任務）開始跑，配錯的話聊天的燈會不見（1.19.15 修）
	var uiOnly []string
	var uiSince int64
	var cxOnly []string
	for _, it := range list {
		if title := chatgptUIConv(it); strings.HasPrefix(it.Key, "app:chatgpt") && it.Gen && title != "" && c.pairs[title] == "" {
			uiOnly, uiSince = append(uiOnly, title), it.GenSince
		}
	}
	for id, t := range byID {
		if t.Desktop && t.Gen && !paired[id] {
			cxOnly = append(cxOnly, id)
		}
	}
	if len(uiOnly) == 1 && len(cxOnly) == 1 && byID[cxOnly[0]].GenSince-uiSince < cxPairWindow.Milliseconds() {
		c.pairs[uiOnly[0]], paired[cxOnly[0]] = cxOnly[0], true
	}
	out := list[:0:0]
	for _, it := range list {
		title := ""
		if strings.HasPrefix(it.Key, "app:chatgpt") {
			title = chatgptUIConv(it)
		}
		if title == "" {
			out = append(out, it)
			continue
		}
		id, ok := c.pairs[title]
		genKey := it.Key + "@" + strconv.FormatInt(it.GenSince, 10)
		if !ok && it.Gen {
			// 同一次生成、標題改了（只在生成中認：停了以後 GenSince 不變，換到別的對話會被誤認）
			if id, ok = c.genPairs[genKey]; ok {
				c.pairs[title] = id
			}
		}
		if !ok && it.Gen {
			// 畫面上這個對話剛開始生成：找同時開始的 ChatGPT App Codex 對話
			for tid, t := range byID {
				if t.Desktop && t.Gen && !paired[tid] {
					if d := t.GenSince - it.GenSince; d > -cxPairWindow.Milliseconds() && d < cxPairWindow.Milliseconds() {
						id, ok = tid, true
						c.pairs[title], paired[tid] = tid, true
						break
					}
				}
			}
		}
		x := cx[id]
		if !ok || x == nil {
			out = append(out, it)
			continue
		}
		if it.Gen {
			c.genPairs[genKey] = id
		}
		// 同一個對話：用紀錄的狀態，借畫面的「正在看」；看得到畫面時「待核准」以畫面為準（視窗關掉時畫面停住，改用紀錄）
		x.Focused = x.Focused || it.Focused
		if !it.Hidden {
			x.Review, x.ReviewSince = x.Gen && it.Review, it.ReviewSince
		}
	}
	sort.Strings(order)
	for _, id := range order {
		x := cx[id]
		if byID[id].auto {
			// 定時的那一輪：配對（上面）用的是真正的狀態，送出去的不算生成中，只留「等你核准」。
			// 之前你自己送的那輪還沒看的完成照樣亮著；從來沒有的話整項不送
			x.Gen = false
			if x.FinishedAt == 0 && !x.Review {
				continue
			}
		}
		out = append(out, *x)
	}
	return out
}
