package main

import (
	"strings"
	"testing"
	"time"
)

// 1.19.16 留下的 5 種少見情況（外部審查找到、2026-12-30 在真的 App 上量過相關行為，1.19.17 修）

// 1. 送出一個，幾秒後（已經換過編號）又送出另一個新對話：兩個各算各的
func TestGPTNextSentWhileFirstRuns(t *testing.T) {
	for _, mode := range []string{"聊天", "Codex", "定時"} {
		g := newGPTLive(t)
		first, n := bg+"4=done", 1
		switch mode {
		case "Codex":
			g.event("task_started")
			first = "cx:00000001=done"
		case "定時": // 定時的那一輪不亮、不算，但你自己送出的乙要照常
			g.started("automation_heartbeat_scheduled")
			first, n = "", 0
		}
		g.show(1, gptAt(7, "前停", "1|甲|看跑"))
		g.show(3, gptAt(7, "前停", "4|甲|看跑"))
		g.show(1, gptAt(7, "前停", "2|乙|看跑", "4|甲|跑"))
		g.show(3, gptAt(7, "前停", "3|乙|看跑", "4|甲|跑"))
		if mode != "聊天" {
			g.event("task_complete")
		}
		g.show(4, gptAt(7, "前停", "3|乙|看跑", "4|甲|未"))
		if l := g.s.Lights(); g.n != n || !strings.Contains(l, first) || !strings.Contains(l, "app:chatgpt=working*") || len(strings.Fields(l)) != n+1 {
			t.Errorf("%s：甲寫完、乙在跑：完成 %d 次（要 %d）、燈 %q", mode, g.n, n, l)
		}
		g.show(4, gptAt(7, "前", "3|乙|看", "4|甲|未"))
		if g.n != n+1 || !strings.Contains(g.s.Lights(), "app:chatgpt=done*") {
			t.Errorf("%s：乙也寫完：完成 %d 次（要 %d）、燈 %q", mode, g.n, n+1, g.s.Lights())
		}
	}
	// 好幾秒沒掃描到，換編號又改了標題，還露出一個同名、早就未讀的舊對話：不能把舊的當成它寫完了
	g := newGPTLive(t)
	g.show(1, gptAt(7, "前停", "1|甲|看跑"))
	g.step(3 * time.Second)
	g.show(5, gptAt(7, "前停", "2|甲改|看跑", "3|甲|未"))
	g.want("還在跑", 0, "app:chatgpt=working*")
	g.show(4, gptAt(7, "前", "2|甲改|看", "3|甲|未"))
	g.want("寫完一次", 1, "app:chatgpt=done*")
}

// 2. 剛送出的從側邊欄消失，同時看著另一個同名、待命的：是切走，不是換編號又寫完（換編號後最快也要再 3 秒多才寫完）
func TestGPTSwitchToSameTitleIdle(t *testing.T) {
	for _, mark := range []string{"", "敗"} { // 那一個以前失敗過也一樣
		g := newGPTLive(t)
		b := "2|甲|看" + mark
		g.show(1, gptAt(7, "前停", "1|甲|看跑", "3|丙|"))
		g.show(3, gptAt(7, "前", b, "3|丙|"))
		g.want("第一個不知道寫完沒", 0, "")
		g.show(3, gptAt(7, "前", b, "1|甲|跑", "3|丙|"))
		g.want("還在跑", 0, bg+"1=working")
		g.show(3, gptAt(7, "前", b, "1|甲|未", "3|丙|"))
		g.want("寫完", 1, bg+"1=done")
	}
	for _, mark := range []string{"", "未", "敗"} { // 好幾秒沒掃描到：就是它，寫完了
		g := newGPTLive(t)
		g.show(1, gptAt(7, "前停", "1|甲|看跑", "3|丙|"))
		g.step(4 * time.Second)
		g.show(3, gptAt(7, "前", "2|甲|看"+mark, "3|丙|"))
		g.want("換編號又寫完："+mark, 1, "app:chatgpt=done*")
	}
	// 收起它那一組好幾秒，期間換了編號又寫完：別的列一直看得到，也是「好幾秒沒看到它」
	g := newGPTLive(t)
	g.show(1, gptAt(7, "前停", "1|甲|看跑", "3|丙|"))
	g.show(5, gptView(7, "前停", "甲", "3|丙|"))
	g.show(4, gptAt(7, "前", "2|甲|看", "3|丙|"))
	g.want("收起來的期間寫完", 1, "app:chatgpt=done*")
}

