package main

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

// 隨機操作 ChatGPT App 的哪些事。App 的行為照 2026-12-29、30 的實測（docs/notes/chatgpt-codex.md）
type gptPlay struct {
	wins   int
	change bool // 會換編號、改名
	synced bool // 每個視窗都看得到「處理中」「未讀」；現在的 App 只有送出的那個視窗看得到
	folded bool // 會收起、打開側邊欄
	noBox  bool // 讀不到輸入框的編號
	hidden bool // 有的列會不見、又出現
	unique bool // 沒有同名的
	other  bool // 會切到別的程式
	broken bool // 有的視窗會有幾秒整個讀不到
	fresh  bool // 會送出新對話（常跟別的同名），跑到一半會「在新視窗中開啟」、也會關掉視窗
}

// 算出來的完成次數要跟真的一樣。側邊欄看得到時不能多算，也幾乎不能少（寫完 3 秒內切走又切回來再問，會少算一次），
// 在跑的燈也要跟真的一樣多。側邊欄收起來或看不到那一列時本來就可能不知道，容許少算；同名的又看不到時分不出來，
// 連多算都免不了，只要不比以前差
func TestGPTRandom(t *testing.T) {
	const seeds = 200
	for _, x := range []struct {
		gptPlay
		more, less int // 最多可以多算、少算幾次
	}{
		{gptPlay{wins: 1}, 0, 3},
		{gptPlay{wins: 1, change: true}, 0, 3},
		{gptPlay{wins: 1, change: true, fresh: true}, 0, 3},
		{gptPlay{wins: 2}, 0, 6},
		{gptPlay{wins: 2, change: true}, 0, 6},
		{gptPlay{wins: 2, change: true, synced: true}, 0, 6},
		{gptPlay{wins: 2, change: true, fresh: true, unique: true}, 0, 6},
		{gptPlay{wins: 2, change: true, fresh: true}, 3, 80}, // 剛開的視窗 8 秒內又送出同名的：分不出來，當成同一個
		{gptPlay{wins: 2, change: true, other: true, unique: true}, 0, 6},
		{gptPlay{wins: 2, change: true, broken: true, fresh: true, unique: true}, 3, 20},
		{gptPlay{wins: 1, change: true, folded: true, unique: true}, 0, 167},
		{gptPlay{wins: 1, change: true, folded: true, unique: true, noBox: true}, 1, seeds},
		{gptPlay{wins: 1, change: true, hidden: true, unique: true}, 1, seeds},
		{gptPlay{wins: 2, change: true, folded: true, unique: true}, 0, 132},
		{gptPlay{wins: 2, change: true, folded: true, unique: true, noBox: true}, 1, seeds},
		{gptPlay{wins: 2, change: true, hidden: true, unique: true}, 1, seeds},
		{gptPlay{wins: 2, change: true, folded: true, hidden: true}, 30, 2 * seeds}, // 1.19.16 也是 29
	} {
		t.Run(fmt.Sprintf("%+v", x.gptPlay), func(t *testing.T) {
			t.Parallel()
			more, less, all, wrong := 0, 0, 0, 0
			var bad, off []int64
			for seed := int64(0); seed < seeds; seed++ {
				got, truth, over, lights := x.run(seed, nil)
				if over > 0 {
					bad = append(bad, seed)
				}
				if lights > 0 {
					off = append(off, seed)
				}
				more, less, all, wrong = more+over, less+max(truth-got+over, 0), all+truth, wrong+lights
			}
			t.Logf("真的完成 %d 次，多算 %d（seed %v）、少算 %d；在跑的燈數不對 %d 秒（seed %v）", all, more, bad[:min(len(bad), 8)], less, wrong, off[:min(len(off), 8)])
			if more > x.more || less > x.less {
				t.Errorf("最多可以多算 %d、少算 %d", x.more, x.less)
			}
			if wrong > 0 && !x.folded && !x.hidden && x.more == 0 {
				t.Errorf("在跑的燈數不對 %d 秒", wrong)
			}
		})
	}
}

// 模擬的對話；w = 哪個視窗
type simConv struct {
	titles   []string // 每個視窗看到的標題
	lists    []bool   // 有沒有列出來：新對話在別的視窗寫完才會出現
	knows    []bool   // 看不看得到「處理中」「未讀」、停止鈕：送出的視窗，還有跑到一半才開的視窗
	run      bool
	unread   []bool
	by       int // 哪個視窗送出的
	ver      int // 換過幾次編號
	renumber bool
	hidden   bool
	idle     int // 寫完多久
	age      int // 跑了多久
	lag      int // 寫完後，顯示「新對話」的視窗還要多久才更新
}

