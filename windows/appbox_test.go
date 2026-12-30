package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	abID   = "11111111-aaaa-4bbb-8ccc-000000000001"
	abT0   = int64(1_800_000_000_000)
	abDone = `"lastAssistantUuid":"u2","postTurnSummary":{"status_category":"completed","summarizes_uuid":"u2"}`
	abAsk  = `"lastAssistantUuid":"u2","postTurnSummary":{"status_category":"blocked","asks_user":true,"summarizes_uuid":"u2"}`
)

func abWrite(t *testing.T, dir, name, cli string, edge int64, rest string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	body := fmt.Sprintf(`{"cliSessionId":%q,"title":"範例對話","lastTurnEdgeAt":%d,%s}`, cli, edge, rest)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	// 每次寫的時間都不一樣：同一瞬間寫兩次、大小又一樣時，程式會當成沒變
	abWrites++
	mod := time.Now().Add(time.Duration(abWrites) * time.Second)
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

var abWrites int

func TestAppBoxFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "acct", "org")
	a := NewAppBox(filepath.Join(root, "*", "*"))
	now := time.UnixMilli(abT0)
	a.now = func() time.Time { return now }
	check := func(what string, since int64, ask bool) {
		t.Helper()
		now = now.Add(time.Second)
		a.Poll([]string{abID})
		if g := a.Asking(abID, since); g != ask {
			t.Errorf("%s：asking=%v", what, g)
		}
	}
	check("沒有資料夾", 0, false)
	abWrite(t, dir, "local_1.json", abID, abT0, abAsk)
	abWrite(t, dir, "local_2.json", "22222222-aaaa-4bbb-8ccc-000000000002", abT0, abDone)
	check("在等你", abT0-5000, true)
	check("不知道何時送出", 0, true)
	check("對話檔還停在上一輪", abT0+1, false)
	if a.Asking("22222222-aaaa-4bbb-8ccc-000000000002", 0) || a.Asking("", 0) {
		t.Error("別的對話、空的 ID 不能跟著亮")
	}
	abWrite(t, dir, "local_3.json", abID, abT0, abDone)
	check("兩個檔一樣新、說法不同", 0, false)
	abWrite(t, dir, "local_3.json", abID, abT0-1000, abDone)
	check("以比較新的那個檔為準", 0, true)
	os.Remove(filepath.Join(dir, "local_3.json"))

	// 寫到一半：先留著上次的結果；一直讀不出來就不算
	p := filepath.Join(dir, "local_1.json")
	os.WriteFile(p, []byte(`{"cliSessionId":"1111`), 0o644)
	check("寫到一半", 0, true)
	check("寫到一半", 0, true)
	now = now.Add(abBadKeep)
	check("一直讀不出來", 0, false)
	abWrite(t, dir, "local_1.json", abID, abT0+9000, abAsk)
	check("寫完了", 0, true)
	os.WriteFile(p, []byte(strings.Replace(abAsk, "true", `"yes"`, 1)), 0o644)
	now = now.Add(abFullScan)
	check("剛變成看不懂的格式", 0, true)
	now = now.Add(abBadKeep)
	check("格式變了", 0, false)
	abWrite(t, dir, "local_1.json", abID, abT0+9000, abDone)
	check("一般完成", 0, false)
	abWrite(t, dir, "local_1.json", abID, abT0+9000, strings.Replace(abAsk, `"lastAssistantUuid":"u2"`, `"lastAssistantUuid":"u3-newer"`, 1))
	check("判斷的不是最後那則回答", 0, false)
	abWrite(t, dir, "local_1.json", abID, abT0+9000, `"answerBox":{"afterUuid":"u2","ask":"要做嗎？"},"lastAssistantUuid":"u2"`)
	check("只剩舊的方塊", 0, false)
	abWrite(t, dir, "local_1.json", abID, abT0+9000, abAsk+`,"isArchived":true`)
	check("封存了", 0, false)
	os.Remove(p)
	check("刪掉了", 0, false)
	os.WriteFile(p, make([]byte, abMaxFile+1), 0o644)
	check("太大的檔不讀", 0, false)

	// 執行中登入別的帳號：新資料夾在對話做完時馬上找得到
	abWrite(t, filepath.Join(root, "acct2", "org"), "local_9.json", abID, abT0, abAsk)
	check("還沒重找資料夾", 0, false)
	a.Refresh()
	check("做完時重找", 0, true)
}

type fakeBox map[string]bool

func (f fakeBox) Asking(id string, since int64) bool { return f[id] }

// 整條路：hook 事件 + App 的判斷 → 螢幕上的燈
type boxRig struct {
	t   *testing.T
	c   *ClaudeCode
	s   *State
	box fakeBox
	now time.Time
	app *Item // Claude App 畫面那一項（nil = 沒有）
}

func newBoxRig(t *testing.T, host string) *boxRig {
	r := &boxRig{t: t, c: NewClaudeCode(), s: NewState(), box: fakeBox{}, now: time.UnixMilli(abT0)}
	r.c.now = func() time.Time { return r.now }
	r.s.now = r.c.now
	r.c.appBox = r.box
	r.hook("UserPromptSubmit")
	r.c.sessions[abID].Host = host
	r.scan()
	r.now = r.now.Add(20 * time.Second)
	return r
}