// 3. 第二個視窗收著側邊欄、一直看著沒列出來的對話，停止鈕消失：寫完了
func TestGPTOtherWindowUnlisted(t *testing.T) {
	a := gptAt(7, "前", "1|乙|看")
	for _, after := range []string{"甲", "甲改"} { // 寫完時常跟著改標題；不在前景的視窗不會是你切走
		g := newGPTLive(t)
		g.show(12, a, gptClosed(8, "停", "甲"))
		g.want("在跑", 0, bg+"8|甲=working")
		g.show(4, a, gptClosed(8, "", after))
		g.want("寫完："+after, 1, bg+"8|甲=done")
		g.show(1, gptAt(7, "", "1|乙|看"), gptClosed(8, "前", after))
		g.want("去看了", 1, bg+"8|甲=done*")
		g.show(12, gptAt(7, "", "1|乙|看"), gptClosed(8, "前", after))
		g.want("看過就熄", 1, "")
	}
	t.Run("前景的切走：不知道寫完沒", func(t *testing.T) {
		g := newGPTLive(t)
		b := gptAt(7, "", "1|乙|看")
		g.show(12, b, gptClosed(8, "前停", "甲"))
		g.show(4, b, gptClosed(8, "前", "丁"))
		g.want("切到丁", 0, "")
	})
	t.Run("送出後換到另一個視窗", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(12, gptAt(7, "", "1|乙|看"), gptClosed(8, "前停", "甲"))
		g.show(4, a, gptClosed(8, "停", "甲"))
		g.want("在背景跑", 0, bg+"8|甲=working")
		g.show(4, a, gptClosed(8, "", "甲"))
		g.want("寫完", 1, bg+"8|甲=done")
	})
	t.Run("兩邊都收著，切走又馬上切回來", func(t *testing.T) {
		g := newGPTLive(t)
		b := gptClosed(7, "", "乙")
		g.show(1, gptAt(7, "", "1|乙|看", "2|甲|"), gptAt(8, "前", "31|乙|", "32|甲|看"))
		g.show(12, gptAt(7, "", "1|乙|看", "2|甲|"), gptAt(8, "前停", "31|乙|", "32|甲|看跑"))
		g.show(4, b, gptClosed(8, "前停", "甲"))
		g.show(1, b, gptClosed(8, "前", "丙"))
		g.show(4, b, gptClosed(8, "前停", "甲"))
		g.want("還是同一個", 0, "app:chatgpt=working*")
		g.show(4, b, gptClosed(8, "前", "甲"))
		g.show(3, gptAt(7, "", "1|乙|看", "2|甲|"), gptAt(8, "前", "31|乙|看", "32|甲|未"))
		if g.n != 1 {
			t.Errorf("只算一次：完成 %d 次", g.n)
		}
	})
	t.Run("收著側邊欄跑到一半改名，切走再切回來", func(t *testing.T) {
		g := newGPTLive(t)
		b := gptAt(7, "", "1|乙|看", "2|甲|") // 別的視窗寫完才知道新標題
		g.show(1, b, gptClosed(8, "前", "甲"))
		g.show(12, b, gptClosed(8, "前停", "甲"))
		g.show(3, b, gptClosed(8, "前停", "甲改"))
		g.show(1, b, gptClosed(8, "前", "乙")) // 只切走一下，背景那一項還沒熄
		g.show(1, b, gptClosed(8, "前停", "甲改"))
		g.want("還是同一個", 0, "app:chatgpt=working*")
		b = gptAt(7, "", "2|甲改|", "1|乙|看")
		g.show(3, b, gptClosed(8, "前", "甲改"))
		g.show(3, b, gptAt(8, "前", "32|甲改|未", "31|乙|看"))
		if g.n != 1 {
			t.Errorf("只算一次：完成 %d 次", g.n)
		}
	})
}

