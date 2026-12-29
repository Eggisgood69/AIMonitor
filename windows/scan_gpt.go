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
)

type gptRow struct {
	id, title          string
	busy, wait, unread bool
	failed             bool // 列上有「任務失敗」的圖示
	cur                bool // 正在看的那一個
}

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

// 紀錄、主程式認這一項用的 key：編號最後一段（同一個視窗裡不會重複），不含標題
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
}

func newGPTWin(h uintptr, front bool, nodes []uiNode) gptWin {
	w := gptWin{h: h, front: front}
	w.view, w.rows = gptRead(nodes) // 要先讀：會標出哪些按鈕是標題
	w.names = buttonNames(nodes)
	return w
}

// 開好幾個視窗：畫面上的對話看其中一個（前景的；都不在前景就沿用上一個），側邊欄固定看同一個視窗的
// （同一個對話在每個視窗的編號不一樣）。不能把一個視窗的停止鈕算到另一個視窗的對話上
func (s *scanner) gptPick(wins []gptWin) gptWin {
	if len(wins) == 0 {
		return gptWin{}
	}
	find := func(ok func(w gptWin) bool) int { return slices.IndexFunc(wins, ok) }
	side := find(func(w gptWin) bool { return w.h == s.gptSideWin })
	if side < 0 {
		side = find(func(w gptWin) bool { return len(w.rows) > 0 })
	}
	main := find(func(w gptWin) bool { return w.front && len(w.names) > 0 })
	if main < 0 {
		main = find(func(w gptWin) bool { return w.h == s.gptMainWin })
	}
	if main < 0 {
		main = max(side, 0)
	}
	out := wins[main]
	s.gptMainWin, s.gptSideWin = out.h, 0
	if side >= 0 {
		s.gptSideWin = wins[side].h
		if side != main {
			out.rows = slices.Clone(wins[side].rows)
			for i := range out.rows {
				out.rows[i].cur = false // 那是另一個視窗正在看的
			}
			if i := gptOnly(out.rows, out.view, nil); i >= 0 {
				out.rows[i].cur = true
			}
		}
	}
	return out
}

// ChatGPT App 這一次的畫面：背景對話各一項，畫面上的那個是 app:chatgpt
func (s *scanner) gptApp(w gptWin, focused, hidden bool, now int64) *scanItem {
	s.gptTook = 0
	if len(w.names) == 0 && len(w.rows) == 0 {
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
		s.gptSide("", nil, false, focused, hidden, now)
		it.Focused, it.Hidden, it.seen = focused, hidden, now
		return it
	}
	s.gptBadAt = 0
	stop := slices.ContainsFunc(w.names, isStop)
	busy, wait, conv := s.gptSide(w.view, w.rows, stop, focused, hidden, now)
	it := s.updateConv(gptAppKey, "chatgpt", focused, w.names, now, w.view, conv, busy, wait)
	if s.gptTook != 0 && it.Gen {
		it.GenSince = s.gptTook // 點開一個早就在跑的：用它的開始時間，不是上一個對話的（codex.go 用開始時間配對）
	}
	it.Hidden = hidden
	return it
}

// 剛送出的對話會換一次編號：開始跑的 10 秒內編號不見、多了一個還在跑（或剛寫完、未讀）的新列。
// 先看同名的；同一次掃描裡剛好一個不見、一個出現的，標題不同也是它（同時換了編號和標題）。兩邊都剛好一個才算
func (s *scanner) gptRelink(rows []gptRow, here map[string]bool, now int64) {
	var gone []string
	for _, id := range sortedKeys(s.bgGPT) {
		if c := s.bgGPT[id]; !here[id] && c.gen && now-c.genSince < gptRelinkFor {
			gone = append(gone, id)
		}
	}
	for _, id := range gone {
		c := s.bgGPT[id]
		var fresh, named []string
		for _, r := range rows {
			if s.gptPrev[r.id] || s.bgGPT[r.id] != nil || !r.busy && !r.wait && !r.unread {
				continue
			}
			fresh = append(fresh, r.id)
			if strings.EqualFold(r.title, c.title) {
				named = append(named, r.id)
			}
		}
		same := 0
		for _, other := range gone {
			if strings.EqualFold(s.bgGPT[other].title, c.title) {
				same++
			}
		}
		to := ""
		if len(named) == 1 && same == 1 {
			to = named[0]
		} else if len(named) == 0 && len(fresh) == 1 && len(gone) == 1 && c.goneAt == 0 {
			to = fresh[0]
		}
		if to != "" {
			delete(s.bgGPT, id)
			s.bgGPT[to] = c
			return // 一次最多換一個，其他的下一次再看
		}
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
	if it := s.items[gptAppKey]; it != nil && it.genConv != "" && it.genConv != conv {
		if it.Gen && now-it.GenSince < gptRelinkFor && !here[it.genConv] && conv != "" && !s.gptPrev[conv] {
			it.genConv = conv // 畫面上的那個換了編號（見 gptRelink）
		} else if it.Gen && (conv != "" || view != it.View && here[it.genConv]) {
			// 換看別的對話了（或切到空白新對話，原本那一列還在）：確定不是停止鈕暫時不見，不用等 1.5 秒，馬上轉成背景對話。
			// 等的話，這段時間會被當成新的那個對話在跑，Codex 會配對錯，還沒看的完成變成看過
			c := add(it.genConv, it.GenSince)
			c.title = it.View
			if r := byID[it.genConv]; r.id != "" && !r.busy && !r.wait && !r.unread && !r.failed {
				c.viewedAt = now // 剛好在你切走的同一秒寫完，App 說你看過了：亮 8 秒就好
			}
			it.Gen, it.genOffAt = false, 0
		}
	}
	if len(rows) > 0 {
		s.gptRelink(rows, here, now)
		s.gptPrev = here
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
			c.title, c.goneAt = r.title, 0
			on := r.busy || r.wait
			if id == conv && (on || stop) { // 點開了、還在跑：交給 app:chatgpt（上一輪寫完還沒熄的也不用留了）
				if c.gen {
					s.gptTook = c.genSince
				}
				delete(s.bgGPT, id)
				continue
			}
			if c.away && !on && !r.unread && !r.failed {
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
