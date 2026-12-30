package main

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"
)

// 隨機操作 ChatGPT App 的哪些事
type gptPlay struct {
	wins   int
	change bool // 會換編號、改名
	synced bool // 每個視窗都看得到「處理中」「未讀」；現在的 App 只有送出的那個視窗看得到（2026-12-29 實測）
	folded bool // 會收起、打開側邊欄
	hidden bool // 有的列會不見、又出現
	unique bool // 沒有同名的
}

// 算出來的完成次數要跟真的一樣。側邊欄看得到時不能多算，也幾乎不能少（寫完 3 秒內切走又切回來再問，會少算一次）。
// 側邊欄收起來或看不到那一列時本來就可能不知道，容許少算；同名的又看不到時分不出來，連多算都免不了，只要不比以前差
func TestGPTRandom(t *testing.T) {
	const seeds = 200
	for _, x := range []struct {
		gptPlay
		more, less int // 最多可以多算、少算幾次
	}{
		{gptPlay{wins: 1}, 0, 3},
		{gptPlay{wins: 1, change: true}, 0, 3},
		{gptPlay{wins: 2}, 0, 6},
		{gptPlay{wins: 2, change: true}, 0, 6},
		{gptPlay{wins: 2, change: true, synced: true}, 0, 6},
		{gptPlay{wins: 1, change: true, folded: true, unique: true}, 1, seeds},
		{gptPlay{wins: 1, change: true, hidden: true, unique: true}, 1, seeds},
		{gptPlay{wins: 2, change: true, folded: true, unique: true}, 1, seeds},
		{gptPlay{wins: 2, change: true, hidden: true, unique: true}, 1, seeds},
		{gptPlay{wins: 2, change: true, folded: true, hidden: true}, 20, 2 * seeds},
	} {
		t.Run(fmt.Sprintf("%+v", x.gptPlay), func(t *testing.T) {
			t.Parallel()
			more, less, all := 0, 0, 0
			var bad []int64
			for seed := int64(0); seed < seeds; seed++ {
				got, truth := x.run(seed, nil)
				if got > truth {
					bad = append(bad, seed)
				}
				more, less, all = more+max(got-truth, 0), less+max(truth-got, 0), all+truth
			}
			t.Logf("真的完成 %d 次，多算 %d（seed %v）、少算 %d", all, more, bad[:min(len(bad), 8)], less)
			if more > x.more || less > x.less {
				t.Errorf("最多可以多算 %d、少算 %d", x.more, x.less)
			}
		})
	}
}

// 玩 90 秒再全部寫完。trace 不是 nil 時每一秒回報一次
func (p gptPlay) run(seed int64, trace func(line string)) (got, truth int) {
	type conv struct {
		titles      []string // 每個視窗看到的標題
		run, unread bool
		by          int // 哪個視窗送出的
		ver         int // 換過幾次編號
		renumber    bool
		hidden      bool
		idle        int
	}
	rnd := rand.New(rand.NewSource(seed))
	names := []string{"甲", "甲", "乙", "丙", "丁"}
	if p.unique {
		names[1] = "戊"
	}
	var cs []*conv
	var order [][]int // 每個視窗的排列順序
	view, front, folded := make([]int, p.wins), 0, make([]bool, p.wins)
	for _, x := range names {
		c := &conv{}
		for range view {
			c.titles = append(c.titles, x)
		}
		cs = append(cs, c)
	}
	for w := range view {
		view[w] = rnd.Intn(len(cs))
		order = append(order, []int{0, 1, 2, 3, 4})
	}
	top := func(w, k int) {
		order[w] = append([]int{k}, slices.DeleteFunc(order[w], func(x int) bool { return x == k })...)
	}
	look := func(k int) { // 前景視窗打開這個對話
		if view[front] = k; p.synced || cs[k].by == front {
			cs[k].unread = false
		}
	}
	s, st, now := newScanner(), NewState(), int64(1_800_000_000_000)
	st.now = func() time.Time { return time.UnixMilli(now) }
	scan := func() {
		now += 1000
		var list []gptWin
		line := ""
		for w, v := range view {
			var rows []string
			for _, k := range order[w] {
				c := cs[k]
				if folded[w] || c.hidden {
					continue
				}
				row := fmt.Sprintf("%d|%s|", w*1000+k*10+c.ver, c.titles[w])
				knows := p.synced || c.by == w
				for _, m := range []struct {
					s  string
					on bool
				}{{"看", k == v}, {"跑", c.run && knows}, {"未", c.unread && knows}} {
					if m.on {
						row += m.s
					}
				}
				rows = append(rows, row)
			}
			status := ""
			if w == front {
				status = "前"
			}
			if cs[v].run && (p.synced || cs[v].by == w) {
				status += "停"
			}
			list = append(list, gptView(uintptr(w+7), status, cs[v].titles[w], rows...)())
			line += fmt.Sprintf("  窗%d%s 看=%d %v\n", w+7, status, v, rows)
		}
		s.gptApp(s.gptPick(list), true, false, now)
		s.sweep(now)
		got += len(st.ApplyScan(s.list()))
		if trace != nil {
			trace(fmt.Sprintf("%s→ 完成 %d（真的 %d）%s\n", line, got, truth, st.Lights()))
		}
	}
	finish := func(k int) {
		c := cs[k]
		c.run, c.unread = false, view[front] != k || c.by != front && !p.synced || rnd.Intn(3) == 0 // App 有時正在看的也標未讀
		truth++
		for w := range view { // 別的視窗這時才更新
			c.titles[w] = c.titles[c.by]
			top(w, k)
		}
	}
	scan()
	for i := 0; i < 90; i++ {
		for _, c := range cs {
			if c.renumber {
				c.renumber = false
				c.ver++
			}
			c.idle++
			if c.run {
				c.idle = 0
			}
		}
		k := rnd.Intn(len(cs))
		c := cs[k]
		switch e := rnd.Intn(16); {
		case e < 3:
			if c := cs[view[front]]; !c.run && c.idle > 3 {
				c.run, c.unread, c.by, c.renumber = true, false, front, p.change && rnd.Intn(2) == 0
				top(front, view[front])
			}
		case e < 5:
			if c.run && !c.renumber {
				finish(k)
			}
		case e < 8:
			look(k)
		case e == 8:
			front = (front + 1) % p.wins
			look(view[front])
		case e == 9 && p.change && c.run:
			for w := range view {
				if p.synced || c.by == w {
					c.titles[w] += "改"
				}
			}
		case e == 10 && p.folded:
			w := rnd.Intn(p.wins)
			folded[w] = !folded[w]
		case e == 11 && p.hidden:
			c.hidden = !c.hidden
		}
		scan()
	}
	for _, c := range cs { // 收尾：全部看得到、全部寫完
		c.renumber, c.hidden = false, false
	}
	clear(folded)
	for i := 0; i < 4; i++ {
		scan()
	}
	for k, c := range cs {
		if c.run {
			finish(k)
		}
	}
	for i := 0; i < 5; i++ {
		scan()
	}
	return got, truth
}
