package main

// ChatGPT App 的側邊欄（ChatGPT 與 Codex 模式的對話都列在這裡）：誰在跑、誰在等你核准、你正在看哪一個。
//
// 認對話用「那一列的編號」（UI Automation 的 RuntimeId），不用標題（1.19.15，2026-12-29 實測）：
//   - 標題會變：你打的那句話 → 寫到一半換成自動標題 → 寫完一兩秒後可能再改一次；同名的對話也很常見
//   - 編號在改名、寫完、側邊欄收合再打開時都不變；只有剛送出的一秒內會換一次（gptRelink 用標題接回來）
//   - 正在看的那一列，標題按鈕的 aria-current 是 page
//   - 側邊欄收起來時看不到列，只剩標題；標題變了是改名還是切走，看輸入框的編號（gptBox）
// 畫面上照順序是：列（ListItem，名稱 = [未讀]標題[待核准]）→ 標題按鈕 → 在跑時的狀態「處理中」→ 釘選、封存按鈕

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	gptBusyRE = regexp.MustCompile(`(?i)^(處理中|processing)$`)
	gptFailRE = regexp.MustCompile(`(?i)^(任務失敗|task failed)$`)
	gptCurRE  = regexp.MustCompile(`(^|;)current=(page|true)(;|$)`)
)

const (
	gptAwayKeep  = 6 * 3600_000 // 毫秒：還在跑卻看不到那一列的，記多久
	gptRelinkFor = 10_000       // 毫秒：開始跑多久內可能換編號
	gptFastDone  = 3000         // 毫秒：換編號到寫完最快要多久（2026-12-30 實測只回一個字也要 3.6 秒）
)

