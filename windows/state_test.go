package main

import (
	"encoding/json"
	"math/rand"
	"testing"
	"time"
)

func newTestState() (*State, *time.Time) {
	t := time.Unix(1792220000, 0)
	s := NewState()
	s.now = func() time.Time { return t }
	return s, &t
}

func ms(t time.Time) int64 { return t.UnixMilli() }

// 2026-11-11 實測：Codex 剛在背景完成（排第一），你在 Claude App 看著另一個（待機的）對話，Claude Code 另一個對話在跑。
// 「主燈跟著你看的 AI」以前直接換成你看的那一項（待機），在跑的對話變成小圓點、呼吸燈不亮
func TestViewedAIShowsItsBusiestItem(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{
		{Key: "cx:7ed1e00f", AI: "chatgpt", Gen: true, GenSince: ms(*now)},
		{Key: "app:claude", AI: "claude", Focused: true},
		{Key: "cc:12bd32fd", AI: "claude", Gen: true, GenSince: ms(*now)},
	})
	*now = now.Add(time.Second)
	s.ApplyScan([]Item{
		{Key: "cx:7ed1e00f", AI: "chatgpt", FinishedAt: ms(*now)},
		{Key: "app:claude", AI: "claude", Focused: true},
		{Key: "cc:12bd32fd", AI: "claude", Gen: true, GenSince: ms(*now)},
	})
	f := s.BuildFrame()
	if f.AI != "claude" || f.St != "working" || len(f.O) != 1 || f.O[0][0] != "chatgpt" || f.O[0][1] != "done" {
		t.Fatalf("viewed AI should show its working conversation: %+v", f)
	}
}

// 2026-12-23 實測：Orca 的工作區裡同時有 Claude Code 和 Codex，兩個都算「正在看」。
// 以前看到 Codex 跟主燈不同家就換過去，再繞回待命的 Claude：背景有 Claude 對話在跑，主燈卻是待命
func TestViewingTwoAIsKeepsBusyMain(t *testing.T) {
	s, now := newTestState()
	at := ms(*now)
	busy := Item{Key: "cc:busy", AI: "claude", Gen: true, GenSince: at}
	ccIdle := Item{Key: "cc:here", AI: "claude", Focused: true}
	cxIdle := Item{Key: "cx:here", AI: "chatgpt", Focused: true}
	check := func(name, ai, st string, dots int, list ...Item) {
		t.Helper()
		s.ApplyScan(list)
		if f := s.BuildFrame(); f.AI != ai || f.St != st || len(f.O) != dots {
			t.Fatalf("%s：應該是 %s %s、%d 個點，得到 %s %s %v", name, ai, st, dots, f.AI, f.St, f.O)
		}
	}
	check("背景 Claude 在跑", "claude", "working", 0, busy, ccIdle, cxIdle)
	// 正在看的 Claude 也在跑（22:08:58 的紀錄：claude idle，兩個生成中都變成小圓點）
	ccGen := Item{Key: "cc:here", AI: "claude", Focused: true, Gen: true, GenSince: at}
	check("兩個 Claude 都在跑", "claude", "working", 1, busy, ccGen, cxIdle)
	// 背景在跑的是 Codex
	cxBusy := Item{Key: "cx:busy", AI: "chatgpt", Gen: true, GenSince: at}
	check("背景 Codex 在跑", "chatgpt", "working", 0, cxBusy, ccIdle, cxIdle)
	// 主燈本來是沒在看的 Gemini：換成你看的兩家裡最需要注意的，不是剛好排前面的那家
	gem := Item{Key: "web:gemini", AI: "gemini", Gen: true, GenSince: at + 1}
	check("Gemini 和 Claude 在跑", "claude", "working", 1, gem, busy, ccIdle, cxIdle)
	check("Gemini 和 Codex 在跑", "chatgpt", "working", 1, gem, cxBusy, ccIdle, cxIdle)
	// 只看著 Codex：照舊跟著你看的那家
	check("只看著 Codex", "chatgpt", "idle", 1, busy, cxIdle)
}

// 同時看著兩家，離開後大家都待命：留在螢幕剛才顯示的那家
func TestIdleKeepsShownAIAfterViewingTwo(t *testing.T) {
	for _, ai := range []string{"claude", "chatgpt"} {
		s, now := newTestState()
		cc, cx := Item{Key: "cc:here", AI: "claude"}, Item{Key: "cx:here", AI: "chatgpt"}
		busy := Item{Key: "zz:busy", AI: ai, Gen: true, GenSince: ms(*now)}
		vcc, vcx := cc, cx
		vcc.Focused, vcx.Focused = true, true
		s.ApplyScan([]Item{busy, vcc, vcx})
		if f := s.BuildFrame(); f.AI != ai || f.St != "working" {
			t.Fatalf("%s 在跑：%+v", ai, f)
		}
		s.ApplyScan([]Item{cc, cx})
		if f := s.BuildFrame(); f.AI != ai || f.St != "idle" {
			t.Fatalf("離開後應該留在 %s：%+v", ai, f)
		}
	}
}

func TestFocusedGeneratingThenDone(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Focused: true}})
	if f := s.BuildFrame(); f.AI != "claude" || f.St != "idle" {
		t.Fatalf("idle: %+v", f)
	}
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)}})
	*now = now.Add(30 * time.Second)
	f := s.BuildFrame()
	if f.St != "working" || f.Age != 30 {
		t.Fatalf("working: %+v", f)
	}
	fin := s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Focused: true, FinishedAt: ms(*now)}})
	if len(fin) != 1 {
		t.Fatalf("finished not reported")
	}
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("done: %+v", f)
	}
	*now = now.Add(9 * time.Second) // 正在看：8 秒後熄
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("done should expire while viewing: %+v", f)
	}
}

func TestBackgroundDoneStaysUntilViewed(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{{Key: "web:chatgpt", AI: "chatgpt", Gen: true, GenSince: ms(*now)}})
	*now = now.Add(5 * time.Second)
	s.ApplyScan([]Item{{Key: "web:chatgpt", AI: "chatgpt", FinishedAt: ms(*now)}})
	*now = now.Add(10 * time.Minute)
	if f := s.BuildFrame(); f.AI != "chatgpt" || f.St != "done" {
		t.Fatalf("background done should stay: %+v", f)
	}
	s.ApplyScan([]Item{{Key: "web:chatgpt", AI: "chatgpt", Focused: true, FinishedAt: ms(now.Add(-10 * time.Minute))}})
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("just viewed, still green: %+v", f)
	}
	*now = now.Add(9 * time.Second)
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("viewed → idle: %+v", f)
	}
}

