package main

// ChatGPT App 開好幾個視窗（對話選單的「在新視窗中開啟」）。
//
// 每個視窗各跑一份「只有一個視窗」的規則（scan_gpt.go），這裡只負責同一個對話不要亮兩個燈。視窗之間不同步（2026-12-29、30 實測）：
//   - 「處理中」「未讀」、停止鈕只出現在送出的那個視窗，別的視窗一直像待命：各看各的就對，不用互相對編號
//   - 例外是跑到一半才開的視窗，和從別的裝置問的對話：好幾個視窗都說在跑，標題一樣的只留一個（gptTwins）

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	gptWinLoad = 8000 // 毫秒：剛開的視窗多久內標題還沒載入完（實測 3～4 秒，多留一倍）
	gptLate    = 3000 // 毫秒：同一個對話寫完，別的視窗最多慢多久才知道（實測 1.1～2.3 秒）
	gptTwinGap = 1500 // 毫秒：同名的兩個開始跑的時間差這麼少，不可能是在兩個視窗各送一次
)

// 別的視窗送出的新對話，這個視窗還不知道標題時顯示的字（2026-12-30 實測「新對話」）
var gptNoNameRE = regexp.MustCompile(`(?i)^(新對話|new chat)$`)

// 一個視窗
type gptPane struct {
	*scanner
	h     uintptr
	ready int64  // 什麼時候標題、列都載入完了（0 = 還沒讀到過）
	last  gptWin // 上一次的畫面
}

// 一次生成是哪個視窗的
type gptMark struct {
	h     uintptr              // 哪個視窗的
	since int64                // 開始時間
	seen  int64                // 上一次看得到它是什麼時候
	loose bool                 // 視窗剛打開、剛恢復讀得到，或看不到側邊欄、切過去才看到它在跑：不知道是哪個視窗送出的
	own   bool                 // 在這個視窗送出的：開始跑的時候正在看它
	fresh bool                 // 是新對話：之前是空白的
	done  bool                 // 寫完、算過了
	twin  *gptMark             // 跟別的視窗的哪一次是同一個
	by    map[uintptr]*gptMark // 別的視窗的哪一次是它
}

// 一個視窗裡的一次生成（在跑，或寫完了）
type gptRun struct {
	*gptMark
	pane       *gptPane
	key, title string
	conv       string // 側邊欄的編號，空的 = 看不到側邊欄
	start      *int64 // 開始時間
	fin        int64
	gen        bool
	forget     func() // 不算完成
}

// ChatGPT App 這一次的畫面。focused = 前景是 ChatGPT App；hidden = 全部視窗都隱藏
func (s *scanner) gptScan(wins []gptWin, focused, hidden bool, now int64) {
	at := map[uintptr]gptWin{}
	for _, w := range wins {
		at[w.h] = w
	}
	s.gptPanes = slices.DeleteFunc(s.gptPanes, func(p *gptPane) bool { _, open := at[p.h]; return !open })
	for _, w := range wins {
		if !slices.ContainsFunc(s.gptPanes, func(p *gptPane) bool { return p.h == w.h }) {
			s.gptPanes = append(s.gptPanes, &gptPane{h: w.h})
		}
	}
	if len(wins) == 0 {
		return
	}
	// 你正在看的視窗：前景的；都不在前景（或讀不到）就沿用上一個
	i := slices.IndexFunc(wins, func(w gptWin) bool { return w.front && len(w.names) > 0 })
	if i < 0 {
		i = slices.IndexFunc(wins, func(w gptWin) bool { return w.h == s.gptMainWin })
	}
	if i < 0 {
		i = max(0, slices.IndexFunc(wins, func(w gptWin) bool { return len(w.rows) > 0 }))
	}
	s.gptMainWin = wins[i].h

	var panes []*gptPane
	old := slices.ContainsFunc(s.gptPanes, func(p *gptPane) bool { return p.ready != 0 })
	for _, p := range s.gptPanes {
		if p.ready == 0 && len(at[p.h].names) > 0 {
			if p.ready = now; old {
				p.ready += gptWinLoad // 後來才開的
			}
		}
		if p.ready == 0 && p.h != s.gptMainWin {
			continue // 從來沒有內容的小視窗
		}
		if p.scanner == nil {
			p.scanner = newScanner()
			if slices.ContainsFunc(s.gptPanes, func(x *gptPane) bool { return x != p && x.scanner != nil && x.gptItem == gptAppKey }) {
				p.gptItem = fmt.Sprintf("%s:win:%d", gptAppKey, p.h)
			}
		}
		panes = append(panes, p)
	}
	look := ""
	for _, p := range panes {
		if v := at[p.h].view; focused && p.h == s.gptMainWin && !p.ownView() {
			look = v
		}
	}
	for _, p := range panes {
		w, main := at[p.h], p.h == s.gptMainWin
		if len(panes) > 1 {
			w.rows = slices.DeleteFunc(slices.Clone(w.rows), p.noName)
			// 不在前景的視窗不會是你切走，標題變了就是改名（寫完時常跟著改）
			if it := p.items[p.gptItem]; it != nil && it.Gen && it.genConv == "" && p.same(it.View) == it.genView && !w.front && !p.last.front && w.view != "" {
				it.genView = p.same(w.view)
			}
		}
		if main {
			p.gptApp(w, focused, "", hidden, now)
		} else {
			p.gptApp(w, false, look, hidden, now)
		}
		p.sweep(now)
	}
	hide := gptTwins(panes, now)
	for _, p := range panes {
		p.last = at[p.h]
		for k, it := range p.items {
			x := *it
			if p.gptBadAt != 0 && it.mark != nil && it.mark.twin != nil {
				x.Conv, x.View = "", "" // 讀不到了，已經換別的視窗亮
			}
			if twin, ok := hide[k]; ok { // 不亮也要照常送出，不然主程式會忘掉它（scan.go 的 emitBg）
				if !x.Gen { // 在跑的，留著的是更早那一次的完成時間
					x.FinishedAt, x.Failed, x.Msg = 0, false, ""
				}
				x.Gen, x.Review = false, false
				if twin {
					x.Conv, x.View = "", "" // Codex 改跟亮著的那個配對（codex.go）
				}
			}
			s.items[k] = &x
		}
	}
}