func (r *boxRig) hook(name string) {
	r.t.Helper()
	if err := r.c.Handle([]byte(fmt.Sprintf(`{"session_id":%q,"cwd":"C:\\demo","hook_event_name":%q,"prompt":"hi"}`, abID, name))); err != nil {
		r.t.Fatal(err)
	}
}

func (r *boxRig) scan() []Item {
	list := r.c.Items()
	if r.app != nil {
		list = append(list, *r.app)
	}
	r.s.ApplyScan(list)
	return list
}

func (r *boxRig) want(what, cc string) {
	r.t.Helper()
	r.scan()
	got := map[string]string{"app": "idle"}
	for k, it := range r.s.items {
		st, _ := status(it, r.now.UnixMilli())
		if k == "app:claude" {
			got["app"] = st
		} else {
			got["cc"] = st
		}
	}
	if got["cc"] != cc || got["app"] != "idle" {
		r.t.Errorf("%s：Claude Code = %q（要 %q），App = %q", what, got["cc"], cc, got["app"])
	}
}

func TestAppBoxLight(t *testing.T) {
	r := newBoxRig(t, "claude-desktop")
	r.app = &Item{Key: "app:claude", AI: "claude", Gen: true, GenSince: abT0}
	r.scan()
	r.hook("Stop")
	r.box[abID] = true
	r.app = &Item{Key: "app:claude", AI: "claude", FinishedAt: r.now.UnixMilli()}
	r.want("App 說在等你", "review")
	fin := r.now.UnixMilli()
	r.now = r.now.Add(time.Minute)
	r.want("一直等", "review")
	if it := r.s.items["cc:11111111"]; !it.Asking || it.ReviewSince != fin {
		t.Errorf("等你回覆，從完成那時算起：%+v", it)
	}
	if n := len(r.s.TakeFinished()); n != 1 {
		t.Error("只算一次完成：", n)
	}

	// 你回答了 → 生成中 → 一般完成是綠燈
	r.app = nil
	r.hook("UserPromptSubmit")
	r.want("回答了", "working")
	r.now = r.now.Add(10 * time.Second)
	r.hook("Stop")
	r.box[abID] = false
	r.want("剛做完，等 App 寫檔", "working")
	r.now = r.now.Add(boxSettle)
	r.want("一般完成", "done")
	if n := len(r.s.TakeFinished()); n != 1 {
		t.Error("晚一點亮，還是只算一次完成：", n)
	}
}

func TestAppBoxEnds(t *testing.T) {
	ask := func() *boxRig {
		r := newBoxRig(t, "claude-desktop")
		r.hook("Stop")
		r.box[abID] = true
		r.want("在等你", "review")
		return r
	}
	r := ask()
	delete(r.box, abID)
	r.want("App 不等了，不要接著亮綠燈", "idle")

	r = ask()
	r.c.AckQuestions()
	r.s.Acknowledge()
	r.want("標為已讀", "idle")
	r.now = r.now.Add(time.Minute)
	r.want("已讀後不再亮", "idle")
	r.hook("UserPromptSubmit")
	r.want("下一輪", "working")
	r.now = r.now.Add(10 * time.Second)
	r.hook("Stop")
	r.want("下一輪又在等你", "review")

	r = ask()
	r.now = r.now.Add(15*time.Minute - time.Second)
	r.want("快 15 分鐘", "review")
	r.now = r.now.Add(2 * time.Second)
	r.want("15 分鐘沒動靜就熄", "")
}

// AIMonitor 重開：還在等你的照樣亮黃燈，標過已讀的不再亮
func TestAppBoxRestart(t *testing.T) {
	r := newBoxRig(t, "claude-desktop")
	store := filepath.Join(t.TempDir(), "cc.json")
	r.c.store = store
	r.hook("Stop")
	r.box[abID] = true
	r.want("在等你", "review")
	reopen := func() {
		c := NewClaudeCode()
		c.now, c.appBox = r.c.now, r.box
		c.Load(store)
		r.c, r.s = c, NewState()
		r.s.now = c.now
	}
	reopen()
	r.want("重開後還在等你", "review")
	r.c.AckQuestions()
	r.s.Acknowledge()
	reopen()
	r.want("標過已讀，重開後不再亮", "idle")
}

func TestAppBoxOnlyClaudeApp(t *testing.T) {
	for _, host := range []string{"orca", "cli"} {
		r := newBoxRig(t, host)
		r.hook("Stop")
		r.box[abID] = true
		if len(r.c.AppBoxIDs()) > 0 {
			t.Errorf("%q：不用讀 App 的檔案", host)
		}
		r.want(host+" 照舊是綠燈", "done")
	}
	r := newBoxRig(t, "claude-desktop")
	r.box[abID] = true
	if len(r.c.AppBoxIDs()) > 0 {
		t.Error("生成中不用讀檔")
	}
	r.want("生成中", "working")
	r.hook("StopFailure")
	r.want("出錯還是紅燈", "error")
}

