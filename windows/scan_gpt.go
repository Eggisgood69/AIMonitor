package main

// ChatGPT App 的側邊欄（ChatGPT 與 Codex 模式的對話都列在這裡）：誰在跑、誰在等你核准、你正在看哪一個。
//
// 認對話用「那一列的編號」（UI Automation 的 RuntimeId），不用標題（1.19.15，2026-12-29 實測）：
//   - 標題會變：你打的那句話 → 寫到一半換成自動標題 → 寫完一兩秒後可能再改一次；同名的對話也很常見
//   - 編號在改名、寫完、側邊欄收合再打開時都不變；只有剛送出的一秒內會換一次（gptRelink 用標題接回來）
//   - 正在看的那一列，標題按鈕的 aria-current 是 page
// 畫面上照順序是：列（ListItem，名稱 = [未讀]標題[待核准]）→ 標題按鈕 → 在跑時的狀態「處理中」→ 釘選、封存按鈕

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	gptBusyRE = regexp.MustCompile(`(?i)^(處理中|processing)$`)
	gptFailRE = regexp.MustCompile(`(?i)^(任務失敗|task failed)$`)
	gptCurRE  = regexp.MustCompile(`(^|;)current=(page|true)(;|$)`)
	// 別的視窗送出的新對話，這個視窗還不知道標題時顯示的字（2026-12-30 實測「新對話」）
	gptNoNameRE = regexp.MustCompile(`(?i)^(新對話|new chat)$`)
)

const (
	gptAwayKeep  = 6 * 3600_000 // 毫秒：還在跑卻看不到那一列的，記多久
	gptRelinkFor = 10_000       // 毫秒：開始跑多久內可能換編號
	gptFastDone  = 3000         // 毫秒：換編號到寫完最快要多久（2026-12-30 實測只回一個字也要 3.6 秒）
	gptWinLoad   = 8000         // 毫秒：剛開的視窗多久內標題、列還沒載入完（實測 3～4 秒，多留一倍）
	gptLate      = 3000         // 毫秒：同一個對話寫完，別的視窗最多慢多久才知道（實測 1.1～2.3 秒）
)

type gptRow struct {
	id, title          string
	busy, wait, unread bool
	failed             bool // 列上有「任務失敗」的圖示
	cur                bool // 正在看的那一個
	other              bool // 別的視窗（不是正在看的那個）說它失敗
}

// 一個視窗上一次正在看的
type gptLook struct {
	title, id string
	front     bool // 那時是前景視窗
}

func (r gptRow) on() bool { return r.busy || r.wait }

// 列的名稱是不是這個標題（前後可能帶著「未讀」「待核准」）。
// 專案那一列的名稱是底下所有對話接起來，對不上自己的按鈕，不算對話。標題本身就用「未讀」開頭的，先當成標題
func gptRowState(row, title string) (ok, unread, wait bool) {
	row, title = strings.ToLower(strings.TrimSpace(row)), strings.ToLower(strings.TrimSpace(title))
	if title == "" {
		return false, false, false
	}
	for _, mark := range []string{"", "未讀", "unread"} {
		rest, has := strings.CutPrefix(row, mark)
		if !has {
			continue
		}
		if rest, has = strings.CutPrefix(strings.TrimLeftFunc(rest, unicode.IsSpace), title); !has {
			continue
		}
		switch strings.TrimSpace(rest) {
		case "":
			return true, mark != "", false
		case "待核准", "awaiting approval", "needs approval":
			return true, mark != "", true
		}
	}
	return false, false, false
}

