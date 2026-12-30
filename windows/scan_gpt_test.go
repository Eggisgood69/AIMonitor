package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 照 ChatGPT App 側邊欄的樣子（2026-12-29 版）做出畫面上的元素。
// 每一列寫成「編號 標題 狀態」，狀態是這些字的組合：看（正在看）、跑（處理中）、核（待核准）、未（未讀）、敗（任務失敗）
func gptScreen(rows ...string) []uiNode {
	doc, home := "ChatGPT", true
	var side []uiNode
	for _, x := range rows {
		f := strings.Split(x, "|")
		id, title, st := f[0], f[1], f[2]
		has := func(mark string) bool { return strings.Contains(st, mark) }
		name := title
		if has("未") {
			name = "未讀" + name
		}
		if has("核") {
			name += "待核准"
		}
		if has("看") {
			doc, home = title, false
		}
		side = append(side, uiNode{typ: uiListItem, name: name, id: "42.7." + id}, uiNode{typ: uiButton, name: title, cur: has("看")})
		if has("跑") {
			side = append(side, uiNode{typ: uiStatusBar, name: "處理中"})
		}
		if has("敗") {
			side = append(side, uiNode{typ: uiImage, name: "任務失敗"})
		}
		side = append(side, uiNode{typ: uiButton, name: "釘選對話"}, uiNode{typ: uiButton, name: "封存對話"})
	}
	out := []uiNode{{typ: uiDocument, name: doc}, {typ: uiButton, name: "新對話"}, {typ: uiButton, cur: home}}
	return append(out, side...)
}

func (r *scanRig) gpt(ms int64, stop, focused bool, rows ...string) {
	nodes := gptScreen(rows...)
	if stop {
		nodes = append(nodes, uiNode{typ: uiButton, name: "停止"})
	}
	r.gptWins(ms, focused, newGPTWin(1, true, nodes))
}

func (r *scanRig) gptWins(ms int64, focused bool, wins ...gptWin) {
	r.now += ms
	r.s.gptScan(wins, focused, false, r.now)
	r.s.sweep(r.now)
}

const gptA, gptB = gptBgKey + "1", gptBgKey + "2"

func TestGPTRowState(t *testing.T) {
	for _, x := range []struct {
		row, title       string
		ok, unread, wait bool
	}{
		{"範例對話", "範例對話", true, false, false},
		{"未讀範例對話", "範例對話", true, true, false},
		{"範例對話待核准", "範例對話", true, false, true},
		{"未讀範例對話待核准", "範例對話", true, true, true},
		{"Demo Chat待核准", "demo chat", true, false, true},
		{"Unread\u00a0Demo chat", "Demo chat", true, true, false},
		{"Unread Demo chat awaiting approval", "Demo chat", true, true, true},
		{"未讀訊息整理", "未讀訊息整理", true, false, false}, // 標題自己就用「未讀」開頭
		{"未讀訊息整理待核准", "未讀訊息整理", true, false, true},
		{"未讀未讀訊息整理", "未讀訊息整理", true, true, false},
		{"等待核准", "等待核准", true, false, false},
		{"範例專案範例對話另一個對話", "範例專案", false, false, false}, // 專案那一列
		{"範例對話", "釘選對話", false, false, false},
		{"範例對話", "", false, false, false},
	} {
		if ok, unread, wait := gptRowState(x.row, x.title); ok != x.ok || unread != x.unread || wait != x.wait {
			t.Errorf("%q / %q = %v %v %v", x.row, x.title, ok, unread, wait)
		}
	}
}

func TestGPTRead(t *testing.T) {
	view, rows := gptRead(gptScreen("1|甲|跑", "2|乙|看", "3|丙|未敗", "4|丁|核"))
	want := []gptRow{{id: "42.7.1", title: "甲", busy: true}, {id: "42.7.2", title: "乙", cur: true},
		{id: "42.7.3", title: "丙", unread: true, failed: true}, {id: "42.7.4", title: "丁", wait: true}}
	if view != "乙" || !reflect.DeepEqual(rows, want) {
		t.Errorf("%q %+v", view, rows)
	}
	// 專案那一列（名稱是底下對話接起來）不算對話，底下的照算；最後一列之後的對話內容不能算到它頭上
	nodes := []uiNode{{typ: uiListItem, name: "範例專案甲", id: "9"}, {typ: uiButton, name: "範例專案"}}
	nodes = append(nodes, gptScreen("1|甲|")...)
	nodes = append(nodes, uiNode{typ: uiButton, name: "複製"}, uiNode{typ: uiStatusBar, name: "處理中"}, uiNode{typ: uiImage, name: "任務失敗"})
	if _, rows = gptRead(nodes); !reflect.DeepEqual(rows, []gptRow{{id: "42.7.1", title: "甲"}}) {
		t.Errorf("專案列、對話內容：%+v", rows)
	}
	// 完全沒有「正在看」的標記（App 改版）：用標題認，同名的就不認
	strip := func(nodes []uiNode, title string) []uiNode {
		for i := range nodes {
			nodes[i].cur = false
			if nodes[i].typ == uiDocument {
				nodes[i].name = title
			}
		}
		return nodes
	}
	if _, rows = gptRead(strip(gptScreen("1|甲|", "2|乙|"), "乙")); rows[0].cur || !rows[1].cur {
		t.Errorf("用標題認：%+v", rows)
	}
	if _, rows = gptRead(strip(gptScreen("1|甲|", "2|甲|"), "甲")); rows[0].cur || rows[1].cur {
		t.Errorf("同名的不猜：%+v", rows)
	}
}

