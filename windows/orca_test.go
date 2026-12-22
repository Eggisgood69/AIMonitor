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
	if o.Poll(false, true) != "orca.exe" {
		t.Fatal("剛切過來要馬上問")
	}
	if o.Poll(true, true) != "" {
		t.Fatal("還在問的時候不能再問一次")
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
		if err == nil || strings.Contains(err.Error(), "私人") || health != (i == 0) || o.Viewing(`C:\proj\中文專案`) {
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