// 照畫面順序的元素 → 畫面上的標題（Document 的名稱）、側邊欄每一列。
// 順便標出標題按鈕（uiNode.title）：對話叫「停止馬達」「允許清單」時，不能當成停止鈕、允許鈕
func gptRead(nodes []uiNode) (view string, rows []gptRow) {
	var r gptRow
	name, title, last := "", "", "" // 這一列的名稱、標題按鈕、最後看到的按鈕
	in, curSeen := false, false
	end := func() {
		if in && r.id != "" && title != "" {
			r.title = title
			rows = append(rows, r)
		}
		in = false
	}
	for i, e := range nodes {
		n := strings.TrimSpace(e.name)
		curSeen = curSeen || e.cur
		switch e.typ {
		case uiDocument:
			if view == "" {
				view = n
			}
		case uiListItem:
			end()
			r, name, title, last, in = gptRow{id: e.id, cur: e.cur}, n, "", "", true
		case uiButton:
			if !in || n == "" {
				continue
			}
			last = n
			if title != "" {
				continue
			}
			if ok, unread, wait := gptRowState(name, n); ok {
				title, r.unread, r.wait, r.cur = n, unread, wait, r.cur || e.cur
				nodes[i].title = true
			}
		case uiStatusBar, uiImage:
			// 只認緊跟在標題後面的：最後一列之後還有整個對話內容
			if in && title != "" && last == title {
				r.busy = r.busy || e.typ == uiStatusBar && gptBusyRE.MatchString(n)
				r.failed = r.failed || e.typ == uiImage && gptFailRE.MatchString(n)
			}
		}
	}
	end()
	for i, e := range nodes { // 對話最上面也有一顆標題按鈕
		nodes[i].title = e.title || e.typ == uiButton && view != "" && strings.TrimSpace(e.name) == view
	}
	if !curSeen { // 沒有任何「正在看」的標記（App 改版）：退回用標題認，剛好一個才算
		if i := gptOnly(rows, view, nil); i >= 0 {
			rows[i].cur = true
		}
	}
	return view, rows
}