func TestFocusedWinsAndOthers(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)},
		{Key: "web:gemini", AI: "gemini", FinishedAt: ms(*now)},
	})
	*now = now.Add(time.Second)
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)},
		{Key: "web:gemini", AI: "gemini", FinishedAt: ms(*now)},
	})
	// 你正在看的是另一個 AI：主燈跟著你看的（Claude 生成中），Gemini 的完成放小圓點
	f := s.BuildFrame()
	if f.AI != "claude" || f.St != "working" || len(f.O) != 1 || f.O[0][0] != "gemini" || f.O[0][1] != "done" {
		t.Fatalf("focused other AI wins: %+v", f)
	}
	// 需審核比正在看的優先（在 Claude App 裡看著 Claude Code 等你允許）
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)},
		{Key: "cc:abcdef12", AI: "claude", Gen: true, Review: true, ReviewSince: ms(*now)},
	})
	if f := s.BuildFrame(); f.St != "review" || len(f.O) != 1 || f.O[0][1] != "working" {
		t.Fatalf("review over focus: %+v", f)
	}
	// 正在看的待機，另一個對話還在跑：顯示在跑的那個
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true},
		{Key: "cc:43e85d0e", AI: "claude", Gen: true, GenSince: ms(*now)},
	})
	if f := s.BuildFrame(); f.St != "working" {
		t.Fatalf("idle focus should not hide working: %+v", f)
	}
	// 這個對話剛完成（App 畫面停在這裡、Claude Code 也回報完成），另一個對話還在跑：顯示生成中，完成放在小圓點
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)},
		{Key: "cc:46b9e869", AI: "claude", Gen: true, GenSince: ms(*now)},
		{Key: "cc:43e85d0e", AI: "claude", Gen: true, GenSince: ms(*now)},
	})
	*now = now.Add(time.Second)
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, FinishedAt: ms(*now)},
		{Key: "cc:46b9e869", AI: "claude", FinishedAt: ms(*now)},
		{Key: "cc:43e85d0e", AI: "claude", Gen: true, GenSince: ms(*now)},
	})
	if f := s.BuildFrame(); f.St != "working" || len(f.O) == 0 || f.O[0][1] != "done" {
		t.Fatalf("working over done: %+v", f)
	}
	// 另一個也跑完了：才輪到完成
	*now = now.Add(time.Second)
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, FinishedAt: ms(now.Add(-time.Second))},
		{Key: "cc:46b9e869", AI: "claude", FinishedAt: ms(now.Add(-time.Second))},
		{Key: "cc:43e85d0e", AI: "claude", FinishedAt: ms(*now)},
	})
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("all finished → done: %+v", f)
	}
	// 全部待機：還是顯示正在看的那個
	s.ApplyScan([]Item{
		{Key: "app:chatgpt", AI: "chatgpt", Focused: true},
		{Key: "web:gemini", AI: "gemini"},
	})
	if f := s.BuildFrame(); f.AI != "chatgpt" || f.St != "idle" {
		t.Fatalf("all idle → focused: %+v", f)
	}
	// 沒有在看任何 AI：顯示需審核的那個
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Gen: true, GenSince: ms(*now)},
		{Key: "web:gemini", AI: "gemini", Review: true, ReviewSince: ms(*now)},
	})
	if f := s.BuildFrame(); f.AI != "gemini" || f.St != "review" {
		t.Fatalf("priority: %+v", f)
	}
}

// 規則表逐列比較：上一列一定贏過下一列
//
//	1 背景需審核 > 2 正在看的需審核 > 3 背景錯誤 > 4 背景完成 > 5 背景生成中
//	> 6 正在看的生成中 > 7 看過的錯誤 / 完成（8 秒）> 8 待機
func TestRankTable(t *testing.T) {
	// 先跑一輪「生成中」，下一輪再給最後狀態（完成 / 錯誤要經過「剛完成」這一步）
	scan := func(items ...Item) Frame {
		s, now := newTestState()
		var before []Item
		for _, it := range items {
			b := it
			if it.FinishedAt != 0 {
				b.FinishedAt, b.Failed, b.Gen, b.GenSince = 0, false, true, ms(*now)
			}
			before = append(before, b)
		}
		s.ApplyScan(before)
		*now = now.Add(time.Second)
		for i := range items {
			if items[i].FinishedAt != 0 {
				items[i].FinishedAt = ms(*now)
			}
		}
		s.ApplyScan(items)
		return s.BuildFrame()
	}
	bgReview := Item{Key: "web:gemini", AI: "gemini", Gen: true, Review: true, ReviewSince: 1}
	fgReview := Item{Key: "web:chatgpt", AI: "chatgpt", Focused: true, Gen: true, Review: true, ReviewSince: 1}
	bgError := Item{Key: "cc:aaaa1111", AI: "claude", FinishedAt: 1, Failed: true, Msg: "RATE LIMIT"}
	bgDone := Item{Key: "web:gemini", AI: "gemini", FinishedAt: 1}
	bgWorking := Item{Key: "cc:bbbb2222", AI: "claude", Gen: true, GenSince: 1}
	fgWorking := Item{Key: "web:claude", AI: "claude", Focused: true, Gen: true, GenSince: 1} // 同一個 AI 才比優先度
	seenDone := Item{Key: "web:chatgpt", AI: "chatgpt", Focused: true, FinishedAt: 1}
	idle := Item{Key: "web:gemini", AI: "gemini"}

	cases := []struct {
		name     string
		win, los Item
		ai, st   string
	}{
		{"1>2 背景需審核 > 正在看的需審核", bgReview, fgReview, "gemini", "review"},
		{"2>3 正在看的需審核 > 背景錯誤", fgReview, bgError, "chatgpt", "review"},
		{"3>4 背景錯誤 > 背景完成", bgError, bgDone, "claude", "error"},
		{"4>5 背景完成 > 背景生成中", bgDone, bgWorking, "gemini", "done"},
		{"5>6 背景生成中 > 正在看的生成中", bgWorking, fgWorking, "claude", "working"},
		{"6>7 正在看的生成中 > 看過的完成", fgWorking, Item{Key: "web:gemini", AI: "gemini", Focused: true, FinishedAt: 1}, "claude", "working"},
		{"7>8 看過的完成 > 待機", seenDone, idle, "chatgpt", "done"},
	}
	for _, c := range cases {
		f := scan(c.win, c.los)
		if f.AI != c.ai || f.St != c.st {
			t.Errorf("%s: got %s %s", c.name, f.AI, f.St)
		}
		f = scan(c.los, c.win) // 順序不影響結果
		if f.AI != c.ai || f.St != c.st {
			t.Errorf("%s（反向）: got %s %s", c.name, f.AI, f.St)
		}
	}
	if f := scan(bgError); f.Msg != "RATE LIMIT" {
		t.Errorf("error msg: %+v", f)
	}
}

