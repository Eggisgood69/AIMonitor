package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// 對話換編號、側邊欄的列突然出現或不見、開兩個視窗：每個對話只能亮一個燈、只算一次完成。
// 1.19.15 複查時用模擬畫面找到的（1.19.16 修）

// 整條路：畫面 → 偵測 → 跟 Codex 紀錄配對 → 亮燈、統計
type gptLive struct {
	*cxFixture
	scan *scanRig
	s    *State
	n    int  // 完成幾次
	many bool // 開過兩個以上的視窗
}

func newGPTLive(t *testing.T) *gptLive {
	g := &gptLive{cxFixture: newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`), scan: newScanRig(t), s: NewState()}
	g.s.now = func() time.Time { return *g.now }
	return g
}

// 每秒掃一次，掃 times 次
func (g *gptLive) show(times int, wins ...func() gptWin) {
	for ; times > 0; times-- {
		g.step(time.Second)
		g.scan.now = g.now.UnixMilli()
		var list []gptWin
		for _, w := range wins {
			list = append(list, w())
		}
		g.scan.gptWins(0, true, list...)
		g.many = g.many || len(list) > 1
		g.n += len(g.s.ApplyScan(g.merge(g.scan.s.list()...)))
	}
}

func (g *gptLive) want(what string, n int, lights string) {
	g.t.Helper()
	l := g.s.Lights()
	if g.n != n || l != lights && !(g.many && gptStates(l) == gptStates(lights)) {
		g.t.Errorf("%s：完成 %d 次（要 %d）、燈 %q（要 %q）", what, g.n, n, l, lights)
	}
}

// 開好幾個視窗時，同一個對話叫什麼名字要看是哪個視窗的：只比有幾個燈、各是什麼狀態、是不是正在看
func gptStates(lights string) string {
	list := strings.Fields(regexp.MustCompile(`app:chatgpt[^=]*`).ReplaceAllString(lights, gptAppKey))
	slices.Sort(list)
	return strings.Join(list, " ")
}

// 第 h 個視窗的畫面；status 裡有「前」= 前景視窗、「停」= 有停止鈕
func gptAt(h uintptr, status string, rows ...string) func() gptWin {
	return func() gptWin {
		nodes := gptScreen(rows...)
		if strings.Contains(status, "停") {
			nodes = append(nodes, uiNode{typ: uiButton, name: "停止"})
		}
		for i := range nodes {
			nodes[i].id = strings.Replace(nodes[i].id, "42.7.", fmt.Sprintf("42.%d.", h), 1)
		}
		return newGPTWin(h, strings.Contains(status, "前"), nodes)
	}
}

// 側邊欄收起來的視窗：只有畫面上的標題
func gptClosed(h uintptr, status, view string) func() gptWin { return gptView(h, status, view) }

// 正在看的對話沒列在側邊欄裡（太舊、專案收起來）
func gptView(h uintptr, status, view string, rows ...string) func() gptWin {
	return func() gptWin {
		w := gptAt(h, status, rows...)()
		w.view = view
		return w
	}
}

const (
	bg  = gptBgKey
	win = gptAppKey + ":win:"
)

// 正在看的剛開始跑就從側邊欄消失，同時切到沒出現過的待命對話：是切走，不是換編號
func TestGPTSwitchToNewIdleRow(t *testing.T) {
	g := newGPTLive(t)
	g.show(1, gptAt(7, "前停", "1|甲|看跑"))
	g.show(3, gptAt(7, "前", "6|乙|看"))
	g.want("甲不知道寫完沒", 0, "")
	g.show(2, gptAt(7, "前", "1|甲|跑", "6|乙|看"))
	g.want("甲還在跑", 0, bg+"1=working")
	g.show(3, gptAt(7, "前", "1|甲|未", "6|乙|看"))
	g.want("甲寫完", 1, bg+"1=done")
}

// 背景的剛開始跑就從側邊欄消失，同時露出一列本來就未讀的：不是它寫完
func TestGPTOldUnreadRowAppears(t *testing.T) {
	g := newGPTLive(t)
	g.show(1, gptAt(7, "前", "1|甲|跑", "3|丙|看"))
	g.show(3, gptAt(7, "前", "6|乙|未", "3|丙|看"))
	g.want("甲不知道寫完沒", 0, "")
	g.show(2, gptAt(7, "前", "1|甲|跑", "6|乙|未", "3|丙|看"))
	g.want("甲還在跑，乙沒有燈", 0, bg+"1=working")
	g.show(3, gptAt(7, "前", "1|甲|未", "6|乙|未", "3|丙|看"))
	g.want("甲寫完", 1, bg+"1=done")
}

// 好幾個對話同時換編號
func TestGPTRenumberTogether(t *testing.T) {
	t.Run("兩個背景的", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|跑", "2|乙|跑", "3|丙|看"))
		g.show(1, gptAt(7, "前", "4|甲|跑", "5|乙|跑", "3|丙|看"))
		g.want("還是兩個", 0, bg+"1=working "+bg+"2=working")
		g.show(3, gptAt(7, "前", "4|甲|未", "5|乙|未", "3|丙|看"))
		g.want("兩個都寫完", 2, bg+"1=done "+bg+"2=done")
	})
	t.Run("換編號的同時都寫完", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|跑", "2|乙|跑", "3|丙|看"))
		g.show(3, gptAt(7, "前", "4|甲|未", "5|乙|未", "3|丙|看"))
		g.want("兩個都寫完", 2, bg+"1=done "+bg+"2=done")
	})
	t.Run("其中一個還改了標題", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|跑", "2|乙|跑", "3|丙|看"))
		g.show(1, gptAt(7, "前", "4|甲|跑", "5|範例標題|跑", "3|丙|看"))
		g.want("還是兩個", 0, bg+"1=working "+bg+"2=working")
		g.show(3, gptAt(7, "前", "4|甲|未", "5|範例標題|未", "3|丙|看"))
		g.want("兩個都寫完", 2, bg+"1=done "+bg+"2=done")
	})
	t.Run("正在看的和背景的", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前停", "1|甲|看跑", "2|乙|跑"))
		g.show(1, gptAt(7, "前停", "4|甲|看跑", "5|範例標題|跑"))
		g.want("還是兩個", 0, bg+"2=working app:chatgpt=working*")
		g.show(3, gptAt(7, "前", "4|甲|看", "5|範例標題|未"))
		g.want("兩個都寫完", 2, bg+"2=done app:chatgpt=done*")
	})
	t.Run("換編號的同時切到另一個在跑的", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前停", "1|甲|看跑"))
		since := g.scan.now
		g.show(1, gptAt(7, "前停", "4|甲|跑", "6|乙|看跑"))
		if it := g.scan.s.items[gptA]; it == nil || it.GenSince != since || it.Conv != "42.7.4" {
			t.Errorf("甲還是甲：%v", g.scan.s.list())
		}
		g.show(3, gptAt(7, "前", "4|甲|未", "6|乙|看"))
		g.want("兩個都寫完", 2, bg+"1=done app:chatgpt=done*")
	})
	t.Run("分不出是哪一個就不接", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|跑", "2|甲|跑", "3|丙|看"))
		g.show(3, gptAt(7, "前", "4|甲|跑", "3|丙|看")) // 一個換編號、一個看不到
		g.show(3, gptAt(7, "前", "4|甲|未", "2|甲|未", "3|丙|看"))
		g.want("兩個同名的", 2, bg+"2=done "+bg+"4=done")
		g = newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|跑", "3|丙|看"))
		g.show(3, gptAt(7, "前", "4|丁|跑", "5|戊|跑", "3|丙|看")) // 甲看不到，同時多了兩個別的
		g.show(3, gptAt(7, "前", "1|甲|未", "4|丁|未", "5|戊|未", "3|丙|看"))
		g.want("三個不同的", 3, bg+"1=done "+bg+"4=done "+bg+"5=done")
	})
	t.Run("切走後晚一秒才看到新編號", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前停", "1|甲|看跑", "2|乙|"))
		g.show(1, gptView(7, "前", "乙", "2|乙|"))
		g.show(2, gptAt(7, "前", "5|甲|跑", "6|丁|跑", "2|乙|看"))
		g.want("甲還是甲", 0, bg+"1=working "+bg+"6=working")
	})
}

// 切到一個之前看不到、還在跑的背景對話：它是它，原本那個是原本那個
func TestGPTSwitchToAwayRow(t *testing.T) {
	g := newGPTLive(t)
	g.show(12, gptAt(7, "前", "6|乙|跑", "2|丙|看"))
	g.show(3, gptAt(7, "前", "2|丙|看"))
	g.show(1, gptAt(7, "前停", "1|甲|看跑", "2|丙|"))
	g.show(1, gptAt(7, "前停", "6|乙|看跑", "2|丙|"))
	g.show(3, gptAt(7, "前停", "1|甲|未", "6|乙|看跑", "2|丙|"))
	g.want("甲寫完、乙還在跑", 1, bg+"1=done app:chatgpt=working*")
	g.show(3, gptAt(7, "前", "1|甲|未", "6|乙|看", "2|丙|"))
	g.want("乙寫完", 2, bg+"1=done app:chatgpt=done*")
}

// 開兩個視窗，提供側邊欄的那個把側邊欄收起來：改看另一個視窗的（同一個對話在每個視窗的編號不同）
func TestGPTSideWindowCollapsed(t *testing.T) {
	t.Run("第二個視窗看得到在跑、待核准的", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|看", "2|乙|"), gptAt(8, "", "31|甲|看", "32|乙|"))
		g.show(4, gptClosed(7, "", "甲"), gptAt(8, "前", "31|甲|看", "32|乙|跑"))
		g.want("乙在跑", 0, bg+"2=working")
		g.show(1, gptClosed(7, "", "甲"), gptAt(8, "前", "31|甲|看", "32|乙|核"))
		g.want("乙待核准", 0, bg+"2=review")
		g.show(3, gptClosed(7, "", "甲"), gptAt(8, "前", "31|甲|看", "32|乙|未"))
		g.want("乙寫完", 1, bg+"2=done")
	})
	t.Run("正在看的", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|看", "2|乙|"), gptAt(8, "", "31|甲|", "32|乙|看"))
		g.show(4, gptClosed(7, "", "甲"), gptAt(8, "前", "31|甲|", "32|乙|看跑"))
		g.want("乙在跑", 0, "app:chatgpt=working*")
	})
	// 收起來之前就在跑、寫完還沒看的：換視窗後接著算，換回來也不會再算一次
	for _, codex := range []bool{false, true} {
		name, key := "接著算（聊天）", bg+"2"
		if codex {
			name, key = "接著算（Codex）", "cx:00000001"
		}
		t.Run(name, func(t *testing.T) {
			g := newGPTLive(t)
			if codex {
				g.event("task_started")
			}
			g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑", "3|丙|"), gptAt(8, "", "31|甲|看", "32|乙|跑", "33|丙|"))
			g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|跑", "33|丙|"))
			g.want("還在跑", 0, key+"=working")
			if codex {
				g.event("task_complete")
			}
			g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|未", "33|丙|"))
			g.want("寫完", 1, key+"=done")
			// 第一個視窗打開側邊欄，第二個收起來
			g.show(4, gptAt(7, "前", "1|甲|看", "2|乙|未", "3|丙|"), gptClosed(8, "", "甲"))
			g.want("換回來", 1, key+"=done")
			g.show(1, gptAt(7, "前", "1|甲|", "2|乙|看", "3|丙|"), gptClosed(8, "", "甲"))
			g.want("點開", 1, key+"=done*")
			g.show(12, gptAt(7, "前", "1|甲|", "2|乙|看", "3|丙|"), gptClosed(8, "", "甲"))
			g.want("看過就熄", 1, "")
		})
		t.Run(name+"：寫完才收起來，在另一個視窗點開", func(t *testing.T) {
			g := newGPTLive(t)
			if codex {
				g.event("task_started")
			}
			g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑"), gptAt(8, "", "31|甲|看", "32|乙|跑"))
			if codex {
				g.event("task_complete")
			}
			g.show(3, gptAt(7, "前", "1|甲|看", "2|乙|未"), gptAt(8, "", "31|甲|看", "32|乙|未"))
			g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|未"))
			g.want("燈還在", 1, key+"=done")
			g.show(12, gptClosed(7, "", "甲"), gptAt(8, "前", "31|甲|", "32|乙|看"))
			g.want("看過就熄", 1, "")
		})
		t.Run(name+"：正在看的那個", func(t *testing.T) {
			g := newGPTLive(t)
			fg := "app:chatgpt"
			if codex {
				fg = "cx:00000001"
				g.event("task_started")
			}
			g.show(12, gptAt(7, "前停", "1|甲|", "2|乙|看跑"), gptAt(8, "", "31|甲|看", "32|乙|跑"))
			g.show(5, gptClosed(7, "前停", "乙"), gptAt(8, "", "31|甲|看", "32|乙|跑"))
			g.want("還是一個", 0, fg+"=working*")
			if codex {
				g.event("task_complete")
			}
			g.show(4, gptClosed(7, "前", "乙"), gptAt(8, "", "31|甲|看", "32|乙|"))
			g.want("寫完一次", 1, fg+"=done*")
		})
	}
	t.Run("兩個同名的都在跑", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑", "3|乙|跑"), gptAt(8, "", "31|甲|看", "32|乙|跑", "33|乙|跑"))
		g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|跑", "33|乙|跑"))
		g.want("還是兩個", 0, bg+"2=working "+bg+"3=working")
		g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|未", "33|乙|跑"))
		g.show(5, gptAt(7, "前", "1|甲|看", "2|乙|未", "3|乙|未"), gptClosed(8, "", "甲"))
		g.want("各算一次", 2, bg+"2=done "+bg+"3=done")
	})
	t.Run("收起來那一刻看不到的，換視窗後看得到", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑"), gptAt(8, "", "31|甲|看"))
		g.show(4, gptAt(7, "前", "1|甲|看"), gptAt(8, "", "31|甲|看"))
		g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|跑"))
		g.want("接著亮", 0, bg+"2=working")
		g.show(4, gptClosed(7, "前", "甲"), gptAt(8, "", "31|甲|看", "32|乙|未"))
		g.show(4, gptAt(7, "前", "1|甲|看", "2|乙|未"), gptClosed(8, "", "甲"))
		g.want("只算一次", 1, bg+"2=done")
	})
	t.Run("正在看的那個先不見，再換視窗", func(t *testing.T) {
		g := newGPTLive(t)
		b := gptAt(8, "", "31|甲|看", "32|乙|跑")
		g.show(12, gptAt(7, "前停", "1|甲|", "2|乙|看跑"), b)
		g.show(3, gptView(7, "前停", "乙", "1|甲|"), b)
		g.show(5, gptClosed(7, "前停", "乙"), b)
		g.want("還是同一個", 0, "app:chatgpt=working*")
		g.show(4, gptClosed(7, "前", "乙"), gptAt(8, "", "31|甲|看", "32|乙|未"))
		g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|未"), gptClosed(8, "", "甲"))
		g.want("只算一次", 1, "")
	})
	t.Run("剛收起來就點開在跑的那個，馬上寫完", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "", "1|甲|", "2|乙|跑", "3|丙|看"), gptAt(8, "前", "31|甲|看", "32|乙|跑", "33|丙|"))
		g.show(1, gptAt(7, "前停", "1|甲|", "2|乙|看跑", "3|丙|"), gptClosed(8, "", "甲"))
		g.show(5, gptAt(7, "前", "1|甲|", "2|乙|看", "3|丙|"), gptClosed(8, "", "甲"))
		g.want("只算一次", 1, "app:chatgpt=done*")
	})
	t.Run("視窗關掉", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑"), gptAt(8, "", "31|甲|看", "32|乙|跑"))
		g.show(3, gptAt(8, "前", "31|甲|看", "32|乙|跑"))
		g.want("還是同一個", 0, bg+"2=working")
		g.show(3, gptAt(8, "前", "31|甲|看", "32|乙|未"))
		g.want("寫完", 1, bg+"2=done")
	})
}

// 開兩個視窗又有同名對話：前景視窗的停止鈕要算在側邊欄裡同名、在跑的那一列上
func TestGPTTwoWindowsSameTitle(t *testing.T) {
	side := func(a, b string) func() gptWin { return gptAt(7, "", "1|甲|"+a, "2|甲|"+b, "3|丙|看") }
	start := func(t *testing.T) *gptLive { // 先看著第一個視窗：側邊欄固定用它的
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|", "2|甲|", "3|丙|看"), gptAt(8, "", "31|甲|", "32|甲|看"))
		return g
	}
	t.Run("前景有側邊欄", func(t *testing.T) {
		g := start(t)
		g.show(2, gptAt(7, "前", "1|甲|", "2|甲|跑", "3|丙|看"), gptAt(8, "停", "31|甲|", "32|甲|看跑"))
		g.want("看著丙", 0, bg+"2=working")
		g.show(3, side("", "跑"), gptAt(8, "前停", "31|甲|", "32|甲|看跑"))
		g.want("只亮一個", 0, "app:chatgpt=working*")
		g.show(3, side("", "未"), gptAt(8, "前", "31|甲|", "32|甲|看"))
		g.want("只算一次", 1, "app:chatgpt=done*")
	})
	t.Run("前景沒有側邊欄", func(t *testing.T) {
		g := start(t)
		g.show(3, side("", "跑"), gptClosed(8, "前停", "甲"))
		g.want("只亮一個", 0, "app:chatgpt=working*")
		g.show(3, side("", "未"), gptClosed(8, "前", "甲"))
		g.want("只算一次", 1, "app:chatgpt=done*")
	})
	t.Run("前景沒有側邊欄，兩個都在跑", func(t *testing.T) {
		g := start(t)
		g.show(3, side("跑", "跑"), gptClosed(8, "前停", "甲"))
		if got := len(strings.Fields(g.s.Lights())); got != 2 {
			t.Errorf("要亮兩個：%q", g.s.Lights())
		}
		g.show(3, side("未", "未"), gptClosed(8, "前", "甲"))
		if g.n != 2 {
			t.Errorf("完成 %d 次（要 2）", g.n)
		}
	})
	t.Run("前景沒有側邊欄，兩個都寫完：分不出看的是哪個就不熄", func(t *testing.T) {
		g := start(t)
		g.show(3, side("跑", "跑"), gptClosed(8, "前", "丙"))
		g.show(3, side("未", "未"), gptClosed(8, "前", "丙"))
		g.show(12, side("未", "未"), gptClosed(8, "前", "甲"))
		g.want("都還亮著", 2, bg+"1=done "+bg+"2=done")
	})
	t.Run("兩個視窗的順序不同", func(t *testing.T) {
		g := start(t)
		g.show(3, side("", "跑"), gptAt(8, "前", "32|甲|跑", "31|甲|看"))
		g.want("看著沒在跑的", 0, bg+"2=working")
		g = start(t)
		g.show(3, side("", ""), gptAt(8, "前", "32|甲|看", "31|甲|")) // 都沒在跑：照順序，對錯了
		g.show(3, side("", "跑"), gptAt(8, "前停", "32|甲|看跑", "31|甲|"))
		g.want("開始跑才看得出是哪個", 0, "app:chatgpt=working*")
		g.show(3, side("", "未"), gptAt(8, "前", "32|甲|看", "31|甲|"))
		g.want("只算一次", 1, "app:chatgpt=done*")
	})
	t.Run("看著沒在跑的那個", func(t *testing.T) {
		g := start(t)
		g.show(3, side("", "跑"), gptAt(8, "前", "31|甲|看", "32|甲|跑"))
		g.want("另一個在背景跑", 0, bg+"2=working")
		g.show(3, side("", "未"), gptAt(8, "前", "31|甲|看", "32|甲|未"))
		g.want("只算一次", 1, bg+"2=done")
	})
	t.Run("兩個都在跑", func(t *testing.T) {
		for _, first := range []bool{true, false} { // 哪一個先寫完
			g := start(t)
			g.show(3, side("跑", "跑"), gptAt(8, "前停", "31|甲|跑", "32|甲|看跑"))
			if got := len(strings.Fields(g.s.Lights())); got != 2 {
				t.Errorf("要亮兩個：%q", g.s.Lights())
			}
			if first {
				g.show(3, side("未", "跑"), gptAt(8, "前停", "31|甲|未", "32|甲|看跑"))
			} else {
				g.show(3, side("跑", "未"), gptAt(8, "前", "31|甲|跑", "32|甲|看"))
			}
			g.show(3, side("未", "未"), gptAt(8, "前", "31|甲|未", "32|甲|看"))
			if g.n != 2 {
				t.Errorf("先寫完的是第一個 %v：完成 %d 次（要 2）", first, g.n)
			}
		}
	})
	t.Run("換看另一個同名的", func(t *testing.T) {
		g := start(t)
		g.show(3, side("", "跑"), gptAt(8, "前停", "31|甲|", "32|甲|看跑"))
		g.show(3, side("", "跑"), gptAt(8, "前", "31|甲|看", "32|甲|跑"))
		g.want("轉成背景", 0, bg+"2=working")
		g.show(3, side("", "未"), gptAt(8, "前", "31|甲|看", "32|甲|未"))
		g.want("只算一次", 1, bg+"2=done")
	})
	t.Run("正在看的不在側邊欄裡，同名的另一個在", func(t *testing.T) {
		g := start(t)
		g.show(3, gptAt(7, "", "1|甲|", "3|丙|看"), gptView(8, "前停", "甲", "31|甲|", "33|丙|"))
		g.show(3, gptAt(7, "", "1|甲|", "3|丙|看"), gptView(8, "前", "丙", "31|甲|", "33|丙|"))
		g.want("沒在跑的那個不能算到", 0, "")
		g = start(t)
		g.show(3, gptAt(7, "", "1|甲|跑", "3|丙|看"), gptView(8, "前停", "甲", "31|甲|跑", "33|丙|"))
		g.want("兩個都在跑", 0, bg+"1=working app:chatgpt=working*")
	})
}

// 在背景跑、側邊欄收起來、點開看著它寫完，再打開側邊欄：不會再算一次
func TestGPTWatchedWhileCollapsed(t *testing.T) {
	for _, unread := range []string{"", "未"} { // App 有時正在看的也標未讀
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|跑", "2|乙|看"))
		g.show(4, gptClosed(7, "前", "乙"))
		g.show(4, gptClosed(7, "前停", "甲"))
		g.want("看著它跑", 0, "app:chatgpt=working*")
		g.show(3, gptClosed(7, "前", "甲"))
		g.want("寫完", 1, "app:chatgpt=done*")
		g.show(3, gptAt(7, "前", "1|甲|看"+unread, "2|乙|"))
		g.want("打開側邊欄", 1, "app:chatgpt=done*")
	}
}

// 畫面上有輸入框（box = 它的編號，空的 = 讀不到）；沒有給列 = 側邊欄收起來
func gptBoxed(h uintptr, status, view, box string, rows ...string) func() gptWin {
	return func() gptWin {
		w := gptView(h, status, view, rows...)()
		w.box = box
		return w
	}
}

func TestGPTBox(t *testing.T) {
	w := newGPTWin(7, true, []uiNode{{typ: uiDocument, name: "甲", id: "42.7.2"}, {typ: uiEdit, id: "42.7.3", class: "search-input"},
		{typ: uiEdit, id: "42.7.4", class: "ProseMirror ProseMirror-focused"}, {typ: uiEdit, class: "ProseMirror"}, {typ: uiButton, name: "傳送", id: "42.7.5", class: "ProseMirror"}})
	if w.box != "42.7.4" {
		t.Errorf("只認輸入訊息的那個：%q", w.box)
	}
}

// 側邊欄收起來時看著新對話寫完，App 剛好改了標題（2026-12-31 實測：寫完後 0.3 秒）：不是切走，要亮、要算
func TestGPTRenamedAsItEnds(t *testing.T) {
	const run, ok = "app:chatgpt=working*", "app:chatgpt=done*"
	for _, front := range []string{"前", ""} {
		for late := range 5 { // 寫完幾秒後才改
			for _, after := range []string{"看", "看未", "", "未"} { // 再打開側邊欄時的樣子
				g := newGPTLive(t)
				name := fmt.Sprintf("%q 晚 %d 秒 %q", front, late, after)
				g.show(3, gptBoxed(7, front, "ChatGPT", "空白"))
				g.show(4, gptBoxed(7, front+"停", "你打的那句話", "a"))
				g.show(6, gptBoxed(7, front+"停", "自動標題", "a"))
				g.want(name+"：在跑", 0, run)
				g.show(late, gptBoxed(7, front, "自動標題", "a"))
				g.show(4, gptBoxed(7, front, "又改了", "a"))
				g.want(name+"：寫完", 1, ok)
				other := "2|乙|看"
				if strings.Contains(after, "看") {
					other = "2|乙|"
				}
				g.show(12, gptAt(7, front, "1|又改了|"+after, other))
				if g.n != 1 {
					t.Errorf("%s：打開側邊欄後算了 %d 次", name, g.n)
				}
				g.show(2, gptBoxed(7, front, "又改了", "a"))
				g.show(4, gptBoxed(7, front+"停", "又改了", "a"))
				g.show(4, gptBoxed(7, front, "再改一次", "a"))
				g.want(name+"：再問一次", 2, ok)
			}
		}
	}
}

// 收著側邊欄切回一個快寫完的 Codex 對話，紀錄先寫完、停止鈕才消失、又改標題：不是看著它開始跑的，由紀錄算就好
func TestGPTCodexBackAsItEnds(t *testing.T) {
	for late := range 3 {
		g := newGPTLive(t)
		g.show(3, gptBoxed(7, "前", "ChatGPT", "空白"))
		g.event("task_started")
		g.show(6, gptBoxed(7, "前停", "初稿", "a"))
		g.show(10, gptBoxed(7, "前", "乙", "b"))
		g.step(900 * time.Millisecond)
		g.event("task_complete")
		g.step(-900 * time.Millisecond)
		g.show(1, gptBoxed(7, "前停", "甲", "c"))
		g.show(late, gptBoxed(7, "前", "甲", "c"))
		g.show(5, gptBoxed(7, "前", "改了", "c"))
		if g.n != 1 || len(g.s.TakeFinished()) != 1 {
			t.Errorf("晚 %d 秒：完成 %d 次（要 1）、燈 %q", late, g.n, g.s.Lights())
		}
	}
}

// 看著甲開始跑、切到也在跑的乙、再回到早就寫完的甲：甲的輸入框跟開始時一樣，不能當成剛寫完
func TestGPTBoxOldRun(t *testing.T) {
	g := newGPTLive(t)
	g.show(3, gptBoxed(7, "前", "甲", "a"))
	g.show(5, gptBoxed(7, "前停", "甲", "a"))
	g.show(5, gptBoxed(7, "前停", "乙", "b"))
	g.show(5, gptBoxed(7, "前", "甲", "a"))
	if g.n != 0 {
		t.Errorf("完成 %d 次（要 0）", g.n)
	}
}

// 看過甲跑完，離開後它又跑一輪（在別的地方送的）、換了標題，回來看著寫完又改標題：這一輪不是看著開始的，由紀錄算就好
func TestGPTCodexSecondRunUnseen(t *testing.T) {
	g := newGPTLive(t)
	g.show(2, gptBoxed(7, "前", "甲", "a"))
	g.event("task_started")
	g.show(5, gptBoxed(7, "前停", "甲", "a"))
	g.event("task_complete")
	g.show(12, gptBoxed(7, "前", "甲", "a"))
	g.show(3, gptBoxed(7, "前", "乙", "b"))
	g.event("task_started")
	g.show(10, gptBoxed(7, "前", "乙", "b"))
	g.step(900 * time.Millisecond)
	g.event("task_complete")
	g.step(-900 * time.Millisecond) // 紀錄比畫面早一點寫完
	g.show(1, gptBoxed(7, "前停", "丙", "a"))
	g.show(5, gptBoxed(7, "前", "改了", "a"))
	if g.n != 2 {
		t.Errorf("完成 %d 次（要 2）、燈 %q", g.n, g.s.Lights())
	}
}

// 整輪畫面標題都是「ChatGPT」、寫完才有標題：配不到 Codex 紀錄，由紀錄算就好
func TestGPTCodexNoTitleYet(t *testing.T) {
	for late := range 3 {
		g := newGPTLive(t)
		g.show(4, gptBoxed(7, "前", "ChatGPT", "空白"))
		g.event("task_started")
		g.show(6, gptBoxed(7, "前停", "ChatGPT", "a"))
		g.event("task_complete")
		g.show(late, gptBoxed(7, "前", "ChatGPT", "a"))
		g.show(5, gptBoxed(7, "前", "自動標題", "a"))
		if g.n != 1 {
			t.Errorf("晚 %d 秒：完成 %d 次（要 1）、燈 %q", late, g.n, g.s.Lights())
		}
	}
}

// 側邊欄打開時，列比畫面早一拍知道寫完、改了標題：不會畫面算一次、列又算一次
func TestGPTRowRenamedFirst(t *testing.T) {
	for _, box := range []string{"", "a"} {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|跑", "2|乙|看"))
		g.show(4, gptClosed(7, "前", "乙"))
		g.show(5, gptBoxed(7, "前停", "甲", box))
		g.show(1, gptBoxed(7, "前", "甲", box, "1|改了|看未", "2|乙|"))
		g.show(4, gptBoxed(7, "前", "改了", box, "1|改了|看", "2|乙|"))
		if g.n != 1 {
			t.Errorf("編號 %q：完成 %d 次（要 1）、燈 %q", box, g.n, g.s.Lights())
		}
	}
}

// 回到在背景跑的 Codex 對話，但認不出是哪一個（專案收起來只剩別的列；離開的時候改了標題）：寧可少算，不能畫面算一次、紀錄又算一次
func TestGPTCodexBackUnknown(t *testing.T) {
	for _, x := range []struct {
		name, view string
		rows       []string // 離開後側邊欄還剩哪些列
	}{{"專案收起來", "甲", []string{"2|乙|看"}}, {"離開時改了標題", "自動標題", nil}, {"兩樣都有", "自動標題", []string{"2|乙|看"}}} {
		for late := range 3 {
			g := newGPTLive(t)
			g.show(3, gptAt(7, "前", "1|甲|", "2|乙|看"))
			g.event("task_started")
			g.show(6, gptAt(7, "前停", "1|甲|看跑", "2|乙|"))
			g.show(6, gptAt(7, "前", "1|甲|跑", "2|乙|看"))
			g.show(4, gptBoxed(7, "前", "乙", "b", x.rows...))
			var rows []string
			for _, r := range x.rows {
				rows = append(rows, strings.TrimSuffix(r, "看"))
			}
			g.show(late, gptBoxed(7, "前", x.view, "a", rows...)) // 停止鈕晚一秒才出現
			g.show(5, gptBoxed(7, "前停", x.view, "a", rows...))
			g.event("task_complete")
			g.show(4, gptBoxed(7, "前", "又改了", "a", rows...))
			if g.n != 1 || len(g.s.TakeFinished()) != 1 {
				t.Errorf("%s、晚 %d 秒：完成 %d 次（要 1）、燈 %q", x.name, late, g.n, g.s.Lights())
			}
		}
	}
}

// 標題變了、輸入框也不是同一個（或讀不到、剛整個重新載入）：可能是你切走了，不算寫完。
// 標題沒變就還是同一個，不管輸入框：Codex 模式切走再切回來，輸入框會換一個（實測）
func TestGPTBoxOnlyProvesSame(t *testing.T) {
	for _, x := range []struct {
		name, run, box, view string
		reload               bool
		n                    int
	}{
		{"切到別的對話", "a", "b", "乙", false, 0},
		{"切到空白新對話", "a", "b", "ChatGPT", false, 0},
		{"寫完後讀不到輸入框", "a", "", "乙", false, 0},
		{"一直讀不到輸入框", "", "", "乙", false, 0},
		{"寫完時整個重新載入", "a", "a", "乙", true, 0},
		{"標題沒變、輸入框換了", "a", "b", "甲", false, 1},
		{"標題沒變、讀不到輸入框", "a", "", "甲", false, 1},
	} {
		g := newGPTLive(t)
		g.show(2, gptBoxed(7, "前", "甲", x.run))
		g.show(6, gptBoxed(7, "前停", "甲", x.run))
		if x.reload {
			g.show(1, func() gptWin { return gptWin{h: 7, front: true} })
		}
		g.show(12, gptBoxed(7, "前", x.view, x.box))
		if g.n != x.n {
			t.Errorf("%s：完成 %d 次（要 %d）", x.name, g.n, x.n)
		}
	}
}

// 切走那一刻標題剛好讀不到；標題只改了大小寫
func TestGPTBoxOddTitles(t *testing.T) {
	g := newGPTLive(t)
	g.show(2, gptBoxed(7, "前", "甲", "a"))
	g.show(6, gptBoxed(7, "前停", "甲", "a"))
	g.show(1, gptBoxed(7, "前", "", "a"))
	g.show(5, gptBoxed(7, "前", "乙", "b"))
	if g.n != 0 {
		t.Errorf("切走了：完成 %d 次（要 0）", g.n)
	}
	g = newGPTLive(t)
	g.show(2, gptBoxed(7, "前", "Demo", "a"))
	g.show(6, gptBoxed(7, "前停", "Demo", "a"))
	g.show(5, gptBoxed(7, "前", "demo", "a"))
	g.want("只改大小寫", 1, "app:chatgpt=done*")
}

// 兩個視窗：不在前景的那個寫完時改了標題
func TestGPTRenamedInOtherWindow(t *testing.T) {
	for _, front := range []bool{true, false} {
		g := newGPTLive(t)
		a, b := "停", "前"
		if front {
			a, b = "前停", ""
		}
		g.show(3, gptBoxed(7, strings.TrimSuffix(a, "停"), "ChatGPT", "空白"), gptBoxed(8, b, "乙", "b"))
		g.show(12, gptBoxed(7, a, "甲", "a"), gptBoxed(8, b, "乙", "b"))
		g.show(1, gptBoxed(7, strings.TrimSuffix(a, "停"), "甲", "a"), gptBoxed(8, b, "乙", "b"))
		g.show(4, gptBoxed(7, strings.TrimSuffix(a, "停"), "改了", "a"), gptBoxed(8, b, "乙", "b"))
		if g.n != 1 {
			t.Errorf("前景 %v：完成 %d 次（要 1）", front, g.n)
		}
	}
}

// 兩個視窗不同步：「處理中」「未讀」、停止鈕只出現在送出的那個視窗（2026-12-29 實測）
func TestGPTWindowsNotSynced(t *testing.T) {
	idle := gptAt(7, "", "1|甲|看", "2|乙|", "3|丙|")
	t.Run("在第二個視窗送出、切走、寫完、回第一個視窗看", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(2, idle, gptAt(8, "前", "31|甲|看", "32|乙|", "33|丙|"))
		g.show(12, idle, gptAt(8, "前停", "31|甲|看跑", "32|乙|", "33|丙|"))
		g.want("在跑", 0, "app:chatgpt=working*")
		g.show(12, idle, gptAt(8, "前", "31|甲|跑", "32|乙|看", "33|丙|"))
		g.want("切走還在跑", 0, bg+"1=working")
		g.show(3, idle, gptAt(8, "前", "31|甲|未", "32|乙|看", "33|丙|"))
		g.want("寫完", 1, bg+"1=done")
		g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|", "3|丙|"), gptAt(8, "", "31|甲|未", "32|乙|看", "33|丙|"))
		g.want("在哪個視窗看都算看過", 1, "")
	})
	t.Run("兩個視窗各跑各的", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(2, idle, gptAt(8, "前", "31|甲|", "32|乙|看", "33|丙|"))
		g.show(3, gptAt(7, "停", "1|甲|看跑", "2|乙|", "3|丙|"), gptAt(8, "前停", "31|甲|", "32|乙|看跑", "33|丙|"))
		g.want("兩個都在跑", 0, bg+"1=working app:chatgpt=working*")
		g.show(3, gptAt(7, "停", "1|甲|看跑", "2|乙|", "3|丙|"), gptAt(8, "前", "31|甲|", "32|乙|看", "33|丙|"))
		g.want("第二個先寫完", 1, bg+"1=working app:chatgpt=done*")
		g.show(3, gptAt(7, "", "1|甲|看未", "2|乙|", "3|丙|"), gptAt(8, "前", "31|甲|", "32|乙|看", "33|丙|"))
		g.want("第一個也寫完", 2, bg+"1=done app:chatgpt=done*")
	})
	t.Run("送出的視窗看不到側邊欄：不知道寫完沒，不算完成", func(t *testing.T) {
		g := newGPTLive(t)
		b := gptAt(8, "前", "31|甲|", "32|乙|", "33|丙|看")
		g.show(12, gptAt(7, "", "1|甲|看", "2|乙|跑", "3|丙|"), b)
		g.show(5, gptClosed(7, "", "甲"), b)
		g.want("背景的", 0, "")
		g.show(1, gptAt(7, "", "1|甲|看", "2|乙|跑", "3|丙|"), b)
		g.want("又看到了", 0, bg+"2=working")
		g.show(5, gptClosed(7, "", "甲"), gptAt(8, "前", "31|甲|", "32|乙|看", "33|丙|"))
		g.want("在另一個視窗點開", 0, "")
	})
	t.Run("兩個視窗開著同一個沒列出來的對話", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(3, gptView(7, "前停", "丁", "1|甲|"), gptView(8, "", "丁", "31|甲|"))
		g.want("在跑", 0, "app:chatgpt=working*")
		g.show(5, gptView(7, "停", "丁", "1|甲|"), gptView(8, "前", "丁", "31|甲|"))
		g.want("換到另一個視窗", 0, "app:chatgpt=working*")
		g.show(3, gptView(7, "", "丁", "1|甲|"), gptView(8, "前", "丁", "31|甲|"))
		g.want("寫完", 1, "app:chatgpt=done*")
	})
	t.Run("收著側邊欄，跑到一半改名（Codex）", func(t *testing.T) {
		for _, other := range []func() gptWin{gptAt(8, "", "31|甲|看"), nil} { // nil = 第二個視窗關掉了
			g := newGPTLive(t)
			g.show(2, gptClosed(7, "前", "ChatGPT"), gptAt(8, "", "31|甲|看"))
			wins := func(status, view string) []func() gptWin {
				if other == nil {
					return []func() gptWin{gptClosed(7, status, view)}
				}
				return []func() gptWin{gptClosed(7, status, view), other}
			}
			g.event("task_started")
			g.show(15, wins("前停", "寫一篇範例")...)
			g.show(15, wins("前停", "範例標題")...)
			g.want("還是同一個", 0, "cx:00000001=working*")
			g.event("task_complete")
			g.show(3, wins("前", "範例標題")...)
			g.want("只算一次", 1, "cx:00000001=done*")
		}
	})
	t.Run("第二個視窗沒有側邊欄，在跑同名的另一個", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前", "1|甲|", "2|甲|", "3|丙|看"), gptClosed(8, "", "甲"))
		a := gptAt(7, "前", "1|甲|", "2|甲|跑", "3|丙|看")
		g.show(2, a, gptClosed(8, "", "甲"))
		g.show(3, a, gptClosed(8, "停", "甲"))
		g.want("兩個都在跑", 0, bg+"1=working "+bg+"2=working")
		g.show(3, a, gptClosed(8, "", "甲"))
		g.want("第一個寫完", 1, bg+"1=done "+bg+"2=working")
	})
	t.Run("第一個視窗收起側邊欄之後才開第二個", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|", "2|甲|跑", "3|丙|看"))
		g.show(3, gptAt(7, "前", "1|甲|", "2|甲|未", "3|丙|看"))
		g.show(3, gptClosed(7, "前", "丙"))
		g.show(12, gptClosed(7, "", "丙"), gptAt(8, "前", "31|甲|", "32|甲|看", "33|丙|"))
		g.want("同名的有兩個，分不出看的是哪個就不熄", 1, bg+"2=done")
	})
	t.Run("第二個視窗只列出同名的其中一個：分不出來就不熄", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|跑", "2|甲|跑", "3|丙|看"))
		a := gptAt(7, "", "1|甲|未", "2|甲|未", "3|丙|看")
		g.show(3, a)
		g.show(12, a, gptAt(8, "前", "31|甲|看", "33|丙|"))
		g.want("都還亮著", 2, bg+"1=done "+bg+"2=done")
	})
	t.Run("正在看的先不見，才開第二個視窗（Codex）", func(t *testing.T) {
		g := newGPTLive(t)
		g.event("task_started")
		g.show(12, gptAt(7, "前停", "1|甲|", "2|乙|看跑"))
		a := gptView(7, "前停", "乙", "1|甲|")
		g.show(3, a)
		g.show(5, a, gptAt(8, "", "31|甲|看", "32|乙|"))
		g.want("還是同一個", 0, "cx:00000001=working*")
	})
	t.Run("改名後又開一個視窗", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(1, gptAt(7, "", "1|甲|看", "2|寫一篇範例|"), gptAt(8, "前", "31|甲|看", "32|寫一篇範例|"))
		b := gptAt(8, "", "31|甲|看", "32|範例標題|跑")
		g.show(12, gptAt(7, "前", "1|甲|看", "2|寫一篇範例|"), b)
		g.show(3, gptAt(7, "", "1|甲|看", "2|寫一篇範例|"), b, gptAt(9, "前", "61|甲|", "62|範例標題|看"))
		g.want("看著它跑", 0, "app:chatgpt=working*")
	})
	t.Run("正在看的視窗讀不到，別的視窗照常", func(t *testing.T) {
		g := newGPTLive(t)
		a := gptAt(7, "", "1|甲|看", "2|乙|跑")
		g.show(3, a, gptAt(8, "前", "31|甲|看", "32|乙|"))
		g.show(5, a, func() gptWin { return gptWin{h: 8, front: true} })
		g.want("乙還在跑", 0, bg+"2=working")
	})
}

// 側邊欄剛好一次讀不到時點開在跑的那個，馬上寫完：只算一次
func TestGPTOpenWhileUnreadable(t *testing.T) {
	g := newGPTLive(t)
	g.show(12, gptAt(7, "前", "1|甲|看", "2|乙|跑"))
	g.show(1, gptClosed(7, "前停", "乙"), func() gptWin { return gptWin{h: 9} }) // 另外有一個沒有內容的小視窗
	if c := g.scan.s.items[gptAppKey].Conv; c != "" {
		t.Errorf("只有一個視窗、看不到側邊欄：用標題認（codex.go），不是 %q", c)
	}
	g.show(5, gptAt(7, "前", "1|甲|", "2|乙|看"))
	g.want("只算一次", 1, "app:chatgpt=done*")
}

// 在第二個視窗送出，跑到一半把那個視窗關掉：別的視窗不知道它在跑，不知道寫完沒就熄燈、不算完成；之後再問照常
func TestGPTSenderWindowClosed(t *testing.T) {
	for _, rows := range [][]string{{"1|甲|", "2|乙|看"}, {"1|甲|看", "2|乙|"}} {
		g := newGPTLive(t)
		g.show(3, gptAt(7, "", rows...), gptAt(8, "前停", "1|甲|看跑", "2|乙|"))
		g.want("在第二個視窗送出", 0, "app:chatgpt=working*")
		g.show(5, gptAt(7, "前", rows...))
		g.want("關掉第二個視窗", 0, "")
		g.show(3, gptAt(7, "前停", "1|甲|看跑", "2|乙|"))
		g.want("在主視窗再問", 0, "app:chatgpt=working*")
		g.show(3, gptAt(7, "前", "1|甲|看", "2|乙|"))
		g.want("寫完", 1, "app:chatgpt=done*")
	}
}

// 側邊欄收起來的期間在背景寫完（或失敗），打開側邊欄馬上點進去：還沒算過，要亮、要算
func TestGPTOpenRightAfterExpand(t *testing.T) {
	for mark, light := range map[string]string{"未": "done", "敗": "error", "未敗": "error"} {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|跑", "2|乙|看"))
		g.show(4, gptClosed(7, "前", "乙"))
		g.show(4, gptAt(7, "前", "1|甲|看"+mark, "2|乙|"))
		g.want("展開就點進去："+mark, 1, bg+"1="+light+"*")

		// 收起來的期間看著寫完的是另一個對話，不是它
		g = newGPTLive(t)
		g.show(12, gptAt(7, "前", "1|甲|跑", "2|乙|看"))
		g.show(4, gptClosed(7, "前停", "丙"))
		g.show(4, gptClosed(7, "前", "丙"))
		g.want("丙寫完", 1, "app:chatgpt=done*")
		g.show(4, gptAt(7, "前", "1|甲|看"+mark, "2|乙|", "3|丙|"))
		if g.n != 2 || !strings.Contains(g.s.Lights(), bg+"1="+light) {
			t.Errorf("看著丙寫完、再點開甲（%s）：完成 %d 次（要 2）、燈 %q", mark, g.n, g.s.Lights())
		}
	}
}

// 之前也這樣看著它寫完過一次：那是上一輪，這一輪在背景寫完還是要算
func TestGPTOpenAfterExpandAgain(t *testing.T) {
	g := newGPTLive(t)
	g.show(5, gptClosed(7, "前停", "甲"))
	g.show(20, gptClosed(7, "前", "甲"))
	g.want("第一輪", 1, "")
	g.show(12, gptAt(7, "前", "1|甲|跑", "2|乙|看"))
	g.show(4, gptClosed(7, "前", "乙"))
	g.show(4, gptAt(7, "前", "1|甲|看未", "2|乙|"))
	g.want("第二輪", 2, bg+"1=done*")
}

// 收起來的期間看著寫完的是同名的另一個對話：編號不一樣，不是它
func TestGPTOpenAfterExpandSameTitle(t *testing.T) {
	g := newGPTLive(t)
	g.show(12, gptAt(7, "前停", "1|甲|跑", "2|甲|看跑"))
	g.show(3, gptClosed(7, "前停", "甲"))
	g.show(4, gptClosed(7, "前", "甲"))
	g.want("看著第二個寫完", 1, "app:chatgpt=done*")
	g.show(4, gptAt(7, "前", "1|甲|看敗", "2|甲|"))
	if g.n != 2 || !strings.Contains(g.s.Lights(), bg+"1=error") {
		t.Errorf("點開第一個：完成 %d 次（要 2）、燈 %q", g.n, g.s.Lights())
	}
}

// 只有送出的那個視窗知道失敗：在別的視窗看其他對話，也要亮紅燈
func TestGPTFailedInOtherWindow(t *testing.T) {
	g := newGPTLive(t)
	a := gptAt(7, "前", "1|甲|", "2|乙|看")
	g.show(4, a, gptAt(8, "", "31|甲|跑", "32|乙|看"))
	g.show(4, a, gptAt(8, "", "31|甲|未敗", "32|乙|看"))
	g.want("另一個視窗的失敗", 1, bg+"1=error")
}
