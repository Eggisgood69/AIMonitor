package main

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

// 開好幾個視窗、同一個對話好幾個視窗都說在跑（scan_gpt_wins.go，1.19.18 重寫）

func TestGPTTwins(t *testing.T) {
	lights := func(g *gptLive, what string, n int) {
		t.Helper()
		if l := strings.Fields(g.s.Lights()); len(l) != n {
			t.Errorf("%s：亮 %d 個（要 %d）：%v", what, len(l), n, l)
		}
	}
	t.Run("新視窗寫完才有標題", func(t *testing.T) { // 不能先算一次
		g := newGPTLive(t)
		b := func(status string) func() gptWin { return gptAt(8, status, "31|你打的那句話|看") }
		g.show(12, gptAt(7, "停", "1|甲|看跑"))
		g.show(1, gptAt(7, "停", "1|甲|看跑"), gptAt(8, "前停", "31|你打的那句話|看跑"))
		g.show(2, gptAt(7, "", "1|甲|看未"), gptAt(8, "前停", "31|你打的那句話|看跑"))
		g.show(3, gptAt(7, "", "1|甲|看未"), b("前"))
		g.want("標題還沒好", 1, "app:chatgpt=done")
		g.show(6, gptAt(7, "", "1|甲|看未"), gptAt(8, "前", "31|甲|看"))
		g.want("就是舊視窗那個", 1, "app:chatgpt=done*")
	})
	t.Run("送出的視窗寫完就關掉", func(t *testing.T) { // 另一個視窗慢 1～2 秒才知道，不能再算一次
		g := newGPTLive(t)
		g.show(12, gptAt(7, "停", "1|甲|看跑"))
		b := gptAt(8, "前停", "31|甲|看跑")
		g.show(10, gptAt(7, "停", "1|甲|看跑"), b)
		g.show(3, gptAt(7, "", "1|甲|看未"), b)
		g.want("寫完", 1, "app:chatgpt=done*")
		g.show(1, b)
		g.show(5, gptAt(8, "前", "31|甲|看"))
		if g.n != 1 {
			t.Errorf("完成 %d 次（要 1）", g.n)
		}
	})
	t.Run("別的視窗沒有在跑，新視窗送出的馬上亮", func(t *testing.T) {
		g := newGPTLive(t)
		a := gptAt(7, "", "1|甲|未", "2|丙|看")
		g.show(3, gptAt(7, "", "1|甲|跑", "2|丙|看"))
		g.show(9, a)
		g.show(2, a, gptAt(8, "前", "31|甲|", "32|丙|看"))
		g.show(1, a, gptAt(8, "前停", "33|乙|看跑", "31|甲|", "32|丙|"))
		g.want("在跑", 1, "app:chatgpt=done app:chatgpt=working*")
	})
	t.Run("接手的是 Codex 的對話", func(t *testing.T) { // 每一秒都只能有兩個燈
		g := newGPTLive(t)
		g.event("task_started")
		g.show(30, gptAt(7, "前", "1|丙|看", "2|乙|跑"))
		a := gptAt(7, "", "1|丙|看", "2|乙|跑")
		g.show(12, a, gptAt(8, "前停", "32|乙|看跑"))
		b := gptAt(8, "前停", "33|丁|看跑", "32|乙|跑") // 再送出一個聊天
		g.show(5, a, b)
		lights(g, "乙和丁", 2)
		for range 6 {
			g.show(1, gptClosed(7, "", "丙"), b)
			lights(g, "舊視窗收起側邊欄", 2)
		}
		g.event("task_complete")
		g.show(4, gptClosed(7, "", "丙"), gptAt(8, "前停", "33|丁|看跑", "32|乙|未"))
		g.want("乙寫完一次", 1, "app:chatgpt=working* cx:00000001=done")
	})
	t.Run("兩個視窗的編號最後一段一樣", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(5, gptAt(7, "前", "1|丙|看", "2|甲|跑"), gptAt(8, "", "1|丙|看", "2|乙|跑"))
		lights(g, "甲和乙", 2)
	})
	t.Run("第二個視窗收著側邊欄，Codex 之後換成聊天", func(t *testing.T) {
		g := newGPTLive(t)
		a := gptAt(7, "", "1|丙|看")
		g.show(2, a, gptClosed(8, "前", "ChatGPT"))
		g.event("task_started")
		g.show(5, a, gptClosed(8, "前停", "乙"))
		g.event("task_complete")
		g.show(12, a, gptClosed(8, "前", "乙"))
		g.show(2, a, gptClosed(8, "前", "ChatGPT"))
		g.show(5, a, gptClosed(8, "前停", "丁"))
		g.want("聊天自己亮", 1, "app:chatgpt=working*")
	})
	t.Run("送出的視窗讀不到，換另一個亮", func(t *testing.T) { // Codex 改跟亮著的那個配對
		g := newGPTLive(t)
		g.event("task_started")
		a, b := gptAt(7, "停", "1|甲|看跑"), gptAt(8, "前停", "31|甲|看跑")
		g.show(12, a)
		g.show(10, a, b)
		bad := func() gptWin { return gptWin{h: 7} }
		for range 5 {
			g.show(1, bad, b)
			lights(g, "讀不到", 1)
		}
		g.event("task_complete")
		g.show(5, bad, gptAt(8, "前", "31|甲|看"))
		g.want("寫完一次", 1, "cx:00000001=done*")
	})
	t.Run("新視窗用到關掉的那個代號", func(t *testing.T) {
		g := newGPTLive(t)
		a, b := gptAt(7, "停", "1|甲|看跑"), gptAt(8, "前停", "31|甲|看跑")
		g.show(12, a)
		g.show(10, a, b)
		g.show(4, a, gptAt(8, "前", "31|甲|看"))
		g.show(2, a)
		g.show(12, a, b)
		lights(g, "同一個", 1)
		g.show(5, gptAt(7, "", "1|甲|看"), gptAt(8, "前", "31|甲|看"))
		g.want("寫完一次", 1, "app:chatgpt=done*")
	})
	t.Run("打開側邊欄的同一秒，另一個視窗收起來", func(t *testing.T) { // 看得到它寫完的那個要算
		g := newGPTLive(t)
		b := gptAt(8, "", "31|甲|看", "32|乙|跑")
		g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑"), b)
		g.show(4, gptClosed(7, "前", "甲"), b)
		g.show(5, gptAt(7, "前", "1|甲|看", "2|乙|未"), gptClosed(8, "", "甲"))
		g.want("寫完一次", 1, bg+"2=done")
	})
	// 第一個視窗送出甲，跑到一半開第二個視窗：在第二個視窗怎麼切、怎麼收側邊欄，都還是同一個
	a := gptAt(7, "停", "1|甲|看跑", "2|丙|")
	sent := func(t *testing.T) *gptLive {
		g := newGPTLive(t)
		g.show(3, gptAt(7, "前", "1|甲|看", "2|丙|"))
		g.show(12, gptAt(7, "前停", "1|甲|看跑", "2|丙|"))
		return g
	}
	end := func(g *gptLive) {
		g.show(5, gptAt(7, "", "1|甲|看", "2|丙|"), gptAt(8, "前", "31|甲|未", "32|丙|看"))
		g.want("寫完一次", 1, "app:chatgpt=done")
	}
	t.Run("收著側邊欄，切走又切回來", func(t *testing.T) { // 切過去才看到它在跑，不是在那個視窗送出的
		g := sent(t)
		g.show(10, a, gptClosed(8, "前停", "甲"))
		g.show(4, a, gptClosed(8, "前", "丙"))
		g.show(4, a, gptClosed(8, "前停", "甲"))
		lights(g, "切回來", 1)
		g.show(4, a, gptClosed(8, "前", "丙"))
		g.show(4, a, gptAt(8, "前", "31|甲|跑", "32|丙|看"))
		lights(g, "打開側邊欄", 1)
		end(g)
	})
	t.Run("收起側邊欄的同一秒切過去", func(t *testing.T) {
		g := sent(t)
		g.show(10, a, gptAt(8, "前", "31|甲|跑", "32|丙|看"))
		g.show(4, a, gptClosed(8, "前停", "甲"))
		lights(g, "切過去", 1)
		g.show(4, a, gptAt(8, "前", "31|甲|跑", "32|丙|看"))
		end(g)
	})
	t.Run("第二個視窗重新載入", func(t *testing.T) { // 只讀得到標題，按鈕都不見了
		g := sent(t)
		g.show(10, a, gptAt(8, "前停", "31|甲|看跑", "32|丙|"))
		g.show(4, a, func() gptWin { return gptWin{h: 8, front: true, view: "甲"} })
		g.show(4, a, gptAt(8, "前停", "31|甲|看跑", "32|丙|"))
		lights(g, "載入完", 1)
		g.show(2, a, gptAt(8, "前", "31|甲|跑", "32|丙|看"))
		end(g)
	})
	t.Run("兩個視窗都收起側邊欄，裡面有同名的兩個", func(t *testing.T) { // 都看不到的時候不能配對
		g := newGPTLive(t)
		a := gptAt(7, "前", "1|丙|看", "2|甲|跑")
		b := gptAt(8, "", "31|丙|看", "32|甲|跑", "33|甲|跑")
		g.show(12, a)
		g.show(12, a, b)
		lights(g, "兩個甲", 2)
		g.show(5, a, gptClosed(8, "", "丙"))
		g.show(5, a, b)
		lights(g, "再打開", 2)
	})
}