// 看過 / 沒看過：熄燈時機
func TestSeenRules(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil) // 程式啟動
	*now = now.Add(time.Minute)
	run := []Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)},
		{Key: "cc:aaaa1111", AI: "claude", Gen: true, GenSince: ms(*now), Buttons: []string{"Claude Code · AIMonitor"}},
		{Key: "cc:bbbb2222", AI: "claude", Gen: true, GenSince: ms(*now), Buttons: []string{"Claude Code · 範例專案"}},
		{Key: "web:gemini", AI: "gemini", Gen: true, GenSince: ms(*now)},
	}
	s.ApplyScan(run)
	// 你正在看的 App 對話完成：Claude Code 的 Stop 與 App 停止鈕消失的時間對得上 → 看過（8 秒後熄）
	*now = now.Add(10 * time.Second)
	fin := ms(*now)
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: 1},
		{Key: "cc:aaaa1111", AI: "claude", FinishedAt: fin, Buttons: run[1].Buttons},
		run[2], run[3],
	})
	*now = now.Add(2 * time.Second) // 偵測程式 1.5 秒後才確定 App 的停止鈕消失
	appFin := ms(*now)
	app := Item{Key: "app:claude", AI: "claude", Focused: true, FinishedAt: appFin}
	cc1 := Item{Key: "cc:aaaa1111", AI: "claude", FinishedAt: fin, Buttons: run[1].Buttons}
	s.ApplyScan([]Item{app, cc1, run[2], run[3]})
	// 另一個 Claude Code 對話（出錯）和 Gemini 分頁晚一點在背景結束 → 沒看過
	*now = now.Add(6 * time.Second)
	cc2 := Item{Key: "cc:bbbb2222", AI: "claude", FinishedAt: ms(*now), Failed: true, Msg: "RATE LIMIT", Buttons: run[2].Buttons}
	gem := Item{Key: "web:gemini", AI: "gemini", FinishedAt: ms(*now)}
	*now = now.Add(5 * time.Second)
	s.ApplyScan([]Item{app, cc1, cc2, gem})
	// 主燈：背景錯誤；Gemini 背景完成是小圓點；看過的 App 對話已經熄了（不在小圓點裡）
	f := s.BuildFrame()
	if f.St != "error" || f.Msg != "RATE LIMIT" || len(f.O) != 1 || f.O[0][0] != "gemini" || f.O[0][1] != "done" {
		t.Fatalf("frame: %+v", f)
	}
	// 沒看過的會一直亮；長按 BOOT 全部標為已讀
	*now = now.Add(30 * time.Minute)
	s.ApplyScan([]Item{app, cc1, cc2, gem})
	if f := s.BuildFrame(); f.St != "error" {
		t.Fatalf("unseen should stay: %+v", f)
	}
	s.Acknowledge()
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("ack: %+v", f)
	}
}

// 實測情境（14:46:49）：Claude App 不在前景時，App 裡的對話完成。
// Claude Code（hooks）和 App（畫面偵測）是同一件事：只亮一個綠燈；之後切回 App 看，兩個一起熄
func TestClaudeAppPairing(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil)
	*now = now.Add(time.Minute)
	lbl := []string{"Claude Code · AIMonitor"}
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Gen: true, GenSince: ms(*now)},
		{Key: "cc:46b9e869", AI: "claude", Gen: true, GenSince: ms(*now), Buttons: lbl},
	})
	*now = now.Add(10 * time.Second)
	cc := Item{Key: "cc:46b9e869", AI: "claude", FinishedAt: ms(*now), Buttons: lbl}
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Gen: true, GenSince: 1}, cc})
	*now = now.Add(2 * time.Second)
	app := Item{Key: "app:claude", AI: "claude", FinishedAt: ms(*now)}
	s.ApplyScan([]Item{app, cc})
	*now = now.Add(10 * time.Second)
	s.ApplyScan([]Item{app, cc})
	f := s.BuildFrame()
	if f.St != "done" || len(f.O) != 0 {
		t.Fatalf("one green light, no duplicate dot: %+v", f)
	}
	// 30 秒後切回 Claude App：看過了，8 秒後一起熄
	*now = now.Add(30 * time.Second)
	app.Focused = true
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("just came back, still green: %+v", f)
	}
	*now = now.Add(9 * time.Second)
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("viewed in app → off: %+v", f)
	}
}

// 實測情境（10-22 23:20）：正看著 Claude App 裡的 Claude Code 對話時斷線出錯（StopFailure）。
// App 那邊只看到停止鈕消失（像完成），原本 2 秒後就被綠燈蓋掉；應該紅燈亮滿 8 秒
func TestClaudeAppPairedErrorWhileViewing(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil)
	*now = now.Add(time.Minute)
	app := Item{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)}
	cc := Item{Key: "cc:2fa1a3af", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{app, cc})
	*now = now.Add(10 * time.Second)
	failedAt := *now
	cc = Item{Key: "cc:2fa1a3af", AI: "claude", FinishedAt: ms(*now), Failed: true, Msg: "CONNECTION"}
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); f.St != "error" {
		t.Fatalf("StopFailure → red: %+v", f)
	}
	*now = now.Add(2 * time.Second)
	app = Item{Key: "app:claude", AI: "claude", Focused: true, FinishedAt: ms(*now)}
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); f.St != "error" || len(f.O) != 0 {
		t.Fatalf("app's stop button gone: still red, no green dot: %+v", f)
	}
	*now = failedAt.Add(doneShowWhenViewed - time.Second)
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); f.St != "error" {
		t.Fatalf("red for 8 s while viewing: %+v", f)
	}
	*now = failedAt.Add(doneShowWhenViewed + time.Second)
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("viewed error → off after 8 s: %+v", f)
	}
}