// 4. 兩個視窗看同一個對話，只有送出的那個視窗知道失敗：看著另一個視窗也要亮紅燈
func TestGPTFailedWhileWatchingOther(t *testing.T) {
	g := newGPTLive(t)
	b := gptAt(8, "前", "31|甲|看")
	g.show(4, gptAt(7, "", "1|甲|跑", "2|乙|看"), b)
	g.want("在跑", 0, "app:chatgpt=working*")
	g.show(4, gptAt(7, "", "1|甲|未敗", "2|乙|看"), b)
	g.want("失敗", 1, "app:chatgpt=error*")
	// 再問一次，這次成功
	g.show(4, gptAt(7, "", "1|甲|跑", "2|乙|看"), b)
	g.show(4, gptAt(7, "", "1|甲|未", "2|乙|看"), b)
	g.want("再問一次", 2, "app:chatgpt=done*")
	// 跑的時候就一直有的失敗標記是上一輪留下的
	g.show(4, gptAt(7, "", "1|甲|跑敗", "2|乙|看"), b)
	g.show(4, gptAt(7, "", "1|甲|未敗", "2|乙|看"), b)
	g.want("舊的標記", 3, "app:chatgpt=done*")
	// 看著送出的那個視窗跑（有上一輪的標記），寫完的同時換到另一個視窗
	g = newGPTLive(t)
	g.show(6, gptAt(7, "前停", "1|甲|看跑敗"), gptAt(8, "", "31|甲|看"))
	g.show(4, gptAt(7, "", "1|甲|看敗"), b)
	g.want("換視窗，舊的標記", 1, "app:chatgpt=done*")
	// 就是在正在看的視窗送出的：照舊看「再試一次」有沒有變多，不看列上的標記
	g = newGPTLive(t)
	g.show(4, gptAt(7, "前停", "1|甲|看跑"))
	g.show(4, gptAt(7, "前", "1|甲|看敗"))
	g.want("只有一個視窗", 1, "app:chatgpt=done*")
}

// 5. 兩個視窗同時各送一個同名的新對話：是兩個對話。新對話在別的視窗寫完才看得到那一列
func TestGPTSameTitleInBothWindows(t *testing.T) {
	two := func(g *gptLive, what string) {
		t.Helper()
		if l := g.s.Lights(); g.n != 0 || strings.Count(l, "working") != 2 {
			t.Errorf("%s：完成 %d 次、燈 %q（要兩個在跑）", what, g.n, l)
		}
	}
	for first := range 3 { // 同一秒送出、第一個視窗先送出、第二個先送出
		g := newGPTLive(t)
		a, b := gptView(7, "", "ChatGPT", "9|丙|"), gptView(8, "前", "ChatGPT", "39|丙|")
		g.show(6, a, b)
		if first == 1 {
			g.show(1, gptAt(7, "停", "1|甲|看跑", "9|丙|"), b)
		} else if first == 2 {
			g.show(1, a, gptAt(8, "前停", "32|甲|看跑", "39|丙|"))
		}
		g.show(1, gptAt(7, "停", "1|甲|看跑", "9|丙|"), gptAt(8, "前停", "32|甲|看跑", "39|丙|"))
		g.show(3, gptAt(7, "停", "2|甲|看跑", "9|丙|"), gptAt(8, "前停", "33|甲|看跑", "39|丙|")) // 換編號
		two(g, "都在跑")
		g.show(2, gptAt(7, "", "2|甲|看未", "9|丙|"), gptAt(8, "前停", "33|甲|看跑", "39|丙|"))
		g.show(3, gptAt(7, "", "2|甲|看未", "9|丙|"), gptAt(8, "前停", "33|甲|看跑", "34|甲|", "39|丙|"))
		g.want("第一個寫完", 1, g.s.Lights())
		g.show(4, gptAt(7, "", "3|甲|", "2|甲|看未", "9|丙|"), gptAt(8, "前", "33|甲|看", "34|甲|", "39|丙|"))
		if l := g.s.Lights(); g.n != 2 || strings.Count(l, "done") != 2 {
			t.Errorf("第二個也寫完：完成 %d 次（要 2）、燈 %q", g.n, l)
		}
	}
	t.Run("第二個視窗收著側邊欄", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(6, gptAt(7, "前", "9|丙|看"), gptClosed(8, "", "ChatGPT"))
		g.show(4, gptAt(7, "前停", "1|甲|看跑", "9|丙|"), gptClosed(8, "停", "甲"))
		two(g, "都在跑")
		g.show(4, gptAt(7, "前", "1|甲|看", "9|丙|"), gptClosed(8, "停", "甲"))
		g.want("第一個寫完", 1, bg+"8|甲=working app:chatgpt=done*")
		g.show(4, gptAt(7, "前", "1|甲|看", "9|丙|"), gptClosed(8, "", "甲"))
		if g.n != 2 {
			t.Errorf("都寫完：完成 %d 次（要 2）", g.n)
		}
	})
	// AIMonitor 剛啟動時兩邊就都在跑：也可能是同一個對話開在兩個視窗，分不出來，當成一個（寧可少算，不要一個對話亮兩個燈）
	g := newGPTLive(t)
	g.show(4, gptAt(7, "前停", "1|甲|看跑", "2|甲|"), gptAt(8, "停", "31|甲|看跑", "32|甲|"))
	g.want("一開始就都在跑", 0, "app:chatgpt=working*")
}