func TestGPTBackground(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
	r.want("畫面上的不另外列", gptA, "沒有")
	r.want("畫面上的", gptAppKey, "跑")
	since := r.now
	r.gpt(1000, false, true, "1|甲|跑", "2|乙|看")
	r.want("切走", gptA, "跑")
	r.gpt(1000, false, true, "1|甲|核", "2|乙|看")
	r.want("待核准（處理中會消失）", gptA, "黃")
	r.gpt(3000, false, true, "1|甲|核", "2|乙|看")
	r.want("一直等", gptA, "黃")
	r.want("畫面上的那項不是完成，是你切走了", gptAppKey, "待")
	r.gpt(1000, false, true, "1|甲|跑", "2|乙|看")
	r.want("核准了", gptA, "跑")
	r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
	r.want("剛消失", gptA, "跑")
	r.gpt(1501, false, true, "1|甲|未", "2|乙|看")
	r.want("完成", gptA, "完")
	r.gpt(1000, false, true, "1|甲|看", "2|乙|")
	r.want("點開", gptA, "完")
	r.gpt(10001, false, true, "1|甲|看", "2|乙|")
	r.want("看過就移除", gptA, "沒有")
	r.want("沒有多算一次", gptAppKey, "待")

	r.gpt(1000, false, true, "1|甲|跑", "2|乙|看")
	bg := r.now
	r.gpt(5000, true, true, "1|甲|看跑", "2|乙|")
	r.want("點開還在跑的：交給 app:chatgpt", gptA, "沒有")
	r.want("點開還在跑的", gptAppKey, "跑")
	if got := r.s.items[gptAppKey].GenSince; got != bg || got == since {
		t.Errorf("開始時間是它自己的：%d（要 %d）", got, bg)
	}
}

// 標題一直變（你打的那句話 → 自動標題 → 寫完再改一次），認的是編號
func TestGPTRename(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, false, true, "1|寫一篇範例|跑", "2|乙|看")
	for _, title := range []string{"範例標題", "範例標題", "範例標題"} {
		r.gpt(1000, false, true, "1|"+title+"|跑", "2|乙|看")
		r.want("改名後還在跑", gptA, "跑")
	}
	// 舊的標題馬上被另一個新對話拿去用
	r.gpt(1000, false, true, "3|寫一篇範例|跑", "1|範例標題|跑", "2|乙|看")
	r.want("原本的", gptA, "跑")
	r.want("新的", gptBgKey+"3", "跑")
	for i := 0; i < 3; i++ {
		r.gpt(1000, false, true, "3|寫一篇範例|跑", "1|再改一次|未", "2|乙|看")
	}
	r.want("寫完同時改名", gptA, "完")
	r.want("另一個還在跑", gptBgKey+"3", "跑")
	if b := r.s.items[gptA].Buttons; len(b) != 1 || b[0] != "再改一次" {
		t.Errorf("顯示現在的標題：%q", b)
	}
	r.gpt(1000, false, true, "3|寫一篇範例|跑", "1|又改了|看", "2|乙|")
	r.want("點開", gptA, "完")
	r.gpt(10001, false, true, "3|寫一篇範例|跑", "1|又改了|看", "2|乙|")
	r.want("點開看過就熄", gptA, "沒有")
	// 一直看著，寫完的同時改名
	r = newScanRig(t)
	r.gpt(0, true, true, "1|寫一篇範例|看跑", "2|乙|")
	r.gpt(1000, false, true, "1|範例標題|看", "2|乙|")
	r.gpt(2000, false, true, "1|範例標題|看", "2|乙|")
	r.want("畫面上的", gptAppKey, "完")
}