// 實測情境（15:48）：範例專案的對話在背景完成，之後你在別的對話來回聊。
// 完成後 1 分鐘內綠燈恆亮；之後排到生成中後面（看得到呼吸燈），沒有 AI 在跑時又回到綠燈恆亮
func TestBackgroundDoneDemotes(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil)
	*now = now.Add(time.Minute)
	bg := Item{Key: "cc:43e85d0e", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{bg})
	*now = now.Add(time.Second)
	bg = Item{Key: "cc:43e85d0e", AI: "claude", FinishedAt: ms(*now)}
	chat := Item{Key: "cc:7fc4fb19", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{bg, chat})
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("just finished in background: %+v", f)
	}
	*now = now.Add(doneOnTop + time.Second)
	s.ApplyScan([]Item{bg, chat})
	f := s.BuildFrame()
	if f.St != "working" || len(f.O) != 1 || f.O[0][1] != "done" {
		t.Fatalf("after 1 min, chatting shows breathing, done stays as a dot: %+v", f)
	}
	// 聊完了（沒有 AI 在跑）：沒看過的完成又回到主燈
	*now = now.Add(time.Second)
	chat = Item{Key: "cc:7fc4fb19", AI: "claude", Focused: true, FinishedAt: ms(*now)}
	s.ApplyScan([]Item{bg, chat})
	*now = now.Add(9 * time.Second)
	if f := s.BuildFrame(); f.St != "done" || f.Age < 60 {
		t.Fatalf("idle again → unseen done back on top: %+v", f)
	}
	// 錯誤不降級
	s.ApplyScan([]Item{{Key: "cc:43e85d0e", AI: "claude", FinishedAt: bg.FinishedAt, Failed: true}, chat})
	*now = now.Add(10 * time.Minute)
	chat = Item{Key: "cc:7fc4fb19", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{{Key: "cc:43e85d0e", AI: "claude", FinishedAt: bg.FinishedAt, Failed: true}, chat})
	if f := s.BuildFrame(); f.St != "error" {
		t.Fatalf("error should stay on top: %+v", f)
	}
}

// 小圓點：每個對話一個點（同 AI 同狀態不合併）；Claude App 畫面上那個與 Claude Code 重複時只算一次
func TestOtherDotsPerConversation(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{
		{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)},
		{Key: "cc:aaaa1111", AI: "claude", Gen: true, GenSince: ms(*now) - 3000},
		{Key: "cc:bbbb2222", AI: "claude", Gen: true, GenSince: ms(*now) - 2000},
		{Key: "cc:cccc3333", AI: "claude", Gen: true, GenSince: ms(*now) - 1000},
		{Key: "web:gemini", AI: "gemini", Gen: true, GenSince: ms(*now)},
	})
	f := s.BuildFrame()
	// 主燈 1 個 + 小圓點：另外 2 個 Claude Code、Gemini（App 那項和 Claude Code 重複，不畫）
	if f.St != "working" || len(f.O) != 3 {
		t.Fatalf("one dot per conversation: %+v", f)
	}
	// 最多 5 個點
	var many []Item
	for i := 0; i < 8; i++ {
		many = append(many, Item{Key: "cc:" + string(rune('a'+i)) + "0000000", AI: "claude", Gen: true, GenSince: ms(*now)})
	}
	s.ApplyScan(many)
	if f := s.BuildFrame(); len(f.O) != 5 {
		t.Fatalf("at most 5 dots: %+v", f)
	}
}

// 實測情境（16:52）：Claude 有沒看過的完成，你從 Claude App 切到 Gemini 網頁 → 主燈跟著 Gemini；
// 需審核、錯誤例外
func TestSwitchToAnotherAI(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil)
	*now = now.Add(time.Minute)
	cc := Item{Key: "cc:46b9e869", AI: "claude", Gen: true, GenSince: ms(*now)}
	gem := Item{Key: "web:gemini", AI: "gemini"}
	s.ApplyScan([]Item{cc, gem})
	*now = now.Add(time.Second)
	cc = Item{Key: "cc:46b9e869", AI: "claude", FinishedAt: ms(*now)}
	s.ApplyScan([]Item{cc, gem})
	if f := s.BuildFrame(); f.AI != "claude" || f.St != "done" {
		t.Fatalf("not looking at Gemini yet: %+v", f)
	}
	gem.Focused = true
	s.ApplyScan([]Item{cc, gem})
	f := s.BuildFrame()
	if f.AI != "gemini" || f.St != "idle" || len(f.O) != 1 || f.O[0][0] != "claude" || f.O[0][1] != "done" {
		t.Fatalf("switched to Gemini → follow Gemini, Claude done as a dot: %+v", f)
	}
	// Claude 出錯：不管看哪裡都顯示
	cc.Failed = true
	s.ApplyScan([]Item{cc, gem})
	if f := s.BuildFrame(); f.AI != "claude" || f.St != "error" {
		t.Fatalf("error stays on top: %+v", f)
	}
	// Claude 需要允許：也一樣
	rv := Item{Key: "cc:46b9e869", AI: "claude", Gen: true, Review: true, ReviewSince: ms(*now)}
	s.ApplyScan([]Item{rv, gem})
	if f := s.BuildFrame(); f.AI != "claude" || f.St != "review" {
		t.Fatalf("review stays on top: %+v", f)
	}
}