// 三個視窗都開著同一個對話，輪流收起、打開側邊欄（5 秒內的所有組合）：一直只能亮一個燈，只算一次
func TestGPTThreeWindowsRelay(t *testing.T) {
	for seed := range 7 * 7 * 7 * 7 * 7 {
		s, st, now := newScanner(), NewState(), int64(1_000_000)
		st.now = func() time.Time { return time.UnixMilli(now) }
		n, left := 0, seed
		for sec := range 23 {
			open := 7 // 哪幾個視窗看得到側邊欄
			if sec >= 10 && sec < 15 {
				open, left = left%7+1, left/7
			}
			var wins []gptWin
			for i := range 3 {
				w := gptWin{h: uintptr(7 + i), names: []string{"傳送"}, view: "丙"}
				if open&(1<<i) != 0 {
					w.rows = []gptRow{{id: fmt.Sprintf("42.%d.2", 7+i), title: "甲", busy: sec < 13, unread: sec >= 13}}
				}
				wins = append(wins, w)
			}
			now += 1000
			s.gptScan(wins, false, false, now)
			s.sweep(now)
			n += len(st.ApplyScan(s.list()))
			if l := strings.Fields(st.Lights()); len(l) > 1 {
				t.Fatalf("第 %d 組第 %d 秒亮了好幾個：%v", seed, sec, l)
			}
		}
		if n != 1 {
			t.Fatalf("第 %d 組完成 %d 次（要 1）", seed, n)
		}
	}
}