// 側邊欄收起來、讀取失敗：不知道還在不在跑，不能當成寫完
func TestGPTSidebarGone(t *testing.T) {
	start := func(t *testing.T) *scanRig {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(1000, false, true)
		r.want("只有一次讀不到", gptA, "跑")
		for i := 0; i < 5; i++ {
			r.gpt(1000, false, true)
			if got := r.state(gptA); got == "完" {
				t.Fatal("看不到不是完成")
			}
		}
		r.want("不知道就不亮", gptA, "待")
		return r
	}
	t.Run("還在跑", func(t *testing.T) {
		r := start(t)
		r.gpt(1000, false, true, "1|甲|跑", "2|乙|看")
		r.want("又看到了", gptA, "跑")
	})
	t.Run("寫完了、還沒看", func(t *testing.T) {
		r := start(t)
		r.gpt(1000, false, true, "1|換了標題|未", "2|乙|看")
		r.want("亮完成", gptA, "完")
	})
	t.Run("寫完了、看過了", func(t *testing.T) {
		r := start(t)
		r.gpt(1000, false, true, "1|甲|", "2|乙|看")
		r.want("不亮", gptA, "沒有")
	})
	t.Run("一直沒再看到", func(t *testing.T) {
		r := start(t)
		r.gpt(gptAwayKeep+1000, false, true, "2|乙|看")
		r.want("最多記 6 小時", gptA, "沒有")
	})
	t.Run("只有這一列不見", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(3000, false, true, "2|乙|看")
		r.gpt(3000, false, true, "2|乙|看")
		r.want("不知道就不亮", gptA, "待")
	})
	t.Run("切走時原本那一列剛好不見", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
		r.gpt(1000, false, true, "2|乙|看")
		r.gpt(3000, false, true, "2|乙|看")
		r.want("不知道", gptA, "待")
		r.gpt(3000, false, true, "1|甲|未", "2|乙|看")
		r.want("寫完了", gptA, "完")
		r.want("畫面上的那項不算", gptAppKey, "待")
	})
	t.Run("還沒看的完成留著", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
		r.gpt(2000, false, true, "1|甲|未", "2|乙|看")
		r.gpt(5000, false, true)
		r.want("側邊欄收起來", gptA, "完")
	})
}

// 整個畫面都讀不到（讀取失敗、重新載入）：正在看的那個也不能當成寫完
func TestGPTUnreadable(t *testing.T) {
	blank := []uiNode{{typ: uiDocument, name: "甲"}}
	r := newScanRig(t)
	r.gpt(0, true, true, "1|甲|看跑", "2|乙|跑")
	r.gptWins(1000, true, newGPTWin(1, true, nil))
	r.want("一次讀不到", gptAppKey, "跑")
	for i := 0; i < 4; i++ {
		r.gptWins(1000, true, newGPTWin(1, true, blank))
	}
	r.want("不知道就不亮", gptAppKey, "待")
	r.want("背景的也是", gptB, "待")
	r.gpt(1000, true, true, "1|甲|看跑", "2|乙|未")
	r.want("又讀到了", gptAppKey, "跑")
	r.want("背景的寫完了", gptB, "完")
	for i := 0; i < 3; i++ {
		r.gpt(1000, false, true, "1|甲|看", "2|乙|未")
	}
	r.want("寫完", gptAppKey, "完")
	// 一開始就讀不到
	r = newScanRig(t)
	r.gptWins(0, true)
	r.want("沒有視窗", gptAppKey, "沒有")
}