// 實測情境（23:25:10）：只有一個對話，Claude Code 一完成，App 的畫面偵測還要 2-3 秒才跟上，
// 這段時間不能多畫一個「生成中」的點；真的另一個 App 對話在跑（超過 appLag）才畫
func TestNoDuplicateDotWhileAppLags(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil)
	*now = now.Add(time.Minute)
	app := Item{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)}
	cc := Item{Key: "cc:0cccab18", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); len(f.O) != 0 {
		t.Fatalf("both working: one conversation, no dot: %+v", f)
	}
	*now = now.Add(20 * time.Second)
	cc = Item{Key: "cc:0cccab18", AI: "claude", FinishedAt: ms(*now)}
	s.ApplyScan([]Item{app, cc}) // App 還沒發現停止鈕消失
	if f := s.BuildFrame(); len(f.O) != 0 {
		t.Fatalf("app lagging behind Claude Code: no duplicate dot: %+v", f)
	}
	*now = now.Add(2 * time.Second)
	if f := s.BuildFrame(); len(f.O) != 0 {
		t.Fatalf("still within appLag: %+v", f)
	}
	// 過了 appLag，App 還在生成中 = 真的是另一個（一般聊天）對話：畫點
	*now = now.Add(appLag)
	s.ApplyScan([]Item{app, cc})
	if f := s.BuildFrame(); len(f.O) != 1 || f.O[0][1] != "working" {
		t.Fatalf("a real second conversation after appLag: %+v", f)
	}
}

// Claude App 裡切到別的對話：原本的對話改由側邊欄「執行中」回報（app:claude:bg:<標題>）
func TestClaudeAppBackgroundChat(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan(nil)
	*now = now.Add(time.Minute)
	app := Item{Key: "app:claude", AI: "claude", Focused: true}
	bg := Item{Key: "app:claude:bg:Chat A", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{app, bg})
	if f := s.BuildFrame(); f.St != "working" || len(f.O) != 0 {
		t.Fatalf("background chat running: main light working: %+v", f)
	}
	*now = now.Add(30 * time.Second)
	bg = Item{Key: "app:claude:bg:Chat A", AI: "claude", FinishedAt: ms(*now)}
	s.ApplyScan([]Item{app, bg})
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("background chat finished: done until viewed: %+v", f)
	}
	if d := s.TakeFinished(); len(d) != 1 || d[0].AI != "claude" {
		t.Fatalf("counted once in stats: %+v", d)
	}
	*now = now.Add(5 * time.Minute)
	s.ApplyScan([]Item{app, bg})
	if f := s.BuildFrame(); f.St != "done" {
		t.Fatalf("still unseen: %+v", f)
	}
	// 點開它：亮 8 秒後熄
	bg.Focused = true
	s.ApplyScan([]Item{app, bg})
	*now = now.Add(doneShowWhenViewed + time.Second)
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("viewed: off: %+v", f)
	}
}

func TestQuotaAndNoItems(t *testing.T) {
	s, now := newTestState()
	if f := s.BuildFrame(); f.AI != "none" {
		t.Fatalf("empty: %+v", f)
	}
	raw := json.RawMessage(`{"five_hour":{"utilization":45.0,"resets_at":"2030-01-01T00:00:00.123+00:00"},"seven_day":{"utilization":63.4,"resets_at":"2030-01-05T00:00:00Z"},"seven_day_opus":null}`)
	q, ok := parseClaudeUsage(raw)
	if !ok || q.P5 != 45 || q.PW != 63.4 || q.R5 != 1893456000 {
		t.Fatalf("parse: %+v", q)
	}
	s.SetQuota("claude", q)
	f := s.BuildFrame()
	if f.AI != "claude" || f.P5 == nil || *f.P5 != 45 || *f.PW != 63.4 {
		t.Fatalf("quota frame: %+v", f)
	}
	b, _ := json.Marshal(f)
	t.Logf("%s", b)
	*now = now.Add(20 * time.Minute) // 過期
	if f := s.BuildFrame(); f.AI != "none" {
		t.Fatalf("stale quota: %+v", f)
	}
}

func TestStartupOldFinishNotGreen(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", FinishedAt: ms(now.Add(-time.Hour))}})
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("old finish should not light: %+v", f)
	}
}

func TestAcknowledge(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Gen: true}})
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", FinishedAt: ms(*now)}})
	s.Acknowledge()
	if f := s.BuildFrame(); f.St != "idle" {
		t.Fatalf("ack: %+v", f)
	}
}

// 實際的回應格式（2026-10）
func TestRealUsagePayload(t *testing.T) {
	raw := json.RawMessage(`{"five_hour":{"utilization":67,"resets_at":"2026-10-17T11:10:00.603189+00:00","limit_dollars":null,"used_dollars":null,"remaining_dollars":null,"locked_reason":null},"seven_day":{"utilization":12,"resets_at":"2026-10-17T09:00:00.603209+00:00","limit_dollars":null,"used_dollars":null,"remaining_dollars":null,"locked_reason":null},"seven_day_oauth_apps":null,"seven_day_opus":null,"seven_day_sonnet":null,"seven_day_cowork":null,"seven_day_omelette":null,"tangelo":null,"iguana_necktie":null,"omelette_promotional":null,"extra_usage":{"is_enabled":false,"monthly_limit":null,"used_credits":null,"utilization":null,"currency":null},"some_flag":true,"some_text":"x","some_num":3}`)
	q, ok := parseClaudeUsage(raw)
	if !ok || q.P5 != 67 || q.PW != 12 || q.R5 != time.Date(2026, 10, 17, 11, 10, 0, 0, time.UTC).Unix() {
		t.Fatalf("real payload: ok=%v %+v", ok, q)
	}
}

// 紀錄用：誰亮著
func TestStateLights(t *testing.T) {
	s, now := newTestState()
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true}, {Key: "web:gemini", AI: "gemini"}})
	if l := s.Lights(); l != "app:claude=working*" {
		t.Fatalf("lights: %q", l)
	}
	*now = now.Add(time.Second)
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true}, {Key: "web:gemini", AI: "gemini", Gen: true}})
	if l := s.Lights(); l != "app:claude=working* web:gemini=working" {
		t.Fatalf("lights: %q", l)
	}
}

