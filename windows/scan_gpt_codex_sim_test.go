package main

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
)

// 一個視窗、收放側邊欄（整個、或只有一列看不到）、切來切去、隨時改標題，其中「甲」是 Codex 對話（有紀錄）。
// 上限是現在的結果：改規則後變多就是變差了（1.19.18 是多算 14、少算 286、亮兩個 194 秒）。
// 剩下的見 docs/notes/backlog.md
func TestGPTCodexRandom(t *testing.T) {
	t.Parallel()
	var got [300][4]int
	var wg sync.WaitGroup
	for part := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := part; i < len(got); i += 6 {
				got[i][0], got[i][1], got[i][2], got[i][3] = gptCodexPlay(t, int64(i))
			}
		}()
	}
	wg.Wait()
	more, less, all, two := 0, 0, 0, 0
	var bad []int
	for i, x := range got {
		if x[0] > 0 {
			bad = append(bad, i)
		}
		more, less, all, two = more+x[0], less+x[1], all+x[2], two+x[3]
	}
	t.Logf("真的完成 %d 次，多算 %d（seed %v）、少算 %d；同一個對話亮兩個 %d 秒", all, more, bad, less, two)
	if more > 14 || less > 276 || two > 199 {
		t.Error("比以前差")
	}
}

func gptCodexPlay(t *testing.T, seed int64) (over, less, truth, double int) {
	type conv struct {
		title        string
		run, unread  bool
		hide         bool // 專案收起來，側邊欄看不到這一列
		age, idle, n int  // 跑了幾秒、停了幾秒、改名幾次
	}
	r := rand.New(rand.NewSource(seed))
	g := newGPTLive(t)
	cs := []*conv{{title: "甲", idle: 9}, {title: "乙", idle: 9}, {title: "丙", idle: 9}}
	late := false
	view, folded, box, seen, extra, calm := 1, false, 0, 0, 0, 0 // box = 輸入框的編號；seen = 看著這個對話幾秒了
	look := func(k int) {
		if k != view {
			view, seen, late = k, 0, r.Intn(4) == 0 // 停止鈕有時晚一秒才出現
			box++                                   // Codex 模式切回來會換一個
			cs[k].unread = false
		}
	}
	show := func() {
		seen++
		c := cs[view]
		var rows []string
		if !folded {
			for k, x := range cs {
				if x.hide {
					continue
				}
				s := ""
				for _, m := range []struct {
					s  string
					on bool
				}{{"看", k == view}, {"跑", x.run}, {"未", x.unread}} {
					if m.on {
						s += m.s
					}
				}
				rows = append(rows, fmt.Sprintf("%d|%s|%s", k+1, x.title, s))
			}
		}
		status := "前"
		if c.run {
			if !late || seen > 1 {
				status += "停"
			}
		}
		g.show(1, func() gptWin {
			w := gptView(7, status, c.title, rows...)()
			w.box = fmt.Sprint(box)
			return w
		})
		if debt := truth - less - g.n; debt < 0 {
			over -= debt
			less += debt
		} else if calm > 5 { // 都停了、看得到側邊欄：還沒算的就是漏了，不能跟之後的多算抵銷
			less += debt
		}
		run := 0
		for _, x := range cs {
			if x.run {
				run++
			}
		}
		if calm++; run > 0 || len(rows) < len(cs) {
			calm = 0
		}
		if strings.Count(g.s.Lights(), "=working") <= run {
			extra = 0
		} else if extra++; extra > 3 { // 剛寫完、剛切走時本來就慢一兩秒
			double++
		}
	}
	rename := func(c *conv) {
		c.n++
		c.title = fmt.Sprintf("%s%d", string([]rune(c.title)[:1]), c.n)
	}
	finish := func(k int) {
		c := cs[k]
		if k == 0 {
			g.event("task_complete")
		}
		c.run, c.idle, c.unread = false, 0, k != view
		truth++
		if r.Intn(2) == 0 {
			rename(c)
		}
	}
	show()
	for range 70 {
		for _, c := range cs {
			c.age, c.idle = c.age+1, c.idle+1
		}
		switch e := r.Intn(12); {
		case e < 3:
			if c := cs[view]; !c.run && c.idle > 8 && seen > 3 {
				c.run, c.age = true, 0
				if view == 0 {
					g.event("task_started")
				}
			}
		case e < 5:
			if k := r.Intn(3); cs[k].run && cs[k].age > 6 {
				finish(k)
			}
		case e < 8:
			look(r.Intn(3))
		case e == 8:
			folded = !folded
		case e == 9:
			if c := cs[r.Intn(3)]; c.run && c.age > 2 { // 寫到一半換成自動標題
				rename(c)
			}
		case e == 10:
			c := cs[r.Intn(3)]
			c.hide = !c.hide
		}
		show()
	}
	folded = false
	for _, c := range cs {
		c.hide = false
	}
	for range 8 {
		show()
	}
	for k, c := range cs {
		if c.run {
			finish(k)
		}
	}
	for range 8 {
		show()
	}
	return over, less, truth, double
}