// 開兩個視窗：一個視窗的停止鈕不能算到另一個視窗的對話上
func TestGPTTwoWindows(t *testing.T) {
	win := func(h uintptr, front, stop bool, rows ...string) gptWin {
		nodes := gptScreen(rows...)
		if stop {
			nodes = append(nodes, uiNode{typ: uiButton, name: "停止"})
		}
		for i := range nodes {
			nodes[i].id = strings.Replace(nodes[i].id, "42.7.", fmt.Sprintf("42.%d.", h), 1)
		}
		return newGPTWin(h, front, nodes)
	}
	r := newScanRig(t)
	want := func(what, lights string) { // 在跑的、寫完的有哪些；* = 正在看
		t.Helper()
		got := ""
		for _, it := range r.s.list() {
			st := ""
			if it.Gen {
				st = "跑"
			} else if it.FinishedAt != 0 {
				st = "完"
			}
			if st != "" && it.Focused {
				st += "*"
			}
			got += st
		}
		if got != lights {
			t.Errorf("%s：%q（要 %q）", what, got, lights)
		}
	}
	a, b := []string{"1|甲|看", "2|乙|跑"}, []string{"31|甲|", "32|乙|看跑"}
	r.gptWins(0, true, win(7, true, false, a...), win(8, false, true, b...))
	want("看著第一個視窗的甲，乙在跑", "跑")
	r.gptWins(1000, true, win(7, false, false, a...), win(8, true, true, b...))
	want("換到第二個視窗看乙", "跑*")
	r.gptWins(1000, true, win(7, false, false, a...), win(8, false, true, b...))
	want("App 在前景、兩個視窗都不是：沿用剛才看的", "跑*")
	for i := 0; i < 3; i++ { // 前景是沒有內容的小視窗：不影響
		r.gptWins(1000, true, win(7, false, false, a...), win(8, false, true, b...), gptWin{h: 9, front: true})
	}
	want("前景是小視窗", "跑*")
	for i := 0; i < 3; i++ {
		r.gptWins(1000, false, win(7, false, false, "1|甲|看", "2|乙|未"), win(8, false, false, "31|甲|", "32|乙|看未"))
	}
	want("寫完只算一次", "完")
	r.gptWins(1000, false, win(8, false, false, "31|甲|", "32|乙|看"), gptWin{h: 9})
	if len(r.s.items) != 1 || r.s.gptMainWin != 8 {
		t.Errorf("關掉一個，改看剩下的視窗：%d %v", r.s.gptMainWin, r.s.list())
	}
}

// 對話標題叫「停止…」「允許…」：不是停止鈕、允許鈕
func TestGPTTitleLooksLikeButton(t *testing.T) {
	r := newScanRig(t)
	for _, title := range []string{"停止馬達", "允許清單", "停止"} {
		r.gpt(1000, false, true, "1|"+title+"|", "2|乙|看")
		r.want("側邊欄的 "+title, gptAppKey, "待")
		nodes := append(gptScreen("1|"+title+"|看", "2|乙|"), uiNode{typ: uiButton, name: title}) // 對話最上面的標題按鈕
		r.gptWins(1000, true, newGPTWin(1, true, nodes))
		r.want("正在看的 "+title, gptAppKey, "待")
	}
	r.gpt(1000, true, true, "1|停止馬達|看", "2|乙|")
	r.want("真的停止鈕", gptAppKey, "跑")
}

// 背景寫完、點開馬上再問：上一輪的完成燈不用留
func TestGPTAskAgain(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
	r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
	r.gpt(2000, false, true, "1|甲|未", "2|乙|看")
	r.want("第一輪", gptA, "完")
	r.gpt(1000, false, true, "1|甲|看", "2|乙|")
	r.gpt(1000, true, true, "1|甲|看", "2|乙|") // 側邊欄還沒標「處理中」
	r.want("第二輪", gptAppKey, "跑")
	r.want("上一輪的", gptA, "沒有")
}

// 新的一輪開始時還不知道是哪個對話：不能沿用上一輪的
func TestGPTStaleConv(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
	r.gpt(1000, false, true, "1|甲|看", "2|乙|")
	r.gpt(2000, false, true, "1|甲|看", "2|乙|")
	r.want("甲寫完", gptAppKey, "完")
	r.gptWins(1000, true, gptWin{h: 1, front: true, names: []string{"停止"}})
	r.gpt(1000, true, true, "1|甲|", "2|乙|看跑")
	r.gpt(2000, true, true, "1|甲|", "2|乙|看跑")
	r.want("甲不會再算一次", gptA, "沒有")
	r.want("乙在跑", gptAppKey, "跑")
}

// 寫完後 1.5 秒內就點開：照樣亮完成，看過再熄
func TestGPTOpenRightAfterDone(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
	r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
	r.gpt(500, false, true, "1|甲|看", "2|乙|")
	r.gpt(1100, false, true, "1|甲|看", "2|乙|")
	r.want("完成", gptA, "完")
	r.gpt(10001, false, true, "1|甲|看", "2|乙|")
	r.want("看過", gptA, "沒有")
	r.want("畫面上的那項沒有多算", gptAppKey, "待")
}