// 對話標題（ChatGPT 新對話的標題就是你打的那句話）不能整句寫進紀錄
func TestLogKey(t *testing.T) {
	for in, want := range map[string]string{
		"app:claude":           "app:claude",
		"cc:aaaa":              "cc:aaaa",
		"app:claude:bg:範例標題":   "app:claude:bg:範例標題",
		"app:claude:bg:六個字的標題": "app:claude:bg:六個字的標題",
		"app:chatgpt:bg:介紹一個範例的歷史，大約五百字": "app:chatgpt:bg:介紹一個範例…",
		"app:chatgpt:bg:a cc:b=done x":   "app:chatgpt:bg:a_cc:b…",
	} {
		if got := logKey(in); got != want {
			t.Errorf("%q → %q（要 %q）", in, got, want)
		}
	}
	s, _ := newTestState()
	s.ApplyScan([]Item{{Key: "app:chatgpt:bg:介紹一個範例的歷史，大約五百字", AI: "chatgpt", Gen: true}})
	if l := s.Lights(); l != "app:chatgpt:bg:介紹一個範例…=working" {
		t.Errorf("lights: %q", l)
	}
}

// 實測（10-30 22:14:27）：看著 App 裡的 Claude Code 對話完成，App 那項晚 2 秒完成、排到主燈，Claude Code 那項變成多出來的小圓點
func TestClaudeAppViewedDoneNoExtraDot(t *testing.T) {
	s, now := newTestState()
	app := Item{Key: "app:claude", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)}
	cc := Item{Key: "cc:0cccab18", AI: "claude", Gen: true, GenSince: ms(*now)}
	s.ApplyScan([]Item{app, cc})
	*now = now.Add(10 * time.Second)
	cc.Gen, cc.FinishedAt = false, ms(*now)
	s.ApplyScan([]Item{app, cc})
	*now = now.Add(2 * time.Second)
	app.Gen, app.FinishedAt = false, ms(*now)
	s.ApplyScan([]Item{app, cc})
	for i := 0; i < 8; i++ { // App 完成的當下到 8 秒後熄燈，都只有一個燈
		if f := s.BuildFrame(); len(f.O) != 0 {
			t.Fatalf("%ds: one conversation should be one light: %+v (%s)", i, f, s.Lights())
		}
		*now = now.Add(time.Second)
		s.ApplyScan([]Item{app, cc})
	}
}

// 大家都待命、切到別的程式：主畫面留在最後看的 AI，不照名稱跳成 ChatGPT
func TestIdleKeepsLastViewedAI(t *testing.T) {
	s, _ := newTestState()
	s.ApplyScan([]Item{{Key: "app:chatgpt", AI: "chatgpt"}, {Key: "app:claude", AI: "claude", Focused: true}})
	if f := s.BuildFrame(); f.AI != "claude" {
		t.Fatalf("看著 Claude 應該是 claude，得到 %s", f.AI)
	}
	s.ApplyScan([]Item{{Key: "app:chatgpt", AI: "chatgpt"}, {Key: "app:claude", AI: "claude"}})
	if f := s.BuildFrame(); f.AI != "claude" {
		t.Fatalf("切到別的程式應該留在 claude，得到 %s", f.AI)
	}
	s.ApplyScan([]Item{{Key: "app:chatgpt", AI: "chatgpt", Focused: true}, {Key: "app:claude", AI: "claude"}})
	s.BuildFrame()
	s.ApplyScan([]Item{{Key: "app:chatgpt", AI: "chatgpt"}, {Key: "app:claude", AI: "claude"}})
	if f := s.BuildFrame(); f.AI != "chatgpt" {
		t.Fatalf("最後看 ChatGPT 應該留在 chatgpt，得到 %s", f.AI)
	}
}

// 本週用量來源（2026-12 實際的回應）
func TestParseUsageSources(t *testing.T) {
	src := parseUsageSources(json.RawMessage(`{"seven_day":{"utilization":42},"seven_day_breakdown":{"as_of":"2026-12-11T14:11:28Z","rows":[{"key":"claude_code","display_name":"Claude Code","percent":81,"percent_of_limit":34},{"key":"chat","display_name":"對話","percent":1,"percent_of_limit":0},{"key":"cowork","display_name":"Cowork","percent":18,"percent_of_limit":8},{"key":"other","display_name":"其他","percent":0,"percent_of_limit":0}]}}`))
	if len(src) != 2 || src[0].Key != "claude_code" || src[0].Pct != 81 || src[0].Limit != 34 || src[1].Key != "cowork" || src[1].Limit != 8 {
		t.Fatalf("sources: %+v", src)
	}
	for _, raw := range []string{`{"seven_day_breakdown":null}`, `{}`, `[]`, ``, `{"seven_day_breakdown":{"rows":null}}`, `{"seven_day_breakdown":{"rows":[{"key":"chat","percent":"x"}]}}`, `{"seven_day_breakdown":{"rows":[{"key":"chat","percent":1,"percent_of_limit":0}]}}`} {
		if got := parseUsageSources(json.RawMessage(raw)); got != nil {
			t.Fatalf("%s → %+v", raw, got)
		}
	}
	// 這一項格式變了，額度照樣要讀得到
	if q, ok := parseClaudeUsage(json.RawMessage(`{"seven_day":{"utilization":42},"seven_day_breakdown":"x"}`)); !ok || q.PW != 42 {
		t.Fatalf("quota: ok=%v %+v", ok, q)
	}
}

// Orca 裡的 Claude Code 對話跟 Claude App 的聊天剛好同時完成：是兩件事，各亮各的、各算一次
func TestOrcaSessionNotPairedWithClaudeApp(t *testing.T) {
	s, now := newTestState()
	app := Item{Key: "app:claude", AI: "claude", Gen: true, GenSince: ms(*now)}
	cc := Item{Key: "cc:aaaa", AI: "claude", Gen: true, GenSince: ms(*now), notInApp: true}
	s.ApplyScan([]Item{app, cc})
	*now = now.Add(20 * time.Second)
	app.Gen, app.FinishedAt = false, ms(*now)
	cc.Gen, cc.FinishedAt = false, ms(*now)
	s.ApplyScan([]Item{app, cc})
	if l := s.Lights(); l != "app:claude=done cc:aaaa=done" {
		t.Fatal(l)
	}
	if f := s.BuildFrame(); f.St != "done" || len(f.O) != 1 {
		t.Fatalf("要有兩個燈：%+v", f)
	}
	*now = now.Add(5 * time.Second)
	s.ApplyScan([]Item{app, cc})
	if n := len(s.TakeFinished()); n != 2 {
		t.Fatal("統計要算兩次：", n)
	}
}