// 第一輪一下就做完，還不知道在哪個程式裡跑：也要等 App，不能先亮綠燈
func TestAppBoxShortFirstTurn(t *testing.T) {
	r := newBoxRig(t, "")
	r.hook("Stop")
	r.want("App 還沒寫好", "working")
	r.box[abID] = true
	r.want("在等你", "review")
}

// 等 App 寫檔的 0.4 秒只影響畫面：完成次數、秒數、額度重讀都跟沒有這段等待時一樣
func TestAppBoxSettleOnlyDisplay(t *testing.T) {
	for _, next := range []string{"", "ack", "SessionEnd", "UserPromptSubmit", "interrupt"} {
		r := newBoxRig(t, "claude-desktop") // 生成 20 秒，但兩次掃描隔太久不算秒數，所以改成 1 秒
		r.now = time.UnixMilli(abT0 + 1000)
		r.hook("Stop")
		fin := r.s.ApplyScan(r.c.Items())
		if st := r.s.BuildFrame().St; st != "working" {
			t.Errorf("%q：等 App 時畫面先不換：%s", next, st)
		}
		r.now = r.now.Add(100 * time.Millisecond)
		want := "done"
		switch next {
		case "ack":
			r.c.AckQuestions()
			r.s.Acknowledge()
			r.box[abID] = true // 標為已讀之後 App 才寫好
			want = "idle"
		case "interrupt": // 又送一則，馬上按停止
			r.hook("UserPromptSubmit")
			fin = append(fin, r.s.ApplyScan(r.c.Items())...)
			r.now = r.now.Add(100 * time.Millisecond)
			p := filepath.Join(t.TempDir(), "demo.jsonl")
			os.WriteFile(p, []byte(`{"type":"user","message":{"content":"[Request interrupted by user]"}}`), 0o644)
			r.c.sessions[abID].Transcript = p
			want = "idle"
		case "SessionEnd":
			r.hook(next)
			want = "idle"
		case "UserPromptSubmit":
			r.hook(next)
			want = "working"
		}
		for i := 0; i < 3; i++ {
			fin = append(fin, r.s.ApplyScan(r.c.Items())...)
			r.now = r.now.Add(boxSettle)
		}
		if st := r.s.BuildFrame().St; st != want {
			t.Errorf("%q：最後是 %s，要 %s", next, st, want)
		}
		if n := r.s.TakeFinished(); len(n) != 1 || n[0].Dur != time.Second || len(fin) != 1 {
			t.Errorf("%q：完成 %v、額度重讀 %v", next, n, fin)
		}
	}
}

// Claude App 那一項晚幾秒才看到停止鈕消失：黃燈亮著、熄掉之後都不能多一顆綠燈
func TestAppBoxLateApp(t *testing.T) {
	for _, focused := range []bool{true, false} {
		for _, then := range []string{"wait", "ack", "gone"} {
			r := newBoxRig(t, "claude-desktop")
			r.app = &Item{Key: "app:claude", AI: "claude", Gen: true, GenSince: abT0, Focused: focused}
			r.scan()
			r.hook("Stop")
			r.box[abID] = true
			r.scan()
			r.now = r.now.Add(time.Second)
			want := "review"
			switch then {
			case "ack":
				r.c.AckQuestions()
				r.s.Acknowledge()
				want = "idle"
			case "gone":
				r.box[abID] = false
				want = "idle"
			}
			r.scan()
			r.now = r.now.Add(time.Second)
			r.app = &Item{Key: "app:claude", AI: "claude", FinishedAt: r.now.UnixMilli(), Focused: focused}
			r.want(fmt.Sprint(then, focused), want)
			r.now = r.now.Add(5 * time.Second)
			r.want(fmt.Sprint(then, focused, " 之後"), want)
			if n := len(r.s.TakeFinished()); n != 1 {
				t.Errorf("%s %v：完成算了 %d 次", then, focused, n)
			}
		}
	}
}

// AIMonitor 在這一輪中途才開（沒看到你送出訊息）：對話檔還停在上一輪的提問不能算
func TestAppBoxStartedMidTurn(t *testing.T) {
	dir := t.TempDir()
	a := NewAppBox(dir)
	abWrite(t, dir, "local_1.json", abID, abT0-20_000, abAsk)
	r := newBoxRig(t, "claude-desktop")
	r.c.appBox = a
	s := r.c.sessions[abID]
	s.Gen, s.PromptAt, s.GenSince = false, 0, 0
	r.now = time.UnixMilli(abT0)
	r.hook("PreToolUse")
	r.scan()
	r.now = r.now.Add(time.Second)
	r.hook("Stop")
	a.Poll(r.c.AppBoxIDs())
	r.scan()
	r.now = r.now.Add(boxSettle)
	r.want("上一輪的提問", "done")
	abWrite(t, dir, "local_1.json", abID, r.now.UnixMilli(), abAsk)
	a.Refresh()
	a.Poll(r.c.AppBoxIDs())
	r.want("這一輪的提問", "review")
}