// 兩個對話同名：各算各的
func TestGPTSameTitle(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, false, true, "1|同名|跑", "2|同名|看")
	r.want("看著同名的另一個", gptA, "跑")
	r.want("畫面上的沒在跑", gptAppKey, "待")
	r.gpt(1000, true, true, "1|同名|跑", "2|同名|看跑")
	r.gpt(1000, false, true, "1|同名|跑", "2|同名|跑", "3|丙|看")
	r.want("第一個", gptA, "跑")
	r.want("第二個", gptB, "跑")
	for i := 0; i < 3; i++ {
		r.gpt(1000, false, true, "1|同名|未", "2|同名|跑", "3|丙|看")
	}
	r.want("第一個寫完", gptA, "完")
	r.want("第二個還在跑", gptB, "跑")
}

// 剛送出的對話一秒內會換一次編號（標題一樣）
func TestGPTNewID(t *testing.T) {
	t.Run("送出後馬上切走", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
		r.gpt(500, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(500, false, true, "5|甲|跑", "2|乙|看")
		r.want("同一個", gptA, "跑")
		r.want("不會多一個", gptBgKey+"5", "沒有")
		for i := 0; i < 3; i++ {
			r.gpt(1000, false, true, "5|甲|未", "2|乙|看")
		}
		r.want("寫完", gptA, "完")
		r.want("不會多一個", gptBgKey+"5", "沒有")
	})
	t.Run("換編號的同時切走", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
		since := r.now
		r.gpt(1000, false, true, "5|甲|跑", "2|乙|看")
		if len(r.s.items) != 2 || r.s.items[gptA] == nil || r.s.items[gptA].GenSince != since || r.s.items[gptA].Conv != "42.7.5" {
			t.Errorf("只有一個，開始時間不變：%v", r.s.list())
		}
	})
	t.Run("一直看著", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
		since := r.now
		r.gpt(4000, false, true, "5|甲|看", "2|乙|") // 中間沒掃到：換了編號，也寫完了
		r.gpt(2000, false, true, "5|甲|看", "2|乙|")
		r.want("完成", gptAppKey, "完")
		if got := r.s.items[gptAppKey].GenSince; got != since {
			t.Errorf("開始時間不變：%d", got)
		}
	})
	t.Run("同時換編號和標題", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|寫一篇範例|跑", "2|乙|看")
		r.gpt(1000, false, true, "5|範例標題|跑", "2|乙|看")
		if len(r.s.items) != 2 || r.state(gptA) != "跑" {
			t.Errorf("只有一個：%v", r.s.list())
		}
		r = newScanRig(t)
		r.gpt(0, true, true, "1|寫一篇範例|看跑", "2|乙|")
		since := r.now
		r.gpt(1000, true, true, "5|範例標題|看跑", "2|乙|")
		if it := r.s.items[gptAppKey]; len(r.s.items) != 1 || it.GenSince != since || it.Conv != "42.7.5" {
			t.Errorf("一直看著：%v", r.s.list())
		}
		r = newScanRig(t)
		r.gpt(0, true, true, "1|寫一篇範例|看跑", "2|乙|")
		for i := 0; i < 3; i++ {
			r.gpt(1000, false, true, "5|範例標題|未", "2|乙|看")
		}
		r.want("切走、換編號、改名、寫完全在同一秒：跟剛露出來的舊對話分不出來，不猜", gptA, "待")
		r.want("畫面上的那項不算", gptAppKey, "待")
	})
	t.Run("跑了很久才不見的不是換編號", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(60000, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(1000, false, true, "5|甲|跑", "2|乙|看")
		r.want("新的另外算", gptBgKey+"5", "跑")
	})
	t.Run("同名但沒在跑的不是它", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
		for i := 0; i < 3; i++ {
			r.gpt(1000, false, true, "5|甲|", "2|乙|看")
		}
		r.want("不知道", gptA, "待")
	})
	t.Run("已經寫完的不會換給新對話", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
		r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
		r.gpt(2000, false, true, "1|甲|未", "2|乙|看")
		r.gpt(1000, false, true, "5|甲|跑", "2|乙|看")
		r.want("舊的", gptA, "完")
		r.want("新的", gptBgKey+"5", "跑")
	})
	t.Run("以前就有的同名對話不是它", func(t *testing.T) {
		r := newScanRig(t)
		r.gpt(0, false, true, "1|甲|跑", "5|甲|", "2|乙|看")
		r.gpt(1000, false, true, "5|甲|", "2|乙|看")
		r.gpt(2000, false, true, "5|甲|", "2|乙|看")
		r.want("不知道", gptA, "待")
	})
}