// 終端機在前景時 Claude Code 和 Codex 都算正在看：Claude 的綠燈熄掉後，不能被旁邊一個沒跑完過的 Codex 對話搶走主畫面
func TestIdleBothViewedKeepsShownAI(t *testing.T) {
	s, now := newTestState()
	gen := Item{Key: "cc:a", AI: "claude", Focused: true, Gen: true, GenSince: ms(*now)}
	cx := Item{Key: "cx:a", AI: "chatgpt", Focused: true}
	s.ApplyScan([]Item{gen, cx})
	s.BuildFrame()
	*now = now.Add(time.Second)
	fin := Item{Key: "cc:a", AI: "claude", Focused: true, FinishedAt: ms(*now)}
	for i := 0; i < 20; i++ {
		s.ApplyScan([]Item{fin, cx})
		if f := s.BuildFrame(); f.AI != "claude" {
			t.Fatalf("第 %d 秒跳到 %s", i, f.AI)
		}
		*now = now.Add(time.Second)
	}
	// Codex 開始跑就換過去，跑完也留在它
	s.ApplyScan([]Item{fin, {Key: "cx:a", AI: "chatgpt", Focused: true, Gen: true, GenSince: ms(*now)}})
	if f := s.BuildFrame(); f.AI != "chatgpt" || f.St != "working" {
		t.Fatalf("%+v", f)
	}
	s.ApplyScan([]Item{fin, cx})
	if f := s.BuildFrame(); f.AI != "chatgpt" {
		t.Fatalf("%+v", f)
	}
}

// 在 Orca 裡（同一個工作區有 Claude 和閒置的 Codex，兩家都算正在看）看著 Claude → 去瀏覽器看 ChatGPT 網頁 → 關掉瀏覽器回到 Orca：
// 要回到這裡最近用過的 Claude。以前留在「最後看的那家」，也就是剛才的網頁，就一直停在 ChatGPT（2026-12-26 實機）
func TestBackToOrcaAfterWebPage(t *testing.T) {
	now := time.Date(2026, 12, 26, 14, 22, 0, 0, time.UTC)
	s := NewState()
	s.now = func() time.Time { return now }
	step := func(why, want string, orca, web bool) {
		t.Helper()
		now = now.Add(time.Second)
		s.ApplyScan([]Item{
			{Key: "cc:a", AI: "claude", Focused: orca, FinishedAt: 9000}, {Key: "cx:b", AI: "chatgpt", Focused: orca, FinishedAt: 2000},
			{Key: "cx:c", AI: "chatgpt", Focused: orca}, {Key: "ext:chatgpt:1", AI: "chatgpt", Focused: web}, {Key: "ext:gemini:2", AI: "gemini"},
		})
		if f := s.BuildFrame(); f.AI != want {
			t.Fatalf("%s：應該是 %s，得到 %s", why, want, f.AI)
		}
	}
	s.lastView = "claude"
	step("在 Orca 看著 Claude", "claude", true, false)
	step("去看 ChatGPT 網頁", "chatgpt", false, true)
	step("關掉瀏覽器、還沒問到 Orca 的工作區", "chatgpt", false, false)
	for i := 0; i < 3; i++ {
		step("回到 Orca", "claude", true, false)
	}
	step("切到別的程式", "claude", false, false)
}

// 兩家都待命時看「這裡」最近用過哪家，不是整台電腦最近用過哪家：換到 Codex 比較新的工作區就顯示 Codex
func TestIdleBothViewedPicksRecentlyUsedHere(t *testing.T) {
	s, _ := newTestState()
	list := func(inA bool) []Item {
		return []Item{
			{Key: "cc:a", AI: "claude", Focused: inA, FinishedAt: 9000}, {Key: "cx:a", AI: "chatgpt", Focused: inA, FinishedAt: 1000},
			{Key: "cc:b", AI: "claude", Focused: !inA, FinishedAt: 2000}, {Key: "cx:b", AI: "chatgpt", Focused: !inA, FinishedAt: 5000},
		}
	}
	for i := 0; i < 4; i++ {
		inA := i%2 == 0
		want := map[bool]string{true: "claude", false: "chatgpt"}[inA]
		s.ApplyScan(list(inA))
		if f := s.BuildFrame(); f.AI != want || f.St != "idle" {
			t.Fatalf("第 %d 次：應該是 %s，得到 %+v", i, want, f)
		}
	}
}