// 6. 跑到一半「在新視窗中開啟」（真的 App 錄到的先後，2026-12-30）：新視窗也看得到在跑，標題先是空白、你打的那句話、
// 最後才是自動標題；原本就開著的另一個視窗顯示「新對話」，寫完才有標題，還慢一兩秒。只能亮一個燈、算一次
func TestGPTOpenRunningInNewWindow(t *testing.T) {
	g := newGPTLive(t)
	b := gptAt(8, "", "31|丙|看", "32|丁|")
	g.show(6, gptAt(7, "前", "1|丙|看", "2|丁|"), b)
	g.show(1, gptAt(7, "前停", "3|寫甲的歷史|看跑", "1|丙|", "2|丁|"), b)
	g.show(3, gptAt(7, "前停", "4|寫甲的歷史|看跑", "1|丙|", "2|丁|"), b)
	g.show(9, gptAt(7, "前停", "4|甲的歷史|看跑", "1|丙|", "2|丁|"), b)
	one := func(what string) {
		t.Helper()
		if l := g.s.Lights(); g.n != 0 || strings.Count(l, "working") != 1 {
			t.Errorf("%s：完成 %d 次、燈 %q（要一個在跑）", what, g.n, l)
		}
	}
	a := gptAt(7, "停", "4|甲的歷史|看跑", "1|丙|", "2|丁|")
	g.show(1, a, b, gptView(9, "前", "ChatGPT", "51|New chat|", "52|丁|"))
	one("剛開")
	g.show(1, a, b, gptView(9, "前停", "寫甲的歷史", "53|丙|"))
	one("標題還沒好")
	g.show(4, a, b, gptAt(9, "前停", "54|寫甲的歷史|看跑", "53|丙|", "55|丁|")) // 通常一兩秒，網路慢時更久
	one("標題是你打的那句話")
	c := gptAt(9, "前停", "54|甲的歷史|看跑", "53|丙|", "55|丁|")
	g.show(3, a, b, c)
	one("有標題了")
	b = gptAt(8, "", "33|新對話|跑", "31|丙|看", "32|丁|")
	g.show(6, a, b, c)
	one("另一個視窗也看得到")
	g.want("看著它跑", 0, "app:chatgpt=working*")
	a, c = gptAt(7, "", "4|甲的歷史|看未", "1|丙|", "2|丁|"), gptAt(9, "前", "54|甲的歷史|看", "53|丙|", "55|丁|")
	g.show(2, a, b, c)
	g.show(4, a, gptAt(8, "", "33|甲的歷史|", "31|丙|看", "32|丁|"), c)
	g.want("寫完一次", 1, "app:chatgpt=done*")
	g.show(12, a, gptAt(8, "", "33|甲的歷史|", "31|丙|看", "32|丁|"), c)
	g.want("看過就熄", 1, "")
}

// 只有一個視窗時，叫「新對話」的對話照常（例如只傳圖片）
func TestGPTNamedNewChat(t *testing.T) {
	g := newGPTLive(t)
	g.show(3, gptAt(7, "前停", "1|新對話|看跑", "2|乙|"))
	g.show(3, gptAt(7, "前", "1|新對話|跑", "2|乙|看"))
	g.want("在背景跑", 0, bg+"1=working")
	g.show(4, gptAt(7, "前", "1|新對話|未", "2|乙|看"))
	g.want("寫完", 1, bg+"1=done")
	g = newGPTLive(t)
	g.show(3, gptAt(7, "前", "1|新對話|跑", "2|乙|看"))
	g.want("一開始就在背景跑", 0, bg+"1=working")
}