// 正在看的那個剛好在你切走的同一秒寫完：亮一次完成
func TestGPTLeaveAsItEnds(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
	for i := 0; i < 4; i++ {
		r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
	}
	r.want("背景完成", gptA, "完")
	r.want("畫面上的那項不算", gptAppKey, "待")
	// App 說你看過了：一樣算一次，亮 8 秒就好
	r = newScanRig(t)
	r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
	for i := 0; i < 3; i++ {
		r.gpt(1000, false, true, "1|甲|", "2|乙|看")
	}
	r.want("算一次", gptA, "完")
	r.gpt(9000, false, true, "1|甲|", "2|乙|看")
	r.want("看過了", gptA, "沒有")
	// 切走的那一秒剛好讀不到「處理中」，其實還在跑
	r = newScanRig(t)
	r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
	r.gpt(1000, false, true, "1|甲|", "2|乙|看")
	r.gpt(1000, false, true, "1|甲|跑", "2|乙|看")
	r.gpt(11000, false, true, "1|甲|跑", "2|乙|看")
	r.want("還在跑", gptA, "跑")
	// 看著它寫完才切走：不另外算。App 有時正在看的也標未讀（2026-12-29 實測）
	for _, unread := range []string{"", "未"} {
		r = newScanRig(t)
		r.gpt(0, true, true, "1|甲|看跑", "2|乙|")
		r.gpt(1000, false, true, "1|甲|看"+unread, "2|乙|")
		r.gpt(1600, false, true, "1|甲|看"+unread, "2|乙|")
		r.gpt(100, false, true, "1|甲|"+unread, "2|乙|看")
		r.gpt(2000, false, true, "1|甲|"+unread, "2|乙|看")
		r.want("畫面上的完成", gptAppKey, "完")
		r.want("不會多一個", gptA, "沒有")
	}
}

func TestGPTFailed(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
	r.gpt(1000, false, true, "1|甲|未敗", "2|乙|看")
	r.gpt(2000, false, true, "1|甲|未敗", "2|乙|看")
	r.want("任務失敗", gptA, "紅")
	r.gpt(1000, false, true, "1|甲|跑", "2|乙|看")
	r.want("再試一次", gptA, "跑")
	r.gpt(1000, false, true, "1|甲|未", "2|乙|看")
	r.gpt(2000, false, true, "1|甲|未", "2|乙|看")
	r.want("這次成功", gptA, "完")
}

// 兩個都在跑，換看另一個
func TestGPTSwitchBetweenRunning(t *testing.T) {
	r := newScanRig(t)
	r.gpt(0, false, true, "1|甲|跑", "2|乙|看")
	a := r.now
	r.gpt(7000, true, true, "1|甲|跑", "2|乙|看跑")
	b := r.now
	r.gpt(1000, true, true, "1|甲|看跑", "2|乙|跑")
	it := r.s.items[gptAppKey]
	if !it.Gen || it.GenSince != a || it.Conv != "42.7.1" || b == a {
		t.Errorf("畫面上的換成甲：%+v", it.Item)
	}
	r.want("乙在背景", gptB, "跑")
	r.want("甲交給畫面上的", gptA, "沒有")
	for i := 0; i < 3; i++ {
		r.gpt(1000, true, true, "1|甲|看跑", "2|乙|未")
	}
	r.want("乙寫完", gptB, "完")
	r.want("甲還在跑", gptAppKey, "跑")
	if got := r.s.items[gptAppKey].GenSince; got != a {
		t.Errorf("一直看著，開始時間不變：%d（要 %d）", got, a)
	}
}

