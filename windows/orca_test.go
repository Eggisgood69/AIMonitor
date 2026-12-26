package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 2026-12-22 實測的輸出格式（Orca 1.4.318），只留用得到的欄位；兩種斜線、中文路徑、一個資料夾兩個工作區都有
const orcaSample = `{"id":"x","ok":true,"result":{"worktrees":[
 {"path":"C:/proj/AIMonitor","isActive":false,"unread":false,"agents":[{"state":"working","prompt":"私人內容"}]},
 {"path":"C:/proj/AIMonitor/.claude/worktrees/fix","isActive":false},
 {"path":"C:\\proj\\中文專案","isActive":true},
 {"path":"C:\\proj\\Voron 0.2","isActive":false},
 {"path":"C:\\proj\\Voron 0.2","isActive":false}],"totalCount":5}}`

func orcaActivate(path string) []byte {
	var d map[string]any
	json.Unmarshal([]byte(orcaSample), &d)
	hit := false
	for _, w := range d["result"].(map[string]any)["worktrees"].([]any) {
		m := w.(map[string]any)
		m["isActive"] = !hit && orcaPath(m["path"].(string)) == orcaPath(path)
		hit = hit || m["isActive"].(bool)
	}
	b, _ := json.Marshal(d)
	return b
}

func TestOrcaViewing(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.Local)
	o := NewOrcaView()
	o.now = func() time.Time { return now }
	if o.Poll(true, true) != "" || o.Viewing(`C:\proj\中文專案`) {
		t.Fatal("Orca 不在前景：不能問、也不算在看")
	}
	o.SetForeground("orca.exe")
	if o.Poll(false, false) != "" {
		t.Fatal("沒有燈亮著就不用問")
	}
	if !o.IdleDue(false) {
		t.Fatal("剛切過來還沒問過：都待命也要問一次，主畫面才知道要跟哪一家")
	}
	if o.Poll(false, true) != "orca.exe" {
		t.Fatal("剛切過來要馬上問")
	}
	if o.Poll(true, true) != "" {
		t.Fatal("還在問的時候不能再問一次")
	}
	if o.IdleDue(false) {
		t.Fatal("都待命時不用一直問")
	}
	if changed, health, err := o.Apply("orca.exe", []byte(orcaSample), nil); !changed || health || err != nil {
		t.Fatal(changed, health, err)
	}
	for p, want := range map[string]bool{
		`C:\proj\中文專案`: true, `c:\Proj\中文專案\`: true, `C:/proj/中文專案/sub/dir`: true,
		`C:\proj\中文專案2`: false, `C:\proj\AIMonitor`: false, `C:\proj`: false, "": false,
	} {
		if o.Viewing(p) != want {
			t.Errorf("Viewing(%q) 應該是 %v", p, want)
		}
	}
	// 多久問一次
	now = now.Add(2 * time.Second)
	if o.Poll(true, false) != "" {
		t.Fatal("太快了")
	}
	now = now.Add(2 * time.Second)
	if o.Poll(false, true) != "" || o.Poll(true, false) == "" {
		t.Fatal("有綠燈等著看時 3 秒問一次，只有生成中時 6 秒")
	}
	// 都待命：隔一陣子問一次就好（在 Orca 裡換工作區、上次問失敗都靠這個）
	now = now.Add(orcaPollIdle - time.Second)
	if o.IdleDue(false) {
		t.Fatal("太快了")
	}
	if !o.IdleDue(true) || orcaPollBusy >= orcaFresh {
		t.Fatal("別家的燈亮著時，要在上次的結果過期前再問，不然主畫面會跳過去又跳回來")
	}
	now = now.Add(time.Second)
	if !o.IdleDue(false) {
		t.Fatal("要再問一次")
	}
	// 工作區一個包一個：算最裡面那個
	o.Apply("orca.exe", orcaActivate("C:/proj/AIMonitor"), nil)
	if !o.Viewing(`C:\proj\AIMonitor\windows`) || o.Viewing(`C:\proj\AIMonitor\.claude\worktrees\fix\windows`) {
		t.Fatal("裡面的工作區不是打開的那個")
	}
	o.Apply("orca.exe", orcaActivate(`C:\proj\Voron 0.2`), nil)
	if !o.Viewing(`C:\proj\Voron 0.2`) {
		t.Fatal("同一個資料夾有兩個工作區，其中一個打開著就算")
	}
	// 太久沒問到新的就不算
	now = now.Add(orcaFresh + time.Second)
	if o.Viewing(`C:\proj\Voron 0.2`) {
		t.Fatal("舊的結果不能一直用")
	}
	// 切走再切回來：之前的結果作廢
	o.Apply("orca.exe", []byte(orcaSample), nil)
	o.SetForeground("")
	if o.Viewing(`C:\proj\中文專案`) {
		t.Fatal("切到別的程式了")
	}
	o.SetForeground("orca.exe")
	if o.Viewing(`C:\proj\中文專案`) {
		t.Fatal("剛切回來、還沒問：不猜")
	}
}

// 問不到、格式變了：當作沒在看，紀錄只在變化時寫，錯誤訊息不能帶出對話內容
func TestOrcaFailure(t *testing.T) {
	o := NewOrcaView()
	o.SetForeground("orca.exe")
	o.Apply("orca.exe", []byte(orcaSample), nil)
	for i, c := range []struct {
		out string
		err error
	}{{"", errors.New("exit status 1")}, {"私人內容 not json", nil}, {`{"ok":false,"error":"私人內容"}`, nil}, {`{"ok":true,"result":{"worktrees":[{"path":"C:/a"}]}}`, nil}} {
		_, health, err := o.Apply("orca.exe", []byte(c.out), c.err)
		// 指令沒回答（第一個）：剛才的結果幾秒內還算數，主燈才不會跳走又跳回來；有回答但格式不對就馬上不用
		if err == nil || strings.Contains(err.Error(), "私人") || health != (i == 0) || o.Viewing(`C:\proj\中文專案`) != (i == 0) {
			t.Fatal(i, health, err)
		}
	}
	if _, health, err := o.Apply("orca.exe", []byte(orcaSample), nil); !health || err != nil || !o.Viewing(`C:\proj\中文專案`) {
		t.Fatal("恢復了要記一次")
	}
	// 問的時候切走了：結果不用
	o.SetForeground("")
	o.Apply("orca.exe", []byte(orcaSample), nil)
	o.SetForeground("orca.exe")
	if o.Viewing(`C:\proj\中文專案`) {
		t.Fatal("切走時問到的不能用")
	}
}

// 微軟的 MSI 編輯器也叫 Orca.exe：旁邊沒有 resources/bin/orca.exe 就不是
func TestOrcaCLI(t *testing.T) {
	exe := filepath.Join("apps", "orca", "Orca.exe")
	want := filepath.Join("apps", "orca", "resources", "bin", "orca.exe")
	if orcaCLI(exe, func(p string) bool { return p == want }) != want || orcaCLI(exe, func(string) bool { return false }) != "" || orcaCLI("", func(string) bool { return true }) != "" {
		t.Fatal("orcaCLI")
	}
}

// 對話在哪個程式裡跑（紀錄檔最後一則的 entrypoint）→ 要看誰在前景才算你正在看
func TestClaudeCodeHostFocus(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name, host     string
		term, orcaHere bool
		want, notInApp bool
	}{
		{"Orca 的對話、Orca 打開它", "orca", false, true, true, true},
		{"Orca 的對話、Orca 打開別的", "orca", false, false, false, true},
		{"Orca 的對話、前景是終端機", "orca", true, false, false, true},
		{"終端機的對話、前景是終端機", "cli", true, false, true, false},
		{"Orca 裡的終端機分頁", "cli", false, true, true, false},
		{"Claude App 的對話、Orca 打開同一個資料夾", "claude-desktop", false, true, false, false},
		{"不知道在哪、前景是終端機（跟以前一樣）", "", true, false, true, false},
	} {
		tr := filepath.Join(t.TempDir(), "s.jsonl")
		// 同一個對話先在 Claude App 跑過、之後換程式續聊：看最後一則；對話內容裡的同名字串不算
		body := `{"type":"user","entrypoint":"claude-desktop","message":{"content":"a"}}` + "\n"
		if tc.host != "" {
			body += `{"type":"assistant","entrypoint":"` + tc.host + `","message":{"content":"\"entrypoint\":\"cli\""}}` + "\n"
		} else {
			body = `{"type":"user","message":{"content":"a"}}` + "\n"
		}
		os.WriteFile(tr, []byte(body+`{"type":"summary","summary":"x"}`+"\n"), 0o644)
		c := NewClaudeCode()
		c.now = func() time.Time { return now }
		c.viewing = func(cwd string) bool { return tc.orcaHere && cwd == `C:\proj\x` }
		if tc.term {
			c.SetForeground("WindowsTerminal")
		} else {
			c.SetForeground("orca")
		}
		ev := func(cwd string) {
			b, _ := json.Marshal(map[string]string{"session_id": "s1", "hook_event_name": "UserPromptSubmit", "prompt": "hi", "cwd": cwd, "transcript_path": tr})
			if err := c.Handle(b); err != nil {
				t.Fatal(err)
			}
		}
		ev(`C:\proj\x`)
		ev(`C:\temp\somewhere`) // 中途 cd 到別處
		if it := c.Items()[0]; it.Focused != tc.want || it.notInApp != tc.notInApp {
			t.Errorf("%s：Focused=%v notInApp=%v", tc.name, it.Focused, it.notInApp)
		}
	}
}

// 在 Orca 裡看著完成：綠燈 8 秒就熄；別的工作區完成的一直亮，切過去看才熄
func TestOrcaDoneLight(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	s := NewState()
	s.now = clock
	c := NewClaudeCode()
	c.now = clock
	open := `C:\proj\a`
	c.viewing = func(cwd string) bool { return cwd == open }
	ev := func(id, name, cwd string) {
		b, _ := json.Marshal(map[string]string{"session_id": id, "hook_event_name": name, "prompt": "hi", "cwd": cwd})
		c.Handle(b)
	}
	step := func(d time.Duration) { now = now.Add(d); s.ApplyScan(c.Items()) }
	ev("aaaa", "UserPromptSubmit", `C:\proj\a`)
	ev("bbbb", "UserPromptSubmit", `C:\proj\b`)
	step(time.Second)
	ev("aaaa", "Stop", `C:\proj\a`)
	ev("bbbb", "Stop", `C:\proj\b`)
	step(time.Second)
	if l := s.Lights(); l != "cc:aaaa=done* cc:bbbb=done" {
		t.Fatal(l)
	}
	step(9 * time.Second)
	if l := s.Lights(); l != "cc:bbbb=done" {
		t.Fatal("看著完成的 8 秒後要熄、沒看到的要留著：", l)
	}
	open = `C:\proj\b`
	step(time.Second)
	step(9 * time.Second)
	if l := s.Lights(); l != "" {
		t.Fatal("切過去看了要熄：", l)
	}
}

// 指令一直沒回答：之前的結果到期就不算，不會一直當作在看；也不會每秒重問
func TestOrcaNoAnswerExpires(t *testing.T) {
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.Local)
	o := NewOrcaView()
	o.now = func() time.Time { return now }
	o.SetForeground("orca.exe")
	o.Poll(true, false)
	o.Apply("orca.exe", []byte(orcaSample), nil)
	asked := 0
	for i := 0; i < 30; i++ {
		now = now.Add(time.Second)
		if o.Poll(true, false) != "" {
			asked++
			o.Apply("orca.exe", nil, errors.New("timeout"))
		}
		if o.Viewing(`C:\proj\中文專案`) != (i < 9) {
			t.Fatalf("第 %d 秒：Viewing=%v", i+1, o.Viewing(`C:\proj\中文專案`))
		}
	}
	if asked > 16 {
		t.Fatalf("問太多次：%d", asked)
	}
}

// Orca 裡的 Google CLI（欄位照 Orca 原始碼 RuntimeWorktreeAgentRow）
func TestOrcaGoogleCLI(t *testing.T) {
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.Local)
	clock := func() time.Time { return now }
	o, s := NewOrcaView(), NewState()
	o.now, s.now = clock, clock
	rows := map[string]map[string]any{}
	set := func(pane, typ, state string, extra map[string]any) {
		m := map[string]any{"paneKey": pane, "agentType": typ, "state": state, "stateStartedAt": now.UnixMilli(), "updatedAt": now.UnixMilli(), "prompt": "私人內容"}
		for k, v := range extra {
			m[k] = v
		}
		rows[pane] = m
	}
	step := func(d time.Duration) string {
		now = now.Add(d)
		var list []any
		for _, r := range rows {
			list = append(list, r)
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"worktrees": []any{
			map[string]any{"path": `C:\proj\a`, "isActive": true, "agents": list}}}})
		if _, _, err := o.Apply("orca.exe", b, nil); err != nil {
			t.Fatal(err)
		}
		s.ApplyScan(o.Items())
		return s.Lights()
	}
	want := func(name, got, w string) {
		t.Helper()
		if got != w {
			t.Fatalf("%s：應該是 %q，得到 %q", name, w, got)
		}
	}
	// Orca 在背景。啟動前就做完的不亮；Claude / Codex 有自己的來源，不能重複
	set("tab:aaaa1111", "antigravity", "done", nil)
	set("tab:cccc1111", "claude", "working", nil)
	set("tab:dddd1111", "codex", "working", nil)
	want("舊的完成", step(time.Second), "")
	set("tab:aaaa1111", "antigravity", "working", nil)
	want("生成中", step(time.Second), "or:aaaa1111=working")
	if f := s.BuildFrame(); f.AI != "gemini" || f.St != "working" || len(f.O) != 0 {
		t.Fatalf("主燈：%+v", f)
	}
	set("tab:aaaa1111", "antigravity", "waiting", nil)
	want("等你允許", step(time.Second), "or:aaaa1111=review")
	set("tab:aaaa1111", "antigravity", "working", nil)
	step(time.Second)
	set("tab:aaaa1111", "antigravity", "done", nil)
	want("背景完成", step(time.Second), "or:aaaa1111=done")
	want("沒看就一直亮", step(time.Minute), "or:aaaa1111=done")
	// 切到 Orca、那個工作區打開著：8 秒後熄
	o.SetForeground("orca.exe")
	want("看到了", step(time.Second), "or:aaaa1111=done*")
	want("看過就熄", step(9*time.Second), "")
	o.SetForeground("")
	// 你中斷的不算完成；出錯亮紅燈；只剩背景指令在跑 = 回答完了
	work := func() { set("tab:aaaa1111", "antigravity", "working", nil); step(time.Second) }
	work()
	set("tab:aaaa1111", "antigravity", "done", map[string]any{"interrupted": true})
	want("中斷", step(time.Second), "")
	work()
	set("tab:aaaa1111", "antigravity", "done", map[string]any{"mainAgent": map[string]any{"state": "done", "outcome": "failure"}})
	want("出錯", step(time.Second), "or:aaaa1111=error")
	work()
	set("tab:aaaa1111", "antigravity", "working", map[string]any{"workingMode": "monitoring"})
	want("背景指令", step(time.Second), "or:aaaa1111=done")
	s.Acknowledge()
	// 太久沒更新、Orca 重開後讀回來的：不知道，不亮
	set("tab:bbbb1111", "gemini", "working", map[string]any{"restoredUnconfirmed": true})
	want("重開後讀回來的", step(time.Second), "")
	set("tab:bbbb1111", "gemini", "working", nil)
	want("Gemini CLI", step(time.Second), "or:bbbb1111=working")
	want("半小時沒更新", step(31*time.Minute), "")
	// 問不到太久：熄掉，但不能忘記它
	set("tab:bbbb1111", "gemini", "working", nil)
	step(time.Second)
	now = now.Add(orcaGoogleFresh + time.Second)
	s.ApplyScan(o.Items())
	want("問不到", s.Lights(), "")
	if len(o.Items()) != 2 {
		t.Fatal("項目要留著（待命）")
	}
	if !o.Gone() || len(o.Items()) != 0 || o.Gone() {
		t.Fatal("Orca 關掉：全部拿掉")
	}
	for _, d := range s.TakeFinished() {
		if d.AI != "gemini" {
			t.Fatal(d)
		}
	}
}

// 多久為了 Google CLI 問一次；agents 格式變了不影響「正在看哪個工作區」
func TestOrcaGooglePoll(t *testing.T) {
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.Local)
	o := NewOrcaView()
	o.now = func() time.Time { return now }
	if !o.PollGoogle() || o.PollGoogle() {
		t.Fatal("第一次要問，還在問的時候不能再問")
	}
	o.Gone()
	now = now.Add(orcaPollGoogle)
	if o.PollGoogle() {
		t.Fatal("背景、沒有在跑的：15 秒一次")
	}
	o.SetForeground("orca.exe")
	if !o.PollGoogle() {
		t.Fatal("前景：6 秒一次")
	}
	_, _, err := o.Apply("orca.exe", []byte(`{"ok":true,"result":{"worktrees":[{"path":"C:/a","isActive":true,"agents":{"new":"format"}}]}}`), nil)
	if err != nil || !o.Viewing("C:/a") || len(o.Items()) != 0 {
		t.Fatal(err)
	}
}

// 在 Orca 裡按停止：Orca 會直接結束那個對話（SessionEnd），再送訊息時用同一個 id 續聊（2026-12-26 實機紀錄）。
// 同一個工作區有閒置的 Codex 時，主畫面不能跳過去再跳回來
func TestOrcaStopKeepsClaude(t *testing.T) {
	for _, seen := range []bool{false, true} { // seen：SessionEnd 之前先從紀錄檔看到「中斷」了
		now := time.Date(2026, 12, 26, 13, 23, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		c, s := NewClaudeCode(), NewState()
		c.now, s.now = clock, clock
		c.viewing = func(string) bool { return true }
		tr := filepath.Join(t.TempDir(), "t.jsonl")
		cx := Item{Key: "cx:a", AI: "chatgpt", Focused: true} // 你在同一個工作區開過、沒跑完過的 Codex
		ev := func(name string) {
			b, _ := json.Marshal(map[string]string{"session_id": "s1", "hook_event_name": name, "prompt": "hi", "cwd": `C:\proj\x`, "transcript_path": tr, "reason": "other"})
			if err := c.Handle(b); err != nil {
				t.Fatal(err)
			}
		}
		step := func(d time.Duration, want string) {
			t.Helper()
			now = now.Add(d)
			s.ApplyScan(append(c.Items(), cx))
			if f := s.BuildFrame(); f.AI+" "+f.St != want {
				t.Fatalf("seen=%v：應該是 %s，得到 %s %s", seen, want, f.AI, f.St)
			}
		}
		ev("UserPromptSubmit")
		step(time.Second, "claude working")
		line := `{"type":"user","entrypoint":"orca","message":{"content":"hi"}}`
		if seen {
			line = `{"type":"user","entrypoint":"orca","timestamp":"` + now.Add(time.Second).Format(time.RFC3339Nano) + `","message":{"content":"[Request interrupted by user]"}}`
		}
		os.WriteFile(tr, []byte(line+"\n"), 0o644)
		if seen {
			step(3*time.Second, "claude idle")
		}
		ev("SessionEnd")
		for i := 0; i < 60; i++ {
			step(time.Second, "claude idle")
		}
		if len(s.TakeFinished()) != 0 {
			t.Fatal("你自己停的不算完成")
		}
		ev("UserPromptSubmit")
		step(0, "claude working")
		os.WriteFile(tr, []byte(`{"type":"user","entrypoint":"orca","message":{"content":"再寫一次"}}`+"\n"), 0o644)
		step(2*time.Second, "claude working")
		ev("Stop")
		step(time.Second, "claude done")
		if d := s.TakeFinished(); len(d) != 1 || d[0].Dur != 3*time.Second {
			t.Fatal("統計只算這一輪，不含停掉的那一輪：", d)
		}
		ev("SessionEnd") // 做完之後馬上關掉的對話照舊拿掉（seen：停止是上一輪的事，不能算到這一輪）
		if it := c.Items(); len(it) != 1 || !it[0].quiet || it[0].FinishedAt != 0 {
			t.Fatal("結束的對話不能再亮燈，只記得你在這裡用過 Claude：", it)
		}
	}
}

// 只有「在 Orca 裡停止」留著；其他的 SessionEnd 照舊馬上拿掉
func TestSessionEndRemoves(t *testing.T) {
	for _, tc := range []struct {
		name, host, reason string
		ask, keep, quiet   bool // quiet：拿掉，只記得這裡用過 Claude（不亮燈、不列在清單）
	}{
		{"Orca 按停止", "orca", "other", false, true, false},
		{"Orca 裡 /clear", "orca", "clear", false, false, false},
		{"終端機生成中直接關掉", "cli", "other", false, false, false},
		{"Claude App", "claude-desktop", "other", false, false, false},
		{"不知道在哪裡跑", "", "", false, false, false},
		{"問完問題、對話被收掉", "orca", "other", true, false, true},
	} {
		c := NewClaudeCode()
		tr := filepath.Join(t.TempDir(), "t.jsonl")
		os.WriteFile(tr, []byte(`{"type":"user","entrypoint":"`+tc.host+`","message":{"content":"hi"}}`+"\n"), 0o644)
		ev := func(m map[string]any) {
			m["session_id"], m["cwd"], m["transcript_path"] = "s1", `C:\proj\x`, tr
			b, _ := json.Marshal(m)
			if err := c.Handle(b); err != nil {
				t.Fatal(err)
			}
		}
		ev(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "hi"})
		if tc.ask {
			ev(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "mcp__x__wrap_up", "tool_input": map[string]string{"ask": "要嗎？"}})
			ev(map[string]any{"hook_event_name": "Stop"})
			if !c.Items()[0].Review {
				t.Fatal("等你回答")
			}
		}
		ev(map[string]any{"hook_event_name": "SessionEnd", "reason": tc.reason})
		if it := c.Items(); (len(it) == 1) != (tc.keep || tc.quiet) || len(it) == 1 && (it[0].quiet != tc.quiet || it[0].Gen || it[0].Review || it[0].FinishedAt != 0) {
			t.Errorf("%s：%+v", tc.name, it)
		}
	}
}

// Claude 待命很久（15 分鐘沒動靜就忘掉，Orca 約 30 分鐘也會自己收掉對話）：同一個工作區開過 Codex 時主畫面不能自己跳過去。
// 綠燈照舊 15 分鐘就熄（使用者要的），也不多列一個對話
func TestForgottenClaudeKeepsMain(t *testing.T) {
	for _, viewed := range []bool{true, false} { // false：做完了你一直沒去看
		now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		c, s := NewClaudeCode(), NewState()
		c.now, s.now = clock, clock
		c.viewing = func(string) bool { return viewed }
		tr := filepath.Join(t.TempDir(), "t.jsonl")
		os.WriteFile(tr, []byte(`{"type":"user","entrypoint":"orca","message":{"content":"hi"}}`+"\n"), 0o644)
		ev := func(name string) {
			b, _ := json.Marshal(map[string]string{"session_id": "s1", "hook_event_name": name, "prompt": "hi", "cwd": `C:\proj\x`, "transcript_path": tr, "reason": "other"})
			if err := c.Handle(b); err != nil {
				t.Fatal(err)
			}
		}
		cx := Item{Key: "cx:a", AI: "chatgpt", FinishedAt: ms(now) - 3600_000} // 一小時前在這裡用過 Codex
		scan := func(d time.Duration) Frame {
			now = now.Add(d)
			x := cx
			x.Focused = viewed
			s.ApplyScan(append(c.Items(), x))
			return s.BuildFrame()
		}
		ev("UserPromptSubmit")
		scan(time.Second)
		ev("Stop")
		for i := 1; i <= 3600; i++ {
			if i == 1800 {
				ev("SessionEnd")
			}
			f := scan(time.Second)
			if f.AI != "claude" {
				t.Fatalf("viewed=%v 第 %d 秒跳到 %s", viewed, i, f.AI)
			}
			if lit := f.St == "done"; !viewed && lit != (i <= 900) || viewed && lit != (i <= 8) {
				t.Fatalf("viewed=%v 第 %d 秒：%s", viewed, i, f.St)
			}
		}
		if n := len(s.Snapshot()); n != 1 {
			t.Fatal("忘掉的對話不列在設定視窗：", n)
		}
		if n, _ := c.Status(); n != 0 || !s.HasCLI() {
			t.Fatal(n)
		}
		viewed = true
		if f := scan(time.Second); f.AI != "claude" {
			t.Fatal("回到這個工作區：最近用的是 Claude，得到", f.AI)
		}
		// 在這裡用了 Codex 就換過去，做完也留在它
		cx.Gen, cx.GenSince = true, ms(now)
		if f := scan(time.Second); f.AI != "chatgpt" || f.St != "working" {
			t.Fatalf("%+v", f)
		}
		cx.Gen, cx.FinishedAt = false, ms(now)
		for i := 0; i < 20; i++ {
			if f := scan(time.Second); f.AI != "chatgpt" {
				t.Fatal("剛用過 Codex，不能跳回 Claude")
			}
		}
		now = now.Add(ccQuietKeep)
		if len(c.Items()) != 0 {
			t.Fatal("太久沒用要忘掉")
		}
	}
}

// 遠端主機的時鐘快一小時：早就做完的那一個，「最近用過」的時間不能每次掃描都變成現在
func TestOrcaFutureClock(t *testing.T) {
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	o := NewOrcaView()
	o.now = func() time.Time { return now }
	a := orcaAgent{pane: "p1", path: "c:/a", state: "done", since: now.Add(time.Hour).UnixMilli()}
	first := now.UnixMilli()
	for i := 0; i < 3; i++ {
		o.mu.Lock()
		o.runsLocked([]orcaAgent{a})
		o.mu.Unlock()
		if it := o.Items(); len(it) != 1 || it[0].usedAt != first {
			t.Fatalf("第 %d 次：%+v，應該是 %d", i, it, first)
		}
		now = now.Add(time.Minute)
	}
	a.state, a.since = "working", a.since+1000 // 真的又開始用了
	o.runsLocked([]orcaAgent{a})
	if it := o.Items(); it[0].usedAt != now.UnixMilli() {
		t.Fatal(it[0].usedAt)
	}
}

// 第一次看到就已經做完、又沒說什麼時候做完的：不知道多久以前，不能當成剛用過
func TestOrcaUnknownTime(t *testing.T) {
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	o := NewOrcaView()
	o.now = func() time.Time { return now }
	a := orcaAgent{pane: "p1", path: "c:/a", state: "done"}
	for i := 0; i < 3; i++ {
		o.runsLocked([]orcaAgent{a})
		if it := o.Items(); it[0].usedAt != 0 {
			t.Fatal(it[0].usedAt)
		}
		now = now.Add(time.Minute)
	}
	a.state = "working"
	o.runsLocked([]orcaAgent{a})
	started := now.UnixMilli()
	now = now.Add(time.Minute)
	o.runsLocked([]orcaAgent{a})
	if it := o.Items(); it[0].usedAt != started {
		t.Fatal(it[0].usedAt, started)
	}
}