// 換過編號的還用著舊編號的 key，舊編號又出現：兩個不能同名，會當掉（1.19.18 發佈前，隨機畫面測出來的）
func TestGPTKeyUnique(t *testing.T) {
	g := newGPTLive(t)
	a := gptAt(7, "前", "1|丙|看")
	g.show(2, a, gptAt(8, "", "31|丙|看"))
	g.show(9, a, gptAt(8, "", "31|丙|看", "32|甲|"))
	g.show(2, a, gptAt(8, "", "31|丙|看", "32|甲|跑"))
	g.show(2, a, gptAt(8, "", "31|丙|看", "33|甲|跑"))
	g.show(3, a, gptAt(8, "", "31|丙|看", "33|甲|跑", "32|乙|跑"))
	if l := strings.Fields(g.s.Lights()); len(l) != 2 {
		t.Errorf("要亮兩個：%v", l)
	}
}

// 三個視窗、完全隨機的畫面（真的 App 不會這樣）：不能當掉，同樣的畫面結果要一樣，關掉的視窗不能還記著
func TestGPTWindowsRandom(t *testing.T) {
	titles := []string{"甲", "乙", "甲", "ChatGPT", "新對話"}
	play := func(seed int64) (out string) {
		r := rand.New(rand.NewSource(seed))
		s, now := newScanner(), int64(1_000_000)
		for range 60 {
			now += 1000
			var wins []gptWin
			for h := uintptr(7); h < 10; h++ {
				if r.Intn(5) == 0 {
					continue // 關掉了
				}
				w := gptWin{h: h, front: r.Intn(3) == 0, view: titles[r.Intn(5)], names: []string{"傳送"}}
				if r.Intn(2) == 0 {
					w.names = append(w.names, "停止")
				}
				if r.Intn(5) == 0 {
					w.names = append(w.names, "核准")
				}
				if r.Intn(8) == 0 {
					w.names = nil
				}
				cur := r.Intn(6)
				for i := range r.Intn(5) {
					w.rows = append(w.rows, gptRow{id: fmt.Sprintf("42.%d.%d", h, i+r.Intn(2)*5), title: titles[r.Intn(5)],
						busy: r.Intn(2) == 0, wait: r.Intn(6) == 0, unread: r.Intn(4) == 0, failed: r.Intn(8) == 0, cur: i == cur})
				}
				wins = append(wins, w)
			}
			s.gptScan(wins, r.Intn(3) > 0, r.Intn(9) == 0, now)
			s.sweep(now)
			for _, p := range s.gptPanes {
				if p.scanner == nil {
					continue
				}
				for _, x := range p.runs(now) {
					for h := range x.by {
						if !slices.ContainsFunc(s.gptPanes, func(q *gptPane) bool { return q.h == h }) {
							t.Fatalf("還記著關掉的視窗 %d（%d）", h, seed)
						}
					}
				}
			}
			for _, it := range s.list() {
				out += fmt.Sprintf("%s %v %v %d %d;", it.Key, it.Gen, it.Review, it.GenSince, it.FinishedAt)
			}
		}
		return out
	}
	for seed := range int64(200) {
		if play(seed) != play(seed) {
			t.Fatalf("結果不固定（%d）", seed)
		}
	}
}