// 電腦時鐘快 2 分鐘：重置時間換成電腦時鐘，不會提早歸零
func TestQuotaLocalClock(t *testing.T) {
	now := time.Unix(1792220000, 0)
	q := Quota{R5: now.Unix() - 60, RW: 0}
	q.toLocalClock(now.Add(-2*time.Minute).UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT"), now)
	if q.R5 != now.Unix()+60 || q.RW != 0 {
		t.Fatal(q.R5-now.Unix(), q.RW)
	}
	for _, d := range []string{"", "亂碼", now.Add(-3 * time.Second).UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT")} {
		before := q
		if q.toLocalClock(d, now); q != before {
			t.Fatalf("%q 不應該改", d)
		}
	}
}

func TestStallWatch(t *testing.T) {
	var w stallWatch
	for i := 0; i < stallLimit*3; i++ {
		if w.Tick() {
			t.Fatal("有輸出就不算卡住")
		}
		w.Beat()
	}
	for i := 1; i <= stallLimit; i++ {
		if w.Tick() != (i == stallLimit) {
			t.Fatal(i)
		}
	}
}

// 忘掉的 Claude 對話（quiet）只決定「都待命時顯示哪一家」，不能把別家亮著的燈壓成小圓點（外部審查，2026-12-26）
func TestQuietDoesNotHideOtherLights(t *testing.T) {
	for _, here := range []bool{true, false} { // here：Orca 說你正在看那個工作區；false = 只知道前景是終端機
		s, now := newTestState()
		quiet := Item{Key: "cc:quiet:x", AI: "claude", Focused: true, quiet: true, here: here, usedAt: ms(*now) - 3600_000}
		web := Item{Key: "ext:gemini:1", AI: "gemini", Focused: true}
		s.ApplyScan([]Item{web}) // 先看著 Gemini 網頁
		s.BuildFrame()
		web.Focused, web.Gen, web.GenSince = false, true, ms(*now)
		s.ApplyScan([]Item{web, quiet})
		if f := s.BuildFrame(); f.AI != "gemini" || f.St != "working" {
			t.Fatalf("here=%v 背景在跑：%+v", here, f)
		}
		*now = now.Add(time.Second)
		web.Gen, web.FinishedAt = false, ms(*now)
		s.ApplyScan([]Item{web, quiet})
		if f := s.BuildFrame(); f.AI != "gemini" || f.St != "done" {
			t.Fatalf("here=%v 背景完成：%+v", here, f)
		}
		s.Acknowledge()
		want := map[bool]string{true: "claude", false: "gemini"}[here] // 開了不相關的終端機：留在最後看的 Gemini
		if f := s.BuildFrame(); f.AI != want || f.St != "idle" {
			t.Fatalf("here=%v 都待命：%+v", here, f)
		}
	}
}

// 同一家有兩份額度（Gemini CLI、Antigravity CLI）都在你看的工作區裡：用最近用過的那個，不是名稱排前面或上次在別處顯示的
func TestIdleSameAIPicksRecentItem(t *testing.T) {
	s, _ := newTestState()
	old, agy := Item{Key: "or:a", AI: "gemini", FinishedAt: 1000}, Item{Key: "or:b", AI: "gemini", FinishedAt: 9000, quota: quotaAgy}
	old.Focused = true
	s.ApplyScan([]Item{old}) // 上次顯示的是 Gemini CLI
	s.BuildFrame()
	agy.Focused = true
	s.ApplyScan([]Item{old, agy})
	s.BuildFrame()
	if s.QuotaShown() != quotaAgy {
		t.Fatal("應該看 Antigravity 的額度，得到", s.QuotaShown())
	}
}

// 這個工作區有忘掉的 Claude 和 Codex（外部審查第二輪，2026-12-26）
func TestQuietNextToCodex(t *testing.T) {
	s, now := newTestState()
	quiet := Item{Key: "cc:quiet:x", AI: "claude", Focused: true, quiet: true, here: true, usedAt: ms(*now) - 1000_000}
	cx := Item{Key: "cx:a", AI: "chatgpt", Focused: true, FinishedAt: ms(*now) - 5000_000}
	other := Item{Key: "cc:other", AI: "claude", notInApp: true}
	check := func(why, ai, st string, list ...Item) {
		t.Helper()
		*now = now.Add(time.Second)
		s.ApplyScan(list)
		if f := s.BuildFrame(); f.AI != ai || f.St != st {
			t.Fatalf("%s：應該是 %s %s，得到 %s %s", why, ai, st, f.AI, f.St)
		}
	}
	check("都待命：最近用的是 Claude", "claude", "idle", quiet, cx, other)
	away, awayCx := quiet, cx
	away.Focused, away.here, awayCx.Focused = false, false, false
	check("切到別的程式要留在 Claude", "claude", "idle", away, awayCx, other)
	otherBusy := other
	otherBusy.Gen, otherBusy.GenSince = true, ms(*now)
	check("別區的 Claude 在跑：顯示在跑的那個", "claude", "working", quiet, cx, otherBusy)
	busy := cx
	busy.Gen, busy.GenSince = true, ms(*now)
	check("眼前的 Codex 在跑", "chatgpt", "working", quiet, busy, other)
	other.GenSince, other.FinishedAt = ms(*now)-1000, ms(*now)
	check("別區的 Claude 剛做完，不能蓋掉眼前在跑的 Codex", "chatgpt", "working", quiet, busy, other)
}

// 隨機組合：有燈亮著時，忘掉的對話（quiet）不能影響主燈；狀態沒變時主畫面不能自己跳
func TestQuietRandom(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	names := []struct{ key, ai string }{{"cc:a", "claude"}, {"cc:b", "claude"}, {"cx:a", "chatgpt"}, {"cx:b", "chatgpt"}, {"or:a", "gemini"}, {"ext:gemini:1", "gemini"}, {"app:claude", "claude"}}
	lit := 0
	for round := 0; round < 300; round++ {
		with, without := NewState(), NewState()
		with.now, without.now = clock, clock
		items := map[string]Item{}
		for step := 0; step < 40; step++ {
			now = now.Add(time.Duration(1+rnd.Intn(20)) * time.Second)
			n := names[rnd.Intn(len(names))]
			it := items[n.key]
			it.Key, it.AI, it.notInApp = n.key, n.ai, true
			switch rnd.Intn(6) {
			case 0:
				it.Gen, it.GenSince, it.Review = true, now.UnixMilli(), false
			case 1:
				if it.Gen {
					it.Gen, it.Review, it.FinishedAt, it.Failed = false, false, now.UnixMilli(), rnd.Intn(4) == 0
				}
			case 2:
				it.Gen, it.Review = false, false
			case 3:
				it.Review, it.ReviewSince = it.Gen, now.UnixMilli()
			default:
				it.Focused = !it.Focused
			}
			items[n.key] = it
			if rnd.Intn(8) == 0 {
				delete(items, n.key)
			}
			var list []Item
			for _, n := range names {
				if it, ok := items[n.key]; ok {
					list = append(list, it)
				}
			}
			quiet := Item{Key: "cc:quiet:x", AI: "claude", notInApp: true, quiet: true, Focused: rnd.Intn(2) == 0, usedAt: now.UnixMilli() - int64(rnd.Intn(600_000))}
			quiet.here = quiet.Focused && rnd.Intn(2) == 0
			both := append(append([]Item(nil), list...), quiet)
			without.ApplyScan(list)
			with.ApplyScan(both)
			a, b := without.BuildFrame(), with.BuildFrame()
			if a.St != "idle" {
				lit++
				if a.AI != b.AI || a.St != b.St {
					t.Fatalf("%d/%d：沒有 quiet 是 %s %s，加了變 %s %s\n%+v", round, step, a.AI, a.St, b.AI, b.St, both)
				}
			}
			with.ApplyScan(both)
			if c := with.BuildFrame(); c.AI != b.AI || c.St != b.St {
				t.Fatalf("%d/%d：什麼都沒變卻從 %s %s 跳到 %s %s\n%+v", round, step, b.AI, b.St, c.AI, c.St, both)
			}
		}
	}
	if lit < 3000 {
		t.Fatal("亮著燈的組合太少，測不到東西：", lit)
	}
}