type gptRow struct {
	id, title          string
	busy, wait, unread bool
	failed             bool // 列上有「任務失敗」的圖示
	cur                bool // 正在看的那一個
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

// 紀錄、主程式認這一項用的 key，不能重複：編號最後一段（同一個視窗裡不會重複）；第二個以後的視窗用整個編號
func (s *scanner) gptKey(id string) string {
	used := func(k string) bool { // 換過編號的還用著舊編號的 key
		for _, c := range s.bgGPT {
			if c.key == k {
				return true
			}
		}
		return false
	}
	k := gptBgKey + id[strings.LastIndex(id, ".")+1:]
	if s.gptItem != gptAppKey || used(k) {
		k = gptBgKey + id
	}
	for used(k) {
		k += "+"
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
	box   string   // 輸入框的編號
}

func newGPTWin(h uintptr, front bool, nodes []uiNode) gptWin {
	w := gptWin{h: h, front: front}
	w.view, w.rows = gptRead(nodes) // 要先讀：會標出哪些按鈕是標題
	w.names, w.box = buttonNames(nodes), gptBox(nodes)
	return w
}

// 輸入框的編號：看著同一個對話時，寫完、改標題都不變，切到別的對話一定不一樣（2026-12-31 實測，ChatGPT、Codex 模式都是）。
// 只能用來確定「還是同一個」：Codex 模式切走再切回來會換一個，不一樣不代表切走了。別的輸入框（搜尋、改名）不是這個 class
func gptBox(nodes []uiNode) string {
	var ids []string
	for _, e := range nodes {
		if e.typ == uiEdit && e.id != "" && strings.Contains(e.class, "ProseMirror") {
			ids = append(ids, e.id)
		}
	}
	return strings.Join(ids, " ")
}

// 能不能靠輸入框認畫面上的對話。看得到正在看的那一列就用列的編號；有看不到的背景對話還在跑，
// 畫面上的可能就是它（改了標題認不出來），它（或 Codex 紀錄）會自己算，再算就算兩次：寧可少算
func (s *scanner) gptBoxOnly(rows []gptRow) bool {
	for id, c := range s.bgGPT {
		if c.gen && !slices.ContainsFunc(rows, func(r gptRow) bool { return r.id == id }) {
			return false
		}
	}
	return !slices.ContainsFunc(rows, func(r gptRow) bool { return r.cur })
}

// 一個視窗這一次的畫面：背景對話各一項，畫面上的那個是 app:chatgpt（第二個以後的視窗是 app:chatgpt:win:<代號>）。
// look = 你正在看的是別的視窗，那裡的對話標題（空的 = 沒有）：同一個對話開在兩個視窗，在哪邊看都算看過
func (s *scanner) gptApp(w gptWin, focused bool, look string, hidden bool, now int64) {
	s.gptTook = nil
	if len(w.names) == 0 {
		// 一顆按鈕都沒有 = 讀取失敗、畫面正在重新載入：不知道還在不在跑，不能當成寫完。1.5 秒後熄燈，讀得到時重新判斷
		it := s.items[s.gptItem]
		if it == nil {
			it = &scanItem{Item: Item{Key: s.gptItem, AI: "chatgpt"}}
			s.items[s.gptItem] = it
		}
		if s.gptBadAt == 0 {
			s.gptBadAt = now
		}
		if now-s.gptBadAt > stopGone {
			it.Gen, it.Review, it.genOffAt = false, false, 0
		}
		s.gptSide("", w.rows, focused, look, hidden, now)
		it.Focused, it.Hidden, it.seen, it.genBox = focused, hidden, now, ""
		return
	}
	s.gptBadAt = 0
	last := scanItem{}
	if it := s.items[s.gptItem]; it != nil {
		if last = *it; w.box != "" && w.box == it.genBox && w.view != "" && !gptBlank(it.genView) && s.gptBoxOnly(w.rows) {
			it.genView = s.same(w.view) // 還是在跑（或剛寫完）的那個對話，只是改了標題
		}
	}
	if rows := w.rows; look != "" {
		if len(rows) == 0 {
			rows = s.gptRows
		}
		if gptOnly(rows, look, nil) < 0 && slices.ContainsFunc(rows, func(r gptRow) bool { return gptSame(look, r.title) }) {
			look = "" // 同名的好幾個，不知道你看的是哪一個
		}
	}
	cur := slices.IndexFunc(w.rows, func(r gptRow) bool { return r.cur })
	ask := false
	if x := s.items[s.gptItem]; cur < 0 && x != nil && x.Conv != "" && strings.EqualFold(x.View, w.view) {
		cur = slices.IndexFunc(w.rows, func(r gptRow) bool { return r.id == x.Conv }) // 「正在看」的標記不見了，標題沒變：還是它
		ask = slices.ContainsFunc(w.names, reviewRE.MatchString)                      // 等你核准時停止鈕會消失，不能當成寫完
	}
	if cur >= 0 {
		w.rows = slices.Clone(w.rows)
		r := &w.rows[cur]
		r.cur, r.wait = true, r.wait || ask
		r.busy = r.busy || slices.ContainsFunc(w.names, isStop) // 畫面上有停止鈕：正在看的就是在跑
	}
	busy, wait, conv := s.gptSide(w.view, w.rows, focused, look, hidden, now)
	it := s.updateConv(s.gptItem, "chatgpt", focused || gptSame(look, w.view), w.names, now, w.view, conv, busy, wait)
	if slices.ContainsFunc(w.rows, func(r gptRow) bool { return r.id == it.genConv }) {
		s.gptSeen = now
	}
	if c := s.gptTook; c != nil && it.Gen {
		it.GenSince, it.mark = c.genSince, c.mark // 點開一個早就在跑的：用它的開始時間，不是上一個對話的（codex.go 用開始時間配對）
	}
	if start := it.GenSince == now; it.Gen && it.genOffAt == 0 {
		// 只記看著它開始跑的（空白新對話送出後輸入框會換一個）。點開時就在跑的不記：可能是背景的 Codex 對話，紀錄會自己算
		if gptBlank(last.View) || start && w.box == last.box {
			it.genBox = w.box
		} else if start || w.box != it.genBox {
			it.genBox = ""
		}
	}
	it.box = w.box
	it.Hidden = hidden
}

func gptSame(look, title string) bool { return look != "" && strings.EqualFold(look, title) }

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
// 回傳正在看的那一個在不在跑、是不是在等你核准、編號
func (s *scanner) gptSide(view string, rows []gptRow, focused bool, look string, hidden bool, now int64) (busy, wait bool, conv string) {
	here := map[string]bool{}
	byID := map[string]gptRow{}
	for _, r := range rows {
		here[r.id], byID[r.id] = true, r
		if r.cur && conv == "" {
			busy, wait, conv = r.busy || r.wait, r.wait, r.id
		}
	}
	// 看不到側邊欄時就點開、在跑了：app:chatgpt 正在算的就是這一個，背景那一項不能再算一次
	it := s.items[s.gptItem]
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
			named := strings.EqualFold(byID[conv].title, was)
			moved := slices.ContainsFunc(rows, func(r gptRow) bool { // 它換了編號，但你切到別的了
				return r.id != conv && fresh(r.id) && r.on() && strings.EqualFold(r.title, was)
			})
			// 換編號的同一次掃描不可能就寫完：同名、卻沒在跑，是切到另一個同名的（除非好幾秒沒看到這一列）
			done := now-s.gptSeen >= gptFastDone
			swapped = busy && named || (busy || named && done) && !moved
		}
		if swapped {
			it.genConv, taken = conv, conv
		} else if it.Gen && (conv != "" || view != it.View && here[it.genConv]) {
			// 換看別的對話了（或切到空白新對話，原本那一列還在）：確定不是停止鈕暫時不見，不用等 1.5 秒，馬上轉成背景對話。
			// 等的話，這段時間會被當成新的那個對話在跑，Codex 會配對錯，還沒看的完成變成看過
			c := add(it.genConv, it.GenSince)
			c.title, c.mark = was, it.mark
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
			if id == conv && (on || mine) { // 點開了、還在跑：交給 app:chatgpt（上一輪寫完還沒熄的也不用留了）
				if c.gen {
					s.gptTook = c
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
		it := Item{Key: c.key, AI: "chatgpt", Focused: c.viewedAt != 0 && focused || gptSame(look, c.title), Gen: c.gen && !c.away, GenSince: c.genSince,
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