// 剛開的視窗只有在別的視窗正在跑、標題又還沒載入好時才先不看（1.19.17）
func TestGPTNewWindow(t *testing.T) {
	t.Run("新視窗在等你核准", func(t *testing.T) {
		g := newGPTLive(t)
		a := gptAt(7, "", "1|甲|看")
		g.show(4, a)
		g.show(2, a, gptAt(8, "前", "31|甲|", "32|乙|看核"))
		g.want("馬上亮黃燈", 0, "app:chatgpt=review*")
	})
	t.Run("看著新視窗時，舊視窗的寫完", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(5, gptAt(7, "前停", "1|甲|看跑", "2|乙|"))
		b := gptAt(8, "前", "31|甲|", "32|乙|看")
		g.show(3, gptAt(7, "停", "1|甲|看跑", "2|乙|"), b)
		g.want("甲在背景跑", 0, bg+"1=working")
		g.show(20, gptAt(7, "", "1|甲|看未", "2|乙|"), b)
		g.want("還沒看，燈留著", 1, bg+"1=done")
	})
	t.Run("還沒載入完，舊視窗的就寫完", func(t *testing.T) {
		g := newGPTLive(t)
		g.show(5, gptAt(7, "前停", "1|甲|看跑", "2|乙|"))
		g.show(2, gptAt(7, "停", "1|甲|看跑", "2|乙|"), gptView(8, "前", "ChatGPT"))
		g.show(1, gptAt(7, "", "1|甲|看未", "2|乙|"), gptView(8, "前", "ChatGPT"))
		g.show(20, gptAt(7, "", "1|甲|看未", "2|乙|"), gptAt(8, "前", "31|甲|", "32|乙|看"))
		g.want("還沒看，燈留著", 1, bg+"1=done")
	})
	t.Run("新視窗標題還沒好，兩邊都在等你核准", func(t *testing.T) {
		g := newGPTLive(t)
		a := gptAt(7, "", "1|甲|看核")
		g.show(5, a)
		g.show(3, a, gptAt(8, "前", "31|你打的那句話|看核"))
		g.want("一個黃燈", 0, bg+"1=review")
		g.show(3, a, gptAt(8, "前", "31|甲|看核"))
		g.want("就是甲", 0, "app:chatgpt=review*")
	})
	t.Run("新視窗標題還沒好，舊視窗先知道寫完", func(t *testing.T) { // 別的視窗慢 1.1～2.3 秒才知道
		g := newGPTLive(t)
		g.show(12, gptAt(7, "停", "1|甲|看跑"))
		b := gptAt(8, "前停", "31|你打的那句話|看跑")
		g.show(2, gptAt(7, "停", "1|甲|看跑"), b)
		g.show(2, gptAt(7, "", "1|甲|看未"), b)
		g.show(3, gptAt(7, "", "1|甲|看未"), gptAt(8, "前", "31|甲|看"))
		g.want("只算一次", 1, bg+"1=done*")
	})
	t.Run("舊視窗讀不到", func(t *testing.T) {
		g := newGPTLive(t)
		a := func() gptWin { return gptWin{h: 7} }
		g.show(4, a)
		g.show(6, a, gptAt(8, "前停", "32|乙|看跑"))
		g.want("馬上亮", 0, "app:chatgpt=working*")
		g.show(4, a, gptAt(8, "前", "32|乙|看"))
		g.want("寫完", 1, "app:chatgpt=done*")
	})
	t.Run("關掉再開，Windows 給了同一個代號", func(t *testing.T) {
		g := newGPTLive(t)
		a := gptAt(7, "停", "1|甲|看跑")
		g.show(12, a, gptAt(8, "前", "31|丙|看"))
		g.show(4, a)
		g.show(4, a, gptAt(8, "前停", "52|你打的那句話|看跑"))
		g.want("標題還沒好", 0, bg+"1=working")
		g.show(4, a, gptAt(8, "前停", "52|甲|看跑"))
		g.want("就是甲", 0, "app:chatgpt=working*")
	})
	t.Run("三個視窗，背景的一個讀不到", func(t *testing.T) {
		g := newGPTLive(t)
		a, b := gptAt(7, "前", "1|乙|看"), gptAt(9, "", "51|乙|看")
		g.show(12, a, b, gptClosed(8, "停", "甲"))
		g.show(4, a, b, func() gptWin { return gptWin{h: 8} })
		g.want("不知道寫完沒", 0, "")
		g.show(4, a, b, gptClosed(8, "停", "甲"))
		g.want("還在跑", 0, bg+"8|甲=working")
		g.show(4, a, b, gptClosed(8, "", "甲"))
		g.want("寫完", 1, bg+"8|甲=done")
	})
}

// 關掉的視窗、寫完的對話，記著的要清掉
func TestGPTForget(t *testing.T) {
	g := newGPTLive(t)
	s := g.scan.s
	for h := uintptr(10); h < 30; h++ {
		g.show(1, gptAt(h, "前停", "1|甲|看跑"))
		g.show(5, gptAt(h, "前停", "2|甲|看跑"))
		g.show(12, gptAt(h, "前", "2|甲|看"))
	}
	if len(s.gptIDs) != 1 || len(s.gptViews) != 1 || len(s.gptSince) != 1 || len(s.gptRunIn) != 0 {
		t.Errorf("只留開著的那個視窗：%d %d %d %d", len(s.gptIDs), len(s.gptViews), len(s.gptSince), len(s.gptRunIn))
	}
	if s.gptForget(nil); len(s.gptIDs)+len(s.gptViews)+len(s.gptSince)+len(s.gptRunIn)+len(s.gptRows)+len(s.bgGPT) != 0 {
		t.Error("App 關掉就全部清掉")
	}
}