// 只有一個視窗：「正在看」的標記不見、標題沒變，就還是同一個（同名的有兩列時，標題認不出來）
func TestGPTCurMarkGone(t *testing.T) {
	g := newGPTLive(t)
	g.show(3, gptAt(7, "前停", "1|甲|看跑", "2|甲|"))
	g.show(4, gptView(7, "前停", "甲", "1|甲|跑", "2|甲|"))
	g.want("還是一個", 0, "app:chatgpt=working*")
	g.show(4, gptView(7, "前", "甲", "1|甲|", "2|甲|"))
	g.want("寫完一次", 1, "app:chatgpt=done*")
}

// 只有一個視窗：標記不見、只剩「核准」鈕（停止鈕也不見），是在等你，還沒寫完
func TestGPTCurMarkGoneReview(t *testing.T) {
	g := newGPTLive(t)
	g.show(3, gptAt(7, "前停", "1|甲|看跑"))
	g.show(5, func() gptWin {
		w := gptView(7, "前", "甲", "1|甲|")()
		w.names = append(w.names, "核准")
		return w
	})
	g.want("等你核准", 0, "app:chatgpt=review*")
	g.show(5, gptAt(7, "前停", "1|甲|看跑"))
	g.show(4, gptAt(7, "前", "1|甲|看"))
	g.want("寫完一次", 1, "app:chatgpt=done*")
}