// 整條路：畫面 → 偵測 → 跟 Codex 紀錄配對 → 亮燈、統計
func TestGPTWithCodexLog(t *testing.T) {
	type rig struct {
		*cxFixture
		scan *scanRig
		s    *State
		view string   // 側邊欄收起來時的畫面標題
		box  string   // 輸入框的編號
		n    int      // 完成幾次
		seen []string // 亮過的燈（連續一樣的只記一次）
	}
	setup := func(t *testing.T) *rig {
		f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
		g := &rig{cxFixture: f, scan: newScanRig(t), s: NewState()}
		g.s.now = func() time.Time { return *f.now }
		return g
	}
	step := func(g *rig, ms int, stop bool, rows ...string) {
		g.step(time.Duration(ms) * time.Millisecond)
		g.scan.now = g.now.UnixMilli()
		if g.view != "" {
			names := []string{"傳送"}
			if stop {
				names = []string{"停止"}
			}
			g.scan.gptWins(0, true, gptWin{h: 1, front: true, view: g.view, names: names, box: g.box})
		} else {
			g.scan.gpt(0, stop, true, rows...)
		}
		g.n += len(g.s.ApplyScan(g.merge(g.scan.s.list()...)))
		if l := g.s.Lights(); len(g.seen) == 0 || g.seen[len(g.seen)-1] != l {
			g.seen = append(g.seen, l)
		}
	}
	want := func(g *rig, n int, seen ...string) {
		g.t.Helper()
		if g.n != n || !reflect.DeepEqual(g.seen, seen) {
			g.t.Errorf("完成 %d 次（要 %d）、亮過 %q（要 %q）", g.n, n, g.seen, seen)
		}
		if got := len(g.s.TakeFinished()); got != n {
			g.t.Errorf("統計 %d 次（要 %d）", got, n)
		}
	}
	const work, done = "cx:00000001=working", "cx:00000001=done"

	t.Run("送出、切走、改名、寫完、改名、點開", func(t *testing.T) {
		g := setup(t)
		step(g, 0, false, "2|乙|")
		g.event("task_started")
		step(g, 1000, true, "1|寫一篇範例|看跑", "2|乙|")
		step(g, 1000, true, "5|寫一篇範例|看跑", "2|乙|") // 換編號
		step(g, 1000, false, "5|寫一篇範例|跑", "2|乙|看")
		step(g, 1000, false, "5|範例標題|跑", "2|乙|看")
		step(g, 9000, false, "5|範例標題|跑", "2|乙|看")
		g.event("task_complete")
		for i := 0; i < 4; i++ {
			step(g, 1000, false, "5|範例標題|未", "2|乙|看")
		}
		step(g, 1000, false, "5|再改一次|未", "2|乙|看")
		step(g, 1000, false, "5|再改一次|看", "2|乙|")
		step(g, 9000, false, "5|再改一次|看", "2|乙|")
		step(g, 5000, false, "5|再改一次|看", "2|乙|")
		want(g, 1, "", work+"*", work, done, done+"*", "")
	})
	t.Run("寫完後 1 秒內點開", func(t *testing.T) {
		g := setup(t)
		g.event("task_started")
		step(g, 1000, false, "1|甲|跑", "2|乙|看")
		step(g, 5000, false, "1|甲|跑", "2|乙|看")
		g.event("task_complete")
		step(g, 1000, false, "1|甲|看", "2|乙|")
		for i := 0; i < 12; i++ {
			step(g, 1000, false, "1|甲|看", "2|乙|")
		}
		want(g, 1, work, done+"*", "")
	})
	t.Run("側邊欄收起來時寫完", func(t *testing.T) {
		g := setup(t)
		g.event("task_started")
		step(g, 1000, false, "1|甲|跑", "2|乙|看")
		for i := 0; i < 4; i++ {
			step(g, 1000, false)
		}
		g.event("task_complete")
		step(g, 1000, false)
		step(g, 5000, false)
		step(g, 1000, false, "1|甲|未", "2|乙|看")
		step(g, 5000, false, "1|甲|未", "2|乙|看")
		want(g, 1, work, done)
	})
	t.Run("定時任務：改名也不亮、不算", func(t *testing.T) {
		g := setup(t)
		step(g, 0, false, "2|乙|看")
		g.started("automation_heartbeat_scheduled")
		step(g, 1000, false, "1|定時的範例|跑", "2|乙|看")
		step(g, 1000, false, "5|定時的範例|跑", "2|乙|看")
		step(g, 1000, false, "5|範例標題|跑", "2|乙|看")
		step(g, 1000, false)
		step(g, 5000, false)
		step(g, 1000, false, "5|範例標題|跑", "2|乙|看")
		g.event("task_complete")
		for i := 0; i < 4; i++ {
			step(g, 1000, false, "5|再改一次|未", "2|乙|看")
		}
		step(g, 1000, false, "5|再改一次|看", "2|乙|")
		step(g, 9000, false, "5|再改一次|看", "2|乙|")
		want(g, 0, "")
	})
	t.Run("同時換編號和標題：一般算一次、定時不算", func(t *testing.T) {
		for _, auto := range []bool{false, true} {
			g := setup(t)
			step(g, 0, false, "2|乙|看")
			if auto {
				g.started("automation_heartbeat_scheduled")
			} else {
				g.event("task_started")
			}
			step(g, 1000, false, "1|寫一篇範例|跑", "2|乙|看")
			for i := 0; i < 4; i++ {
				step(g, 1000, false, "5|範例標題|跑", "2|乙|看")
			}
			g.event("task_complete")
			for i := 0; i < 4; i++ {
				step(g, 1000, false, "5|範例標題|未", "2|乙|看")
			}
			if auto {
				want(g, 0, "")
			} else {
				want(g, 1, "", work, done)
			}
		}
	})
	t.Run("聊天模式沒有紀錄：看畫面", func(t *testing.T) {
		g := setup(t)
		step(g, 0, true, "1|甲|看跑", "2|乙|")
		step(g, 1000, false, "1|甲|跑", "2|乙|看")
		step(g, 2000, false, "1|甲|跑", "2|乙|看")
		for i := 0; i < 4; i++ {
			step(g, 1000, false, "1|改名|未", "2|乙|看")
		}
		want(g, 1, "app:chatgpt=working*", "app:chatgpt:bg:1=working", "app:chatgpt:bg:1=done")
	})
	t.Run("看著 Codex，換看也在跑的聊天", func(t *testing.T) {
		g := setup(t)
		step(g, 0, false, "1|聊天|跑", "2|乙|看")
		step(g, 20000, false, "1|聊天|跑", "2|乙|看")
		g.event("task_started")
		step(g, 100, true, "1|聊天|跑", "2|乙|看跑")
		step(g, 1000, true, "1|聊天|看跑", "2|乙|跑")
		step(g, 1000, true, "1|聊天|看跑", "2|乙|跑")
		const chat = "app:chatgpt:bg:1=working"
		if l := g.s.Lights(); l != "app:chatgpt=working* "+work {
			t.Errorf("兩個各亮各的：%q", l)
		}
		g.event("task_complete")
		for i := 0; i < 3; i++ {
			step(g, 1000, true, "1|聊天|看跑", "2|乙|未")
		}
		want(g, 1, chat, chat+" "+work+"*", "app:chatgpt=working* "+work, "app:chatgpt=working* "+done)
	})
	t.Run("聊天在跑時定時任務開始", func(t *testing.T) {
		g := setup(t)
		step(g, 0, false, "1|聊天|跑", "2|乙|看")
		step(g, 20000, false, "1|聊天|跑", "2|乙|看")
		g.started("automation_heartbeat_scheduled") // 紀錄比畫面早一步
		step(g, 100, false, "1|聊天|跑", "2|乙|看")
		step(g, 1000, false, "3|定時的範例|跑", "1|聊天|跑", "2|乙|看")
		step(g, 5000, false, "3|定時的範例|跑", "1|聊天|跑", "2|乙|看")
		g.event("task_complete")
		for i := 0; i < 3; i++ {
			step(g, 1000, false, "3|定時的範例|未", "1|聊天|未", "2|乙|看")
		}
		want(g, 1, "app:chatgpt:bg:1=working", "app:chatgpt:bg:1=done")
	})
	t.Run("側邊欄一直收著：只有標題，寫完又改名，再問一次", func(t *testing.T) {
		g := setup(t)
		turn := func(titles ...string) {
			g.event("task_started")
			for i, title := range titles {
				if i == len(titles)-1 {
					g.event("task_complete")
				}
				g.view = title
				step(g, 1000, i < len(titles)-1)
			}
			step(g, 9000, false)
		}
		turn("寫一篇範例", "範例標題", "範例標題", "範例標題")
		turn("再改一次", "再改一次", "再改一次")
		want(g, 2, work+"*", done+"*", "", work+"*", done+"*", "")
	})
	t.Run("側邊欄一直收著：寫完那一刻改名，只算一次", func(t *testing.T) {
		for late := range 4 {
			g := setup(t)
			g.box = "a"
			for turn := 1; turn <= 2; turn++ {
				g.event("task_started")
				g.view = fmt.Sprintf("第 %d 句", turn)
				for range 5 {
					step(g, 1000, true)
				}
				g.event("task_complete")
				for range late {
					step(g, 1000, false)
				}
				g.view = fmt.Sprintf("第 %d 個標題", turn)
				for range 12 {
					step(g, 1000, false)
				}
			}
			if got := len(g.s.TakeFinished()); g.n != 2 || got != 2 || strings.Contains(fmt.Sprint(g.seen), "app:") {
				t.Errorf("晚 %d 秒改名：完成 %d 次、統計 %d 次（要 2）、亮過 %q", late, g.n, got, g.seen)
			}
		}
	})
	t.Run("看著寫完、切到空白新對話", func(t *testing.T) {
		g := setup(t)
		g.event("task_started")
		step(g, 1000, true, "1|甲|看跑", "2|乙|")
		step(g, 1000, false, "1|甲|跑", "2|乙|")
		step(g, 1000, false, "1|甲|跑", "2|乙|")
		g.event("task_complete")
		for i := 0; i < 10; i++ {
			step(g, 1000, false, "1|甲|未", "2|乙|")
		}
		want(g, 1, work+"*", work, done)
	})
}