// 標題是 title 的那一列（剛好一個才算，不然是 -1）；skip = 不要算的
func gptOnly(rows []gptRow, title string, skip func(id string) bool) int {
	found := -1
	for i, r := range rows {
		if !strings.EqualFold(r.title, title) || skip != nil && skip(r.id) {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	return found
}

// 紀錄、主程式認這一項用的 key：編號最後一段（同一個視窗裡不會重複）。沒有列的對話沒有編號，用視窗代號加標題（gptAim）
func (s *scanner) gptKey(id string) string {
	k := gptBgKey + id[strings.LastIndex(id, ".")+1:]
	for _, c := range s.bgGPT {
		if c.key == k {
			return gptBgKey + id
		}
	}
	return k
}

// ChatGPT App 一個視窗的畫面
type gptWin struct {
	h     uintptr
	front bool // 是前景視窗
	view  string
	rows  []gptRow
	names []string // 按鈕

	loading bool // 剛開、還沒載入完（gptLoaded）
}

func newGPTWin(h uintptr, front bool, nodes []uiNode) gptWin {
	w := gptWin{h: h, front: front}
	w.view, w.rows = gptRead(nodes) // 要先讀：會標出哪些按鈕是標題
	w.names = buttonNames(nodes)
	return w
}

// 開好幾個視窗：畫面上的對話看其中一個（前景的；都不在前景就沿用上一個），側邊欄每個視窗的都看，合成一份
func (s *scanner) gptPick(wins []gptWin, now int64) gptWin {
	if len(wins) == 0 {
		return gptWin{}
	}
	wins = s.gptLoaded(wins, now)
	main := slices.IndexFunc(wins, func(w gptWin) bool { return w.front && len(w.names) > 0 })
	if main < 0 {
		main = slices.IndexFunc(wins, func(w gptWin) bool { return w.h == s.gptMainWin })
	}
	if main < 0 {
		main = max(0, slices.IndexFunc(wins, func(w gptWin) bool { return len(w.rows) > 0 }))
	}
	out := wins[main]
	s.gptMainWin = out.h
	out.rows = s.gptMerge(wins, main)
	return out
}

// 剛開的視窗還沒載入完，當成空白的新對話：標題先是空白、再來是你打的那句話、最後才是自動標題，會被當成另一個對話
// （在跑的對話「在新視窗中開啟」時亮三個燈、算三次，1.19.17 修）。別的視窗沒有在跑、或標題認得就照看。
// AIMonitor 剛啟動時就開著的一樣早看到，照看
func (s *scanner) gptLoaded(wins []gptWin, now int64) []gptWin {
	s.gptForget(wins)
	first := now
	for _, w := range wins {
		if len(w.names) == 0 {
			continue // 讀不到的不算
		}
		if s.gptSince[w.h] == 0 {
			s.gptSince[w.h] = now
		}
		first = min(first, s.gptSince[w.h])
	}
	young := func(w gptWin) bool { return s.gptSince[w.h] > first && now-s.gptSince[w.h] < gptWinLoad }
	known := map[string]bool{}
	know := func(title string) { known[strings.ToLower(title)] = true }
	for _, w := range wins {
		if young(w) {
			continue
		}
		know(w.view)
		run := slices.ContainsFunc(w.names, isStop)
		for _, r := range w.rows {
			know(r.title)
			run = run || r.on()
		}
		if run {
			s.gptRanAt = now
		}
	}
	for _, c := range s.bgGPT {
		know(c.title)
	}
	if now-s.gptRanAt >= gptLate {
		return wins
	}
	out := slices.Clone(wins)
	for i, w := range out {
		run := slices.ContainsFunc(w.names, isStop) || slices.ContainsFunc(w.rows, func(r gptRow) bool { return r.cur && r.on() })
		if young(w) && (w.view == "" || gptBlank(w.view) || run && !known[strings.ToLower(w.view)]) {
			out[i] = gptWin{h: w.h, front: w.front, loading: true, view: "ChatGPT", names: []string{"ChatGPT"}}
		}
	}
	return out
}

// 關掉的視窗，記著的都清掉：Windows 會把同一個代號給新的視窗用
func (s *scanner) gptForget(wins []gptWin) {
	gone := func(h uintptr) bool { return !slices.ContainsFunc(wins, func(w gptWin) bool { return w.h == h }) }
	maps.DeleteFunc(s.gptIDs, func(h uintptr, _ map[string]string) bool { return gone(h) })
	maps.DeleteFunc(s.gptViews, func(h uintptr, _ gptLook) bool { return gone(h) })
	maps.DeleteFunc(s.gptSince, func(h uintptr, _ int64) bool { return gone(h) })
	if len(wins) == 0 {
		clear(s.bgGPT)
		clear(s.gptRunIn)
		s.gptRows = nil
	}
}

// 每個視窗的側邊欄合成一份。視窗之間不同步（2026-12-29 實測）：「處理中」「未讀」、停止鈕只出現在送出的那個視窗，
// 別的視窗看起來一直是待命，所以有一個視窗說在跑就是在跑。例外（2026-12-30 實測）：跑到一半才開的視窗也看得到在跑
func (s *scanner) gptMerge(wins []gptWin, main int) []gptRow {
	var out []gptRow
	at := map[string]int{}        // 編號 → out 的第幾個
	saw := map[string][]uintptr{} // 編號 → 哪些視窗看得到它的狀態
	runs := map[string]uintptr{}  // 編號 → 哪個視窗說它在跑
	mark := func(w gptWin, id string, busy, wait bool) {
		saw[id] = append(saw[id], w.h)
		r := &out[at[id]]
		r.busy, r.wait = r.busy || busy, r.wait || wait
		if busy || wait {
			runs[id] = w.h
		}
	}
	readable := 0
	for _, w := range wins {
		if len(w.names) > 0 { // 沒有內容的小視窗不算
			readable++
		}
	}
	many := readable > 1
	curs := make([]string, len(wins)) // 每個視窗正在看的
	lists := make([][]gptRow, len(wins))
	for i, w := range wins {
		lists[i] = s.gptName(w, out, many)
		for _, r := range lists[i] {
			if r.cur {
				curs[i] = r.id
			}
			j, ok := at[r.id]
			if !ok {
				j = len(out)
				at[r.id] = j
				out = append(out, gptRow{id: r.id, title: r.title})
			}
			o := &out[j]
			if r.on() && !o.on() {
				o.title = r.title // 送出的那個視窗先知道新標題
			}
			o.unread, o.failed, o.other = o.unread || r.unread, o.failed || r.failed, o.other || r.failed && i != main
			mark(w, r.id, r.busy, r.wait)
		}
	}
	for _, running := range []bool{true, false} { // 有停止鈕的視窗先看：別的視窗可能也開著同一個對話
		for i, w := range wins {
			if len(w.names) == 0 || w.loading {
				continue // 讀不到、還沒載入完：不知道，上次看的先留著
			}
			stop, ask := slices.ContainsFunc(w.names, isStop), slices.ContainsFunc(w.names, reviewRE.MatchString)
			if (stop || ask) != running {
				continue
			}
			if curs[i] != "" {
				mark(w, curs[i], stop, false)
			} else if id := s.gptAim(w, lists[i], out, running, many); id != "" {
				if _, ok := at[id]; !ok { // 哪個側邊欄都沒有列，補一列
					at[id] = len(out)
					out = append(out, gptRow{id: id, title: w.view})
				}
				curs[i] = id
				mark(w, id, stop, ask)
				if stop {
					out[at[id]].title = w.view // 送出的那個視窗先知道新標題
				}
			}
			s.gptViews[w.h] = gptLook{w.view, curs[i], w.front}
		}
	}
	if id := curs[main]; id != "" {
		out[at[id]].cur = true
	}
	s.gptLost = false
	it := s.items[gptAppKey]
	tracked := func(id string) bool {
		return s.bgGPT[id] != nil && s.bgGPT[id].gen || it != nil && it.Gen && it.genConv == id
	}
	maps.DeleteFunc(s.gptRunIn, func(id string, _ uintptr) bool { return runs[id] == 0 && !tracked(id) })
	return slices.DeleteFunc(out, func(r gptRow) bool {
		h := s.gptRunIn[r.id]
		if runs[r.id] != 0 {
			s.gptRunIn[r.id] = runs[r.id]
			return false
		}
		if h == 0 {
			return false
		}
		if r.unread || r.failed || slices.Contains(saw[r.id], h) {
			delete(s.gptRunIn, r.id)
			return false
		}
		s.gptLost = s.gptLost || r.cur
		return true // 送出的那個視窗現在看不到（側邊欄收起來、讀不到）：別的視窗說待命不算數，當成看不到這一列
	})
}

// 一個視窗的列，編號換成第一次認得時的那個：同一個對話在每個視窗的編號不一樣。
// 沒看過的列，跟別的視窗的（rows）、之前記著的對標題；這個視窗自己看過的不算（換編號由 gptRelink 處理）。
// many = 現在開著兩個以上的視窗
func (s *scanner) gptName(w gptWin, rows []gptRow, many bool) []gptRow {
	ids := s.gptIDs[w.h]
	if ids == nil {
		ids = map[string]string{}
		s.gptIDs[w.h] = ids
	}
	var fresh, list []gptRow
	for _, r := range w.rows {
		if ids[r.id] == "" {
			if many && !r.cur && gptNoNameRE.MatchString(r.title) {
				continue // 別的視窗送出的，那邊正在看；這裡要等它有標題（寫完那一刻）才知道是哪一個
			}
			fresh = append(fresh, r)
		}
		list = append(list, r)
	}
	if len(fresh) > 0 {
		skip := map[string]bool{"": true}
		for _, id := range ids {
			skip[id] = true
		}
		var known []gptRow
		sent := s.gptSent(w)
		add := func(r gptRow) {
			if was, ok := sent[strings.ToLower(r.title)]; ok && s.gptElsewhere(r.id, w.h, rows) && !s.gptShared(was, r.id, w.h) {
				return // 在這個視窗剛送出的新對話，不是別的視窗正在跑的那個同名的
			}
			if !skip[r.id] {
				skip[r.id], known = true, append(known, r)
			}
		}
		for _, r := range slices.Concat(rows, s.gptRows) {
			add(r)
		}
		for _, id := range sortedKeys(s.bgGPT) {
			add(gptRow{id: id, title: s.bgGPT[id].title})
		}
		if it := s.items[gptAppKey]; it != nil && it.Gen {
			add(gptRow{id: it.genConv, title: it.genView})
		}
		// 不是在這個視窗送出的、卻在跑：是別的視窗正在跑的那個（跑到一半才開的視窗也看得到在跑）
		var rest []gptRow
		for _, r := range fresh {
			t := strings.ToLower(r.title)
			i := -1
			if _, ok := sent[t]; r.on() && !ok {
				i = slices.IndexFunc(known, func(k gptRow) bool { return strings.ToLower(k.title) == t && s.gptElsewhere(k.id, w.h, rows) })
			}
			if i < 0 {
				rest = append(rest, r)
				continue
			}
			ids[r.id] = known[i].id
			known = slices.Delete(known, i, i+1)
		}
		match := gptMatch(rest, known)
		for _, r := range rest {
			ids[r.id] = r.id
			if id := match[r.id]; id != "" {
				ids[r.id] = id
			}
		}
	}
	for i := range list {
		list[i].id = ids[list[i].id]
	}
	return list
}

// 在這個視窗剛送出的新對話，標題 → 原本的編號：上一次還在空白新對話、現在多了一列在跑（沒有原本的編號）；
// 或上一次就在跑、換了編號
func (s *scanner) gptSent(w gptWin) map[string]string {
	out, here := map[string]string{}, map[string]bool{}
	blank := gptBlank(s.gptViews[w.h].title)
	for _, r := range w.rows {
		id := s.gptIDs[w.h][r.id]
		here[id] = true
		if blank && id == "" && r.on() {
			out[strings.ToLower(r.title)] = ""
		}
	}
	for _, r := range s.gptRows {
		if !here[r.id] && s.gptRunIn[r.id] == w.h {
			out[strings.ToLower(r.title)] = r.id
		}
	}
	return out
}

// 換編號前是 was 的，跟別的視窗的 id 是不是同一個：那個視窗也有列出 was，這次一起換了編號
func (s *scanner) gptShared(was, id string, h uintptr) bool {
	for x, ids := range s.gptIDs {
		knows := func(want string) bool {
			for _, v := range ids {
				if v == want {
					return true
				}
			}
			return false
		}
		if x != h && was != "" && knows(was) && knows(id) {
			return true
		}
	}
	return false
}

func gptBlank(view string) bool { return strings.EqualFold(view, "ChatGPT") }

// 這個對話是不是在別的視窗跑（rows = 這一次別的視窗的列）
func (s *scanner) gptElsewhere(id string, h uintptr, rows []gptRow) bool {
	if slices.ContainsFunc(rows, func(r gptRow) bool { return r.id == id && r.on() }) {
		return true
	}
	x := s.gptRunIn[id]
	return x != 0 && x != h
}

// 還在算的對話：在跑，或寫完還沒看
func (s *scanner) gptHeld(id string) bool {
	it := s.items[gptAppKey]
	return s.bgGPT[id] != nil || it != nil && it.Gen && it.genConv == id
}

// 這個視窗正在看的對話沒有列在它自己的側邊欄裡（收起來、太舊）：用標題找是合起來的哪一列，分不出來就是空的。
// 同名的好幾個時，一直停在同一個標題就沿用上次的；在跑的先挑別的視窗沒說在跑的（在跑只有送出的那個視窗知道）。
// many = 現在開著兩個以上的視窗
func (s *scanner) gptAim(w gptWin, own, rows []gptRow, run, many bool) string {
	last := s.gptViews[w.h]
	stay := last.id != "" && strings.EqualFold(last.title, w.view)
	listed := func(rows []gptRow, id string) bool {
		return slices.ContainsFunc(rows, func(r gptRow) bool { return r.id == id })
	}
	if stay && listed(rows, last.id) {
		return last.id
	}
	// 哪個側邊欄都沒有列、還在算的：一直看著它就是它。不在前景的視窗不會是你切走，只有標題變了也是它（改名）
	if many && last.id != "" && !listed(rows, last.id) && s.gptHeld(last.id) && (stay || !w.front && !last.front) {
		return last.id
	}
	sent := run && gptBlank(last.title) // 剛在這個視窗送出新對話
	var same, idle []string
	for _, r := range rows {
		if !strings.EqualFold(r.title, w.view) || listed(own, r.id) {
			continue // 列在自己的側邊欄裡、卻沒有標成正在看的，不是它
		}
		if sent && s.gptElsewhere(r.id, w.h, rows) {
			continue // 別的視窗正在跑的那個同名的
		}
		same = append(same, r.id)
		if !r.on() {
			idle = append(idle, r.id)
		}
	}
	if len(same) == 1 {
		return same[0]
	}
	if len(idle) == 1 || len(idle) > 0 && run {
		return idle[0]
	}
	if len(same) > 0 || !many || w.view == "" || gptBlank(w.view) || !run {
		return "" // 只有一個視窗：由 app:chatgpt 看停止鈕就好。「ChatGPT」是空白新對話
	}
	// 哪個側邊欄都沒有列。別的視窗可能也開著它，所以要記得它在跑、是哪個視窗送出的
	if it := s.items[gptAppKey]; it != nil && it.Gen && it.genConv != "" && strings.EqualFold(it.genView, w.view) && !(sent && s.gptElsewhere(it.genConv, w.h, rows)) {
		return it.genConv // 剛切走又切回來
	}
	for _, id := range sortedKeys(s.bgGPT) {
		if c := s.bgGPT[id]; c.gen && strings.EqualFold(c.title, w.view) && !(sent && s.gptElsewhere(id, w.h, rows)) {
			return id
		}
	}
	if last.id != "" && s.gptRunIn[last.id] == w.h {
		return last.id // 一直有停止鈕，只有標題變了：改名
	}
	return fmt.Sprintf("%d|%s", w.h, strings.ToLower(w.view))
}

// 兩個視窗的列用標題互相對：from 的編號 → to 的編號。同名的好幾列時，兩邊一樣多才照順序對，不然不對
// （兩個視窗的順序一樣，2026-12-29 實測；狀態不能拿來對，只有送出的那個視窗知道）
func gptMatch(from, to []gptRow) map[string]string {
	group := func(rows []gptRow) map[string][]string {
		m := map[string][]string{}
		for _, r := range rows {
			k := strings.ToLower(r.title)
			m[k] = append(m[k], r.id)
		}
		return m
	}
	out, b := map[string]string{}, group(to)
	for k, ids := range group(from) {
		if len(ids) == len(b[k]) {
			for i, id := range ids {
				out[id] = b[k][i]
			}
		}
	}
	return out
}

// ChatGPT App 這一次的畫面：背景對話各一項，畫面上的那個是 app:chatgpt
func (s *scanner) gptApp(w gptWin, focused, hidden bool, now int64) *scanItem {
	s.gptTook = 0
	if len(w.names) == 0 {
		// 一顆按鈕都沒有 = 讀取失敗、畫面正在重新載入：不知道還在不在跑，不能當成寫完。1.5 秒後熄燈，讀得到時重新判斷
		it := s.items[gptAppKey]
		if it == nil {
			it = &scanItem{Item: Item{Key: gptAppKey, AI: "chatgpt"}}
			s.items[gptAppKey] = it
		}
		if s.gptBadAt == 0 {
			s.gptBadAt = now
		}
		if now-s.gptBadAt > stopGone {
			it.Gen, it.Review, it.genOffAt = false, false, 0
		}
		s.gptSide("", w.rows, false, focused, hidden, now)
		it.Focused, it.Hidden, it.seen = focused, hidden, now
		return it
	}
	s.gptBadAt = 0
	stop := slices.ContainsFunc(w.names, isStop)
	busy, wait, conv := s.gptSide(w.view, w.rows, stop, focused, hidden, now)
	it := s.items[gptAppKey]
	if s.gptLost && it != nil && it.Gen && !stop {
		it.Gen, it.genOffAt = false, 0 // 正在看的是別的視窗在跑的，那個視窗的側邊欄收起來了：不知道寫完沒，不算完成
	}
	it = s.updateConv(gptAppKey, "chatgpt", focused, w.names, now, w.view, conv, busy, wait)
	if i := slices.IndexFunc(w.rows, func(r gptRow) bool { return r.cur }); i >= 0 {
		r := w.rows[i]
		if stop || busy {
			it.badWas = r.failed // 還在跑就有的失敗標記是上一輪留下的，不管是哪個視窗的
		} else if it.FinishedAt == now && r.other && !it.badWas {
			it.Failed, it.Msg = true, "FAILED" // 送出的是別的視窗，只有那邊知道失敗
		}
	}
	if slices.ContainsFunc(w.rows, func(r gptRow) bool { return r.id == it.genConv }) {
		s.gptSeen = now
	}
	if s.gptTook != 0 && it.Gen {
		it.GenSince = s.gptTook // 點開一個早就在跑的：用它的開始時間，不是上一個對話的（codex.go 用開始時間配對）
	}
	it.Hidden = hidden
	return it
}

// 剛送出的對話會換一次編號：開始跑的 10 秒內編號不見、多了一個新的列（fresh）。
// 同名的（還在跑，或剛寫完、未讀）兩邊都剛好一個就是它；剩下的剛好一個不見、一個出現，而且還在跑的，標題不同也是它
// （同時換了編號和標題）。標題不同又沒在跑的不接：可能只是捲動、展開後露出來的舊對話，接了會多算一次完成
func (s *scanner) gptRelink(rows []gptRow, here map[string]bool, fresh func(id string) bool, now int64) {
	var gone []string
	for _, id := range sortedKeys(s.bgGPT) {
		if c := s.bgGPT[id]; !here[id] && c.gen && now-c.genSince < gptRelinkFor {
			gone = append(gone, id)
		}
	}
	titles, named := map[string]int{}, map[string][]string{}
	for _, id := range gone {
		titles[strings.ToLower(s.bgGPT[id].title)]++
	}
	var on []string // 新出現、在跑的
	for _, r := range rows {
		if !fresh(r.id) || !r.on() && !r.unread {
			continue
		}
		k := strings.ToLower(r.title)
		named[k] = append(named[k], r.id)
		if r.on() {
			on = append(on, r.id)
		}
	}
	link := map[string]string{}
	var left []string
	for _, id := range gone {
		k := strings.ToLower(s.bgGPT[id].title)
		if titles[k] == 1 && len(named[k]) == 1 {
			to := named[k][0]
			link[id], on = to, slices.DeleteFunc(on, func(x string) bool { return x == to })
		} else {
			left = append(left, id)
		}
	}
	if len(left) == 1 && len(on) == 1 && s.bgGPT[left[0]].goneAt == 0 {
		link[left[0]] = on[0]
	}
	for id, to := range link { // 全部配好才換：同一秒可能有好幾個
		s.bgGPT[to] = s.bgGPT[id]
		delete(s.bgGPT, id)
	}
}

// ChatGPT App 的背景對話，每個一個項目 app:chatgpt:bg:<編號>；正在看的那個由 app:chatgpt 負責。
// 等你核准時「處理中」和停止鈕都會消失，要靠「待核准」撐住，不然會先算一次完成。
// stop = 畫面上有停止鈕。回傳正在看的那一個在不在跑、是不是在等你核准、編號
func (s *scanner) gptSide(view string, rows []gptRow, stop, focused, hidden bool, now int64) (busy, wait bool, conv string) {
	here := map[string]bool{}
	byID := map[string]gptRow{}
	for _, r := range rows {
		here[r.id], byID[r.id] = true, r
		if r.cur && conv == "" {
			busy, wait, conv = r.busy || r.wait, r.wait, r.id
		}
	}
	// 看不到側邊欄時就點開、在跑了：app:chatgpt 正在算的就是這一個，背景那一項不能再算一次
	it := s.items[gptAppKey]
	mine := it != nil && it.Gen && it.genConv == "" && conv != "" && strings.EqualFold(byID[conv].title, it.genView)
	add := func(id string, since int64) *bgChat {
		c := s.bgGPT[id]
		if c == nil {
			c = &bgChat{key: s.gptKey(id)}
			s.bgGPT[id] = c
		}
		if !c.gen {
			c.gen, c.genSince, c.viewedAt, c.failed = true, since, 0, false
		}
		return c
	}
	prev := map[string]string{} // 上一次看到的列：編號 → 標題
	for _, r := range s.gptRows {
		prev[r.id] = r.title
	}
	taken := ""
	fresh := func(id string) bool {
		_, seen := prev[id]
		return !seen && s.bgGPT[id] == nil && id != taken
	}
	if it != nil && it.genConv != "" && it.genConv != conv {
		was := prev[it.genConv]
		if was == "" {
			was = it.genView
		}
		swapped := false // 畫面上的那個換了編號（規則跟 gptRelink 一樣），不是切到別的對話
		if it.Gen && now-it.GenSince < gptRelinkFor && !here[it.genConv] && conv != "" && fresh(conv) {
			run, named := stop || busy, strings.EqualFold(byID[conv].title, was)
			moved := slices.ContainsFunc(rows, func(r gptRow) bool { // 它換了編號，但你切到別的了
				return r.id != conv && fresh(r.id) && r.on() && strings.EqualFold(r.title, was)
			})
			// 換編號的同一次掃描不可能就寫完：同名、卻沒在跑，是切到另一個同名的（除非好幾秒沒看到這一列）
			done := now-s.gptSeen >= gptFastDone
			swapped = run && named || (run || named && done) && !moved
		}
		if swapped {
			it.genConv, taken = conv, conv
		} else if it.Gen && (conv != "" || view != it.View && here[it.genConv]) {
			// 換看別的對話了（或切到空白新對話，原本那一列還在）：確定不是停止鈕暫時不見，不用等 1.5 秒，馬上轉成背景對話。
			// 等的話，這段時間會被當成新的那個對話在跑，Codex 會配對錯，還沒看的完成變成看過
			c := add(it.genConv, it.GenSince)
			c.title = was
			if r := byID[it.genConv]; r.id != "" && !r.busy && !r.wait && !r.unread && !r.failed {
				c.viewedAt = now // 剛好在你切走的同一秒寫完，App 說你看過了：亮 8 秒就好
			}
			it.Gen, it.genOffAt = false, 0
		}
	}
	if len(rows) > 0 {
		s.gptRelink(rows, here, fresh, now)
		s.gptRows = slices.Clone(rows)
	}
	for _, r := range rows {
		if r.id != conv && (r.busy || r.wait) {
			add(r.id, now)
		}
	}
	for _, id := range sortedKeys(s.bgGPT) {
		c := s.bgGPT[id]
		r, ok := byID[id]
		if !ok {
			// 看不到這一列（側邊欄收起來、讀取失敗）：不知道還在不在跑，不能當成寫完。先記著、不亮，再看到時接著判斷
			if c.goneAt == 0 {
				c.goneAt = now
			}
			c.away = c.gen && now-c.goneAt > stopGone
			if c.away && now-c.goneAt > gptAwayKeep {
				delete(s.bgGPT, id)
				continue
			}
		} else {
			gone := c.goneAt // 從什麼時候開始看不到這一列
			c.title, c.goneAt = r.title, 0
			on := r.busy || r.wait
			if id == conv && (on || stop || mine) { // 點開了、還在跑：交給 app:chatgpt（上一輪寫完還沒熄的也不用留了）
				if c.gen {
					s.gptTook = c.genSince
				}
				delete(s.bgGPT, id)
				continue
			}
			// 側邊欄收起來的期間你看著它寫完，app:chatgpt 算過了（正在看的有時也標未讀）
			counted := id == conv && it != nil && it.genConv == "" && it.FinishedAt >= gone && strings.EqualFold(it.genView, r.title)
			if c.away && !on && (counted || !r.unread && !r.failed) {
				delete(s.bgGPT, id) // 看不到的期間寫完，而且你已經看過
				continue
			}
			if on {
				c.away, c.genOffAt, c.viewedAt = false, 0, 0
			}
			if r.wait && !c.review {
				c.reviewSince = now
			}
			c.review = r.wait
			if c.gen && !on {
				if c.genOffAt == 0 {
					c.genOffAt = now
				}
				if c.away || now-c.genOffAt > stopGone {
					c.gen, c.away, c.finishedAt, c.failed = false, false, now, r.failed
				}
			}
			if id == conv && !c.gen && focused && c.viewedAt == 0 {
				c.viewedAt = now // 點開看了：亮 8 秒後移除
			}
		}
		if c.viewedAt != 0 && now-c.viewedAt > bgViewedFor || !c.gen && now-c.finishedAt > bgKeepDone {
			delete(s.bgGPT, id)
			continue
		}
		it := Item{Key: c.key, AI: "chatgpt", Focused: c.viewedAt != 0 && focused, Gen: c.gen && !c.away, GenSince: c.genSince,
			Review: c.review && c.gen && !c.away, ReviewSince: c.reviewSince, FinishedAt: c.finishedAt, Failed: c.failed,
			Hidden: hidden, Buttons: []string{c.title}, Conv: id}
		if c.failed {
			it.Msg = "FAILED"
		}
		s.items[c.key] = &scanItem{seen: now, Item: it}
	}
	return busy, wait, conv
}

// 除錯用：App 改版、認不出來時看得出是哪裡
func gptNote(rows []gptRow) string {
	busy, wait, unread, cur := 0, 0, 0, 0
	for _, r := range rows {
		for v, n := range map[*int]bool{&busy: r.busy, &wait: r.wait, &unread: r.unread, &cur: r.cur} {
			if n {
				*v++
			}
		}
	}
	return fmt.Sprintf("ChatGPT 側邊欄 %d 列：處理中 %d、待核准 %d、未讀 %d、正在看 %d", len(rows), busy, wait, unread, cur)
}