// 玩 90 秒再全部寫完。wrong = 有幾秒在跑的燈數跟真的不一樣（剛有變化的幾秒不算）。trace 不是 nil 時每一秒回報一次
func (p gptPlay) run(seed int64, trace func(line string)) (got, truth, over, wrong int) {
	const blank = -1 // 在空白新對話
	rnd := rand.New(rand.NewSource(seed))
	names := []string{"甲", "甲", "乙", "丙", "丁"}
	if p.unique {
		names[1] = "戊"
	}
	var cs []*simConv
	var order [][]int           // 每個視窗的排列順序
	var view, load, first []int // 每個視窗在看哪個、還要幾秒才載入完、打開時是哪個
	opened := int64(0)          // 上次「在新視窗中開啟」的時間
	var folded, closed []bool
	front, stable, back := 0, 0, false
	bad := map[int]int{} // 哪個視窗還有幾秒讀不到
	addWin := func(k int) {
		w := len(view)
		view, load, first, folded, closed = append(view, k), append(load, 0), append(first, k), append(folded, false), append(closed, false)
		order = append(order, nil)
		for j, c := range cs {
			c.titles, c.lists, c.knows, c.unread = append(c.titles, c.titles[max(c.by, 0)]), append(c.lists, true), append(c.knows, false), append(c.unread, false)
			order[w] = append(order[w], j)
		}
	}
	addConv := func(title string, by int) int {
		c := &simConv{by: by, idle: 99}
		for w := range view {
			c.titles, c.lists = append(c.titles, title), append(c.lists, by < 0 || w == by || p.synced)
			c.knows, c.unread = append(c.knows, false), append(c.unread, false)
		}
		cs = append(cs, c)
		for w := range view {
			order[w] = append([]int{len(cs) - 1}, order[w]...)
		}
		return len(cs) - 1
	}
	for range p.wins {
		addWin(0)
	}
	for _, x := range names {
		addConv(x, -1)
	}
	for w := range view {
		slices.Reverse(order[w])
		view[w] = rnd.Intn(len(cs))
	}
	top := func(w, k int) {
		order[w] = append([]int{k}, slices.DeleteFunc(order[w], func(x int) bool { return x == k })...)
	}
	look := func(k int) { // 前景視窗打開這個對話
		if view[front] = k; k != blank {
			cs[k].unread[front] = false
			if p.synced {
				clear(cs[k].unread)
			}
		}
	}
	send := func(k int) {
		c := cs[k]
		c.run, c.by, c.age, c.lag, c.renumber = true, front, 0, 0, p.change && !p.fresh && rnd.Intn(2) == 0 // 實測只有新對話會換；fresh 以外的組當成都可能換，考驗比較嚴
		for w := range view {
			c.knows[w], c.unread[w] = w == front || p.synced, false
		}
		top(front, k)
		stable = 0
	}
	s, st, now := newScanner(), NewState(), int64(1_800_000_000_000)
	st.now = func() time.Time { return time.UnixMilli(now) }
	scan := func() {
		now += 1000
		var list []gptWin
		line := ""
		for w, v := range view {
			if closed[w] {
				continue
			}
			var rows []string
			for _, k := range order[w] {
				c := cs[k]
				if folded[w] || c.hidden || load[w] > 1 {
					continue
				}
				title, run := c.titles[w], c.run && c.knows[w]
				if !c.lists[w] {
					if c.lag == 0 {
						continue
					}
					title, run = "新對話", true
				}
				if load[w] == 1 && k == first[w] {
					title = "你打的那句話"
				}
				row := fmt.Sprintf("%d|%s|", w*1000+k*10+c.ver, title)
				for _, m := range []struct {
					s  string
					on bool
				}{{"看", k == v}, {"跑", run}, {"未", !c.run && c.unread[w]}} {
					if m.on {
						row += m.s
					}
				}
				rows = append(rows, row)
			}
			status, title := "", "ChatGPT"
			if w == front && !back {
				status = "前"
			}
			if v != blank && load[w] < 3 {
				if title = cs[v].titles[w]; load[w] > 0 && v == first[w] {
					title = "你打的那句話"
				}
				if cs[v].run && cs[v].knows[w] {
					status += "停"
				}
			}
			load[w] = max(load[w]-1, 0)
			if bad[w]--; bad[w] >= 0 {
				list = append(list, gptWin{h: uintptr(w + 7), front: w == front && !back})
				stable = 0
			} else {
				x := gptView(uintptr(w+7), status, title, rows...)()
				if !p.noBox && v != blank {
					x.box = fmt.Sprintf("42.%d.box%d", w+7, v)
				}
				list = append(list, x)
			}
			line += fmt.Sprintf("  窗%d%s 看=%d %v\n", w+7, status, v, rows)
		}
		s.gptScan(list, !back, false, now)
		s.sweep(now)
		got += len(st.ApplyScan(s.list()))
		over = max(over, got-truth) // 真的寫完後才會算：過程中一超過就是多算
		stable++
		run, lights := 0, st.Lights()
		for _, c := range cs {
			if c.run {
				run++
			}
		}
		if n := strings.Count(lights, "=working"); n != run && stable > 3 && now-opened > gptWinLoad+1000 { // 剛開的視窗先不看，在那裡送出的晚幾秒才亮
			wrong++
			line += fmt.Sprintf("  燈數不對：%d 個在跑，亮 %d 個\n", run, n)
		}
		if trace != nil {
			trace(fmt.Sprintf("%s→ 完成 %d（真的 %d）%s\n", line, got, truth, lights))
		}
	}
	finish := func(k int) {
		c := cs[k]
		c.run, c.idle, stable = false, 0, 0
		truth++
		if p.folded && p.change && rnd.Intn(2) == 0 { // 寫完那一刻 App 常改標題
			for w := range view {
				if c.knows[w] {
					c.titles[w] += "完"
				}
			}
		}
		for w := range view {
			c.unread[w] = c.knows[w] && (view[w] != k || w != front && !p.synced || rnd.Intn(3) == 0) // App 有時正在看的也標未讀
			if c.lists[w] || c.lag == 0 {                                                             // 別的視窗這時才更新
				c.lists[w], c.titles[w] = true, c.titles[c.by]
				top(w, k)
			}
		}
	}
	scan()
	for i := 0; i < 90; i++ {
		for k, c := range cs {
			if c.renumber {
				c.renumber = false
				c.ver++
			}
			c.idle, c.age = c.idle+1, c.age+1
			if !c.run && c.lag > 0 {
				if c.lag--; c.lag == 0 {
					for w := range view {
						c.lists[w], c.titles[w] = true, c.titles[c.by]
						top(w, k)
					}
					stable = 0
				}
			}
		}
		k := rnd.Intn(len(cs))
		c := cs[k]
		e := rnd.Intn(20)
		if back && (e < 3 || e >= 5 && e <= 8 || e >= 11 && e <= 16) {
			e = 19 // 在看別的程式：不會操作 ChatGPT App
		}
		switch {
		case e < 3:
			if v := view[front]; v != blank && load[front] == 0 && !cs[v].run && cs[v].idle > 3 {
				send(v)
			}
		case e < 5:
			if c.run && c.age > 3 { // 換編號後最快也要 3 秒多才寫完（實測）
				finish(k)
			}
		case e < 8:
			if c.lists[front] {
				look(k)
				stable = 0
			}
		case e == 8:
			for front = (front + 1) % len(view); closed[front]; {
				front = (front + 1) % len(view)
			}
			look(view[front])
			stable = 0
		case e == 9 && p.change && c.run:
			for w := range view {
				if c.knows[w] {
					c.titles[w] += "改"
				}
			}
			stable = 0
		case e == 10 && p.folded:
			w := rnd.Intn(len(view))
			folded[w] = !folded[w]
		case e == 11 && p.hidden:
			c.hidden = !c.hidden
		case e < 15 && p.fresh && len(cs) < 12 && load[front] == 0: // 送出新對話
			look(blank)
			scan()
			title := names[rnd.Intn(len(names))]
			if p.unique {
				title = fmt.Sprintf("新的%d", len(cs))
			}
			x := addConv(title, front)
			look(x)
			send(x)
			cs[x].renumber = p.change
		case e == 15 && p.fresh && p.wins > 1 && len(view) < 5: // 跑到一半「在新視窗中開啟」
			if v := view[front]; v != blank && cs[v].run && cs[v].age > 2 && load[front] == 0 {
				addWin(v)
				front = len(view) - 1
				load[front], cs[v].knows[front] = 3, true
				for w := range view { // 還沒列出來的視窗這時會顯示「新對話」
					if !cs[v].lists[w] {
						cs[v].lag = 2
					}
				}
				opened = now
			}
		case e == 17 && p.other:
			back = !back
		case e == 18 && p.broken:
			bad[rnd.Intn(len(view))] = 1 + rnd.Intn(4)
		case e == 16 && p.fresh && p.wins > 1:
			// 關掉一個不是送出在跑的視窗（關掉送出的那個視窗，別的視窗不知道它在跑，本來就會熄燈）
			w, open := rnd.Intn(len(view)), 0
			for x := range view {
				if !closed[x] {
					open++
				}
			}
			busy := slices.ContainsFunc(cs, func(c *simConv) bool { return (c.run || c.lag > 0) && c.by == w })
			if open > 2 && !closed[w] && w != front && !busy {
				closed[w] = true
				stable = 0
			}
		}
		scan()
	}
	for _, c := range cs { // 收尾：全部看得到、全部寫完
		c.renumber, c.hidden = false, false
	}
	clear(folded)
	clear(bad)
	for range 6 {
		scan()
	}
	for k, c := range cs {
		if c.run {
			finish(k)
		}
	}
	for range 8 {
		for k, c := range cs {
			if c.lag > 0 {
				if c.lag--; c.lag == 0 {
					for w := range view {
						c.lists[w], c.titles[w] = true, c.titles[c.by]
						top(w, k)
					}
				}
			}
		}
		scan()
	}
	return got, truth, over, wrong
}
