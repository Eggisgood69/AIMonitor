package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func u16le(s string) string {
	b := []byte{0}
	for _, c := range s { // 測試字串都在 BMP
		b = append(b, byte(c), byte(c>>8))
	}
	return string(b)
}

func TestAppAsksDismissed(t *testing.T) {
	local := t.TempDir()
	dir := filepath.Join(local, "Claude-Data", "claude_test", "Local Storage", "leveldb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var notes []string
	a := NewAppAsks(func() []string { return claudeAppStorageDirs(local, "") }, func(s string) { notes = append(notes, s) })
	ids := []string{"toolu_01AAAAAAAA", "toolu_01BBBBBBBB", ""}
	check := func(val string, want ...string) {
		t.Helper()
		if val != "" {
			if err := os.WriteFile(filepath.Join(dir, "000003.log"), ldbTestLog(nil, 1, ldbKV{k: askDismissedKey, v: val}), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got := a.Dismissed(ids)
		if len(got) != len(want) {
			t.Fatalf("got %v want %v", got, want)
		}
		for _, w := range want {
			if !got[w] {
				t.Fatalf("got %v want %v", got, want)
			}
		}
	}
	check("") // 沒有資料
	check("\x01"+`{"local_1":"toolu_01AAAAAAAA"}`, "toolu_01AAAAAAAA")
	check(u16le(`{"local_1":["toolu_01CCCCCCCC","toolu_01BBBBBBBB"],"x":"中文"}`), "toolu_01BBBBBBBB")
	check("\x01" + `{"local_1":"toolu_01AAAAAAAA9"}`) // 只有開頭一樣，不是同一個
	check("\x07" + `"toolu_01AAAAAAAA"`)              // 不認得的編碼
	if want := "stores=1 receipts=0 unreadable=1"; len(notes) == 0 || notes[len(notes)-1] != want {
		t.Fatalf("notes %q, want last %q", notes, want)
	}
}

type fakeAsks struct {
	gone  map[string]bool
	calls int
}

func (f *fakeAsks) Dismissed([]string) map[string]bool { f.calls++; return f.gone }

// 「下一步」方塊按叉叉：黃燈熄掉，也不要接著亮綠燈（你就在看它）；下一個方塊照樣亮
func TestClaudeCodeAskDismissed(t *testing.T) {
	c := NewClaudeCode()
	asks := &fakeAsks{gone: map[string]bool{}}
	c.appAsks = asks
	now := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	st := NewState()
	st.now = c.now
	ev := func(name, extra string) {
		t.Helper()
		if err := c.Handle([]byte(`{"session_id":"43e85d0e1234","hook_event_name":"` + name + `"` + extra + `}`)); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
	}
	look := func() string {
		t.Helper()
		c.PollDismissed()
		st.ApplyScan(c.Items())
		s, _ := status(st.items["cc:43e85d0e"], now.UnixMilli())
		return s
	}
	ask := func(id string) {
		ev("PreToolUse", `,"tool_name":"mcp__ccd_turn__wrap_up","tool_use_id":"`+id+`","tool_input":{"ask":"要怎麼寫？"}`)
	}
	want := func(w string) {
		t.Helper()
		if got := look(); got != w {
			t.Fatalf("got %s want %s", got, w)
		}
	}

	ev("UserPromptSubmit", `,"prompt":"寫草稿"`)
	want("working")
	ask("toolu_01AAAAAAAA")
	want("working")
	if asks.calls != 0 {
		t.Fatal("nothing is waiting: should not read the app's files")
	}
	ev("Stop", "")
	want("review")
	asks.gone["toolu_01AAAAAAAA"] = true
	want("idle")
	now = now.Add(time.Minute)
	want("idle")

	// App 自動叫醒的一輪：收掉的方塊不會再亮，照一般完成
	ev("UserPromptSubmit", `,"prompt":"<task-notification>x</task-notification>"`)
	ev("Stop", "")
	want("done")

	// 下一個方塊；自動叫醒的一輪之後還是同一個方塊，這時才按叉叉
	ev("UserPromptSubmit", `,"prompt":"繼續"`)
	ask("toolu_01BBBBBBBB")
	ev("Stop", "")
	want("review")
	ev("UserPromptSubmit", `,"prompt":"<task-notification>x</task-notification>"`)
	want("working")
	ev("Stop", "")
	want("review")
	asks.gone["toolu_01BBBBBBBB"] = true
	want("idle")

	// 選擇題不看這個（回答時有事件）
	ev("UserPromptSubmit", `,"prompt":"再來"`)
	ev("PreToolUse", `,"tool_name":"AskUserQuestion","tool_use_id":"toolu_01CCCCCCCC","tool_input":{}`)
	asks.gone["toolu_01CCCCCCCC"] = true
	want("review")
}

// 新版 App（沒有 wrap_up，看對話檔）：按叉叉一樣熄，重開後不再亮，下一輪照樣亮
func TestAppBoxDismissed(t *testing.T) {
	r := newBoxRig(t, "claude-desktop")
	asks := &fakeAsks{gone: map[string]bool{}}
	r.c.appAsks = asks
	r.c.store = filepath.Join(t.TempDir(), "cc.json")
	r.hook("Stop")
	r.box[abID] = true
	r.c.PollDismissed()
	r.want("在等你", "review")
	r.c.PollDismissed()
	r.want("還沒按叉叉", "review")
	asks.gone["uuid-of-answer"] = true
	r.c.PollDismissed()
	r.want("按了叉叉", "idle")

	c := NewClaudeCode()
	c.now, c.appBox = r.c.now, r.box
	c.Load(r.c.store)
	r.c, r.s = c, NewState()
	r.s.now = c.now
	r.want("重開後不再亮", "idle")
	r.hook("UserPromptSubmit")
	r.now = r.now.Add(10 * time.Second)
	r.hook("Stop")
	r.want("下一輪又在等你", "review")
}

func TestAppBoxAskUUID(t *testing.T) {
	dir := t.TempDir()
	a := NewAppBox(dir)
	abWrite(t, dir, "local_1.json", abID, abT0, abAsk)
	a.Poll([]string{abID})
	if g := a.AskUUID(abID); g != "u2" {
		t.Errorf("在等你的那則回答：%q", g)
	}
	abWrite(t, dir, "local_2.json", abID, abT0+1, abDone)
	a.Refresh()
	a.Poll([]string{abID})
	if g := a.AskUUID(abID) + a.AskUUID("") + a.AskUUID("other"); g != "" {
		t.Errorf("沒在等你：%q", g)
	}
}