// 別的視窗送出的，那邊會亮；這裡要等它有標題（寫完那一刻）才知道是哪一個。本來就在的、真的叫這個名字的不算
func (p *gptPane) noName(r gptRow) bool {
	return !r.cur && gptNoNameRE.MatchString(r.title) &&
		!slices.ContainsFunc(p.gptRows, func(x gptRow) bool { return x.id == r.id })
}

func gptBlank(view string) bool { return strings.EqualFold(view, "ChatGPT") }

// 畫面上的這個是在這個視窗送出的：別的視窗同名的是另一個對話，不能因為你在看這個就當成看過了
func (p *gptPane) ownView() bool {
	it := p.items[p.gptItem]
	return it != nil && it.Conv == it.genConv && it.mark != nil && it.mark.since == it.GenSince && it.mark.own
}

func (p *gptPane) runs(now int64) (out []*gptRun) {
	add := func(m **gptMark, viewing, away bool, r gptRun) {
		since := *r.start
		if since == 0 || !r.gen && r.fin < since {
			return
		}
		if *m == nil || (*m).since != since {
			stay := viewing && (gptBlank(p.last.view) || strings.EqualFold(p.last.view, r.title))
			loose := since <= p.ready || len(p.last.names) == 0 || (r.conv == "" || len(p.last.rows) == 0) && !stay
			*m = &gptMark{h: p.h, since: since, loose: loose, own: viewing && !loose, fresh: gptBlank(p.last.view), by: map[uintptr]*gptMark{}}
		}
		if !away {
			(*m).seen = now
		}
		r.gptMark, r.pane = *m, p
		out = append(out, &r)
	}
	if it := p.items[p.gptItem]; it != nil {
		title := it.View
		if it.Conv != it.genConv {
			title = it.genView
		}
		add(&it.mark, true, false, gptRun{key: p.gptItem, title: title, conv: it.Conv, start: &it.GenSince, fin: it.FinishedAt, gen: it.Gen,
			forget: func() { it.FinishedAt, it.Failed, it.Msg = 0, false, "" }})
	}
	for _, id := range sortedKeys(p.bgGPT) {
		c := p.bgGPT[id]
		add(&c.mark, false, c.goneAt != 0, gptRun{key: c.key, title: c.title, conv: id, start: &c.genSince, fin: c.finishedAt, gen: c.gen,
			forget: func() { delete(p.bgGPT, id); delete(p.items, c.key) }})
	}
	return out
}

// 同一個對話在好幾個視窗都在跑：留送出的那個視窗的，別的不亮、不算完成。
// 回傳不亮的：true = 跟別的視窗的是同一個；false = 還不知道是不是，先等一下
func gptTwins(panes []*gptPane, now int64) map[string]bool {
	hide := map[string]bool{}
	var all, keep []*gptRun
	for _, p := range panes {
		all = append(all, p.runs(now)...)
	}
	at := func(r *gptRun) int64 { // 送出的那個視窗最先知道在跑；同時就先看確定是它送出的
		if r.own {
			return 2 * r.since
		}
		return 2*r.since + 1
	}
	slices.SortStableFunc(all, func(a, b *gptRun) int { return cmp.Compare(at(a), at(b)) })
	for _, r := range all {
		if x := r.twin; x != nil && !x.done && x.seen != now && r.seen == now { // 那個視窗關掉、收起側邊欄了：換這個亮
			for _, y := range all {
				if y.twin == x {
					y.twin = r.gptMark // 第三個視窗的也改跟著它
				}
			}
			x.twin, r.twin = r.gptMark, nil
			r.since, *r.start, r.pane.items[r.key].GenSince = x.since, x.since, x.since // codex.go 用開始時間配對
		}
	}
	for _, r := range all {
		maps.DeleteFunc(r.by, func(h uintptr, _ *gptMark) bool { // 關掉的視窗：代號會給新的視窗用
			return !slices.ContainsFunc(panes, func(p *gptPane) bool { return p.h == h })
		})
		other := func(ok func(x *gptRun) bool) *gptMark { // 別的視窗的
			for _, x := range keep {
				if x.h != r.h && ok(x) {
					return x.gptMark
				}
			}
			return nil
		}
		if r.twin == nil && !r.done && r.seen == now {
			r.twin = other(func(x *gptRun) bool { // 同名、一起跑過的；這個視窗已經有一個是它了就不算
				y := x.by[r.h]
				return strings.EqualFold(x.title, r.title) && (x.gen || r.since <= x.fin) && (y == nil || !y.done && y.seen != now) &&
					(r.loose || !r.own && !x.own || !r.fresh && r.since-x.since < gptTwinGap)
			})
			if r.twin != nil {
				r.twin.by[r.h] = r.gptMark
			}
		}
		// 剛開的視窗標題還沒載入完，別的視窗又有在跑的：可能是同一個，等一下才知道
		wait := r.twin == nil && !r.done && now < r.pane.ready && other(func(x *gptRun) bool { return x.gen || now-x.fin < gptLate }) != nil
		switch {
		case r.twin != nil && !r.gen:
			r.done = true
			r.forget()
		case r.twin != nil || wait:
			hide[r.key] = r.twin != nil
		default:
			r.done = !r.gen
			keep = append(keep, r)
		}
	}
	return hide
}
