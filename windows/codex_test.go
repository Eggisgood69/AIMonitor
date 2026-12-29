package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type cxFixture struct {
	t    *testing.T
	c    *Codex
	now  *time.Time
	path string
}

func newCxFixture(t *testing.T, id, originator, source string) *cxFixture {
	now := time.Date(2026, 11, 7, 15, 21, 0, 0, time.Local)
	dir := t.TempDir()
	day := filepath.Join(dir, "2026", "11", "07")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &cxFixture{t: t, c: NewCodex(dir), now: &now, path: filepath.Join(day, "rollout-2026-11-07T15-20-00-"+id+".jsonl")}
	f.c.now = func() time.Time { return *f.now }
	f.write(fmt.Sprintf(`{"timestamp":"%s","type":"session_meta","payload":{"id":"%s","cwd":"C:\\proj\\Demo","originator":"%s","source":%s,"base_instructions":{"text":"%s"}}}`,
		now.UTC().Format(time.RFC3339Nano), id, originator, source, strings.Repeat("x", 100<<10)))
	return f
}

func (f *cxFixture) write(line string) {
	fh, err := os.OpenFile(f.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		f.t.Fatal(err)
	}
	fh.WriteString(line + "\n")
	fh.Close()
	os.Chtimes(f.path, *f.now, *f.now)
}

func (f *cxFixture) event(kind string) {
	f.write(fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"%s","turn_id":"t1"}}`, f.now.UTC().Format(time.RFC3339Nano), kind))
}

func (f *cxFixture) step(d time.Duration) { *f.now = f.now.Add(d) }

func (f *cxFixture) merge(ui ...Item) []Item {
	f.c.listAt = time.Time{} // 測試裡每次都重新列資料夾
	return f.c.Merge(ui)
}

func findKey(list []Item, prefix string) *Item {
	for i := range list {
		if strings.HasPrefix(list[i].Key, prefix) {
			return &list[i]
		}
	}
	return nil
}

const cxID = "01a1b4e1-0000-7000-8000-000000000001"

// 開始 → 完成 → 中斷不算完成；長的 session_meta（超過緩衝區）也讀得到
func TestCodexTurns(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	if it := findKey(f.merge(), "cx:"); it != nil {
		t.Fatalf("還沒開始就有項目：%+v", it)
	}
	f.event("task_started")
	it := findKey(f.merge(), "cx:")
	if it == nil || !it.Gen || it.Key != "cx:00000001" || it.AI != "chatgpt" || it.Buttons[0] != "Codex · Demo" {
		t.Fatalf("開始後：%+v", it)
	}
	f.step(15 * time.Second)
	f.event("task_complete")
	it = findKey(f.merge(), "cx:")
	if it.Gen || it.FinishedAt != f.now.UnixMilli() {
		t.Fatalf("完成後：%+v", it)
	}
	f.step(10 * time.Second)
	f.event("task_started")
	f.merge()
	f.step(3 * time.Second)
	f.event("turn_aborted")
	fin := it.FinishedAt
	it = findKey(f.merge(), "cx:")
	if it.Gen || it.FinishedAt != fin {
		t.Fatalf("中斷不該算完成：%+v", it)
	}
}

// 寫到一半的行要等寫完才處理
func TestCodexPartialLine(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	line := fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"task_started"}}`, f.now.UTC().Format(time.RFC3339Nano))
	// 檔案時間要跟測試的「現在」一致（不然在 UTC 的機器上會被當成很久沒動靜）
	fh, _ := os.OpenFile(f.path, os.O_APPEND|os.O_WRONLY, 0o644)
	fh.WriteString(line[:20])
	fh.Close()
	os.Chtimes(f.path, *f.now, *f.now)
	if it := findKey(f.merge(), "cx:"); it != nil {
		t.Fatalf("半行不該處理：%+v", it)
	}
	fh, _ = os.OpenFile(f.path, os.O_APPEND|os.O_WRONLY, 0o644)
	fh.WriteString(line[20:] + "\n")
	fh.Close()
	os.Chtimes(f.path, f.now.Add(time.Second), f.now.Add(time.Second))
	if it := findKey(f.merge(), "cx:"); it == nil || !it.Gen {
		t.Fatalf("整行寫完後：%+v", it)
	}
}

// 子代理的紀錄不亮燈
func TestCodexSubagent(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `{"subagent":{"other":"guardian"}}`)
	f.event("task_started")
	if it := findKey(f.merge(), "cx:"); it != nil {
		t.Fatalf("子代理不該有項目：%+v", it)
	}
}

// 很久沒寫紀錄的生成中：當作已經結束（不亮完成）
func TestCodexStale(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	f.event("task_started")
	f.merge()
	f.step(cxStale + time.Minute)
	it := findKey(f.merge(), "cx:")
	if it == nil || it.Gen || it.FinishedAt != 0 {
		t.Fatalf("太久沒動靜：%+v", it)
	}
}

// Codex App 26.12：寫紀錄時檔案修改時間停在建立那一刻（大小照樣變大）。
// 建立一小時後續聊：要亮呼吸燈、不能被 cxStale 當成很久沒寫；之後真的很久沒寫才結束
func TestCodexMtimeStuck(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	created := *f.now
	stuck := func(kind string) {
		f.event(kind)
		os.Chtimes(f.path, created, created)
	}
	stuck("task_started")
	f.merge()
	f.step(time.Minute)
	stuck("task_complete")
	f.merge()
	f.step(time.Hour)
	stuck("task_started")
	if it := findKey(f.merge(), "cx:"); it == nil || !it.Gen {
		t.Fatalf("修改時間沒變也要算生成中：%+v", it)
	}
	f.step(10 * time.Second)
	if it := findKey(f.merge(), "cx:"); it == nil || !it.Gen {
		t.Fatalf("下一次掃描還是生成中：%+v", it)
	}
	f.step(cxStale + time.Minute)
	if it := findKey(f.merge(), "cx:"); it == nil || it.Gen {
		t.Fatalf("真的很久沒寫要結束：%+v", it)
	}
}

// 修改時間不變的舊對話（四天前建立）續聊：靠大小變了找到
func TestCodexResumeOldThreadMtimeStuck(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	old := filepath.Join(filepath.Dir(filepath.Dir(f.path)), "03")
	os.MkdirAll(old, 0o755)
	np := filepath.Join(old, filepath.Base(f.path))
	if err := os.Rename(f.path, np); err != nil {
		t.Fatal(err)
	}
	f.path = np
	ago := f.now.AddDate(0, 0, -4)
	os.Chtimes(f.path, ago, ago)
	f.c = NewCodex(filepath.Dir(filepath.Dir(filepath.Dir(old))))
	f.c.now = func() time.Time { return *f.now }
	if it := findKey(f.merge(), "cx:"); it != nil {
		t.Fatalf("還沒續聊：%+v", it)
	}
	f.step(cxOldEvery)
	f.event("task_started")
	os.Chtimes(f.path, ago, ago)
	it := findKey(f.merge(), "cx:")
	if it == nil || !it.Gen {
		t.Fatalf("大小變了應該找到、是生成中：%+v", it)
	}
	f.step(time.Second)
	f.event("task_complete")
	os.Chtimes(f.path, ago, ago)
	if it := findKey(f.merge(), "cx:"); it == nil || it.Gen || it.FinishedAt == 0 {
		t.Fatalf("應該完成：%+v", it)
	}
}

// 大的舊紀錄只讀最後一段：最後是完成 → 舊的完成（狀態不是生成中）
func TestCodexTail(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	for i := 0; i < 400; i++ {
		f.write(fmt.Sprintf(`{"timestamp":"%s","type":"response_item","payload":{"type":"message","text":"%s"}}`, f.now.UTC().Format(time.RFC3339Nano), strings.Repeat("y", 1000)))
	}
	f.event("task_started")
	f.step(time.Second)
	f.event("task_complete")
	it := findKey(f.merge(), "cx:")
	if it == nil || it.Gen || it.FinishedAt == 0 {
		t.Fatalf("讀尾段：%+v", it)
	}
}

// ChatGPT App 畫面上同時開始的對話：配成同一個，只留紀錄這項；視窗關掉後畫面一直說生成中也不影響
func TestCodexPairWithApp(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	f.event("task_started")
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, Gen: true, GenSince: f.now.UnixMilli() + 800, View: "範例對話"}
	out := f.merge(ui)
	if findKey(out, "app:chatgpt") != nil {
		t.Fatalf("配對後不該再送畫面那項：%+v", out)
	}
	if it := findKey(out, "cx:"); it == nil || !it.Gen || !it.Focused {
		t.Fatalf("紀錄這項要借用正在看：%+v", it)
	}
	// 切到別的對話：畫面上變成背景項目（同一個標題），還是同一個
	f.step(4 * time.Second)
	other := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, View: "別的對話"}
	bg := Item{Key: "app:chatgpt:bg:範例對話", AI: "chatgpt", Gen: true, GenSince: f.now.UnixMilli()}
	out = f.merge(other, bg)
	if findKey(out, "app:chatgpt:bg:") != nil || findKey(out, "app:chatgpt") == nil {
		t.Fatalf("背景項目要併掉、別的對話照舊：%+v", out)
	}
	if it := findKey(out, "cx:"); it.Focused {
		t.Fatalf("切走後不是正在看：%+v", it)
	}
	// 等你核准：紀錄沒有這個事件，借畫面的待核准
	bg.Review, bg.ReviewSince = true, f.now.UnixMilli()
	if it := findKey(f.merge(other, bg), "cx:"); !it.Review {
		t.Fatalf("要借畫面的待核准：%+v", it)
	}
	// 關掉視窗：畫面停在生成中，紀錄說完成了 → 完成
	bg.Review = false
	f.step(10 * time.Second)
	f.event("task_complete")
	out = f.merge(bg)
	if it := findKey(out, "cx:"); it.Gen || it.FinishedAt == 0 || findKey(out, "app:chatgpt:bg:") != nil {
		t.Fatalf("紀錄完成要蓋過停住的畫面：%+v", out)
	}
	// 點開那個對話：正在看
	ui = Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, View: "範例對話"}
	if it := findKey(f.merge(ui), "cx:"); !it.Focused {
		t.Fatalf("點開後要算正在看：%+v", it)
	}
}

// 新對話：紀錄晚幾秒才出現、來源是 codex_work_desktop、生成到一半標題從第一句話換成自動產生的標題（2026-11 實測亮了兩個燈）
func TestCodexPairRenamed(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	f.event("task_started")
	start := f.now.UnixMilli()
	f.step(4 * time.Second)
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, Gen: true, GenSince: start + 300, View: "讀一下 windows/state.go"}
	if out := f.merge(ui); findKey(out, "app:chatgpt") != nil {
		t.Fatalf("要配對：%+v", out)
	}
	f.step(5 * time.Second)
	ui.View = "說明 rank 規則"
	if out := f.merge(ui); findKey(out, "app:chatgpt") != nil {
		t.Fatalf("改標題後還是同一個：%+v", out)
	}
	// 之後切到背景：用新標題
	f.step(5 * time.Second)
	bg := Item{Key: "app:chatgpt:bg:說明 rank 規則", AI: "chatgpt", Gen: true, GenSince: f.now.UnixMilli()}
	other := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, View: "別的對話", GenSince: start + 300}
	out := f.merge(other, bg)
	if findKey(out, "app:chatgpt:bg:") != nil || findKey(out, "app:chatgpt") == nil {
		t.Fatalf("背景項目要併掉、停下來的別的對話不能被舊的生成誤認：%+v", out)
	}
}

func (f *cxFixture) raw(typ, payload string) {
	f.write(fmt.Sprintf(`{"timestamp":"%s","type":"%s","payload":%s}`, f.now.UTC().Format(time.RFC3339Nano), typ, payload))
}

// 等你核准：「要求核准」模式下，要求權限的呼叫還沒有結果 → 黃燈；視窗看得到時以畫面為準
func TestCodexLogReview(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	f.event("task_started")
	f.raw("turn_context", `{"turn_id":"t1","approval_policy":"on-request","approvals_reviewer":"user"}`)
	f.raw("response_item", `{"type":"custom_tool_call","call_id":"c1","name":"exec","input":"text(await tools.request_permissions({permissions:{network:{enabled:true}},reason:\"下載\"}))"}`)
	if it := findKey(f.merge(), "cx:"); it.Review {
		t.Fatalf("剛送出不算（可能馬上就有結果）：%+v", it)
	}
	f.step(2 * time.Second)
	it := findKey(f.merge(), "cx:")
	if !it.Review || it.ReviewSince != f.now.Add(-2*time.Second).UnixMilli() {
		t.Fatalf("沒有結果要亮黃燈：%+v", it)
	}
	// 視窗看得到、畫面上沒有待核准：以畫面為準
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, Gen: true, GenSince: f.now.UnixMilli() - 2000, View: "下載"}
	if it := findKey(f.merge(ui), "cx:"); it.Review {
		t.Fatalf("看得到畫面時以畫面為準：%+v", it)
	}
	ui.Hidden, ui.Focused = true, false
	if it := findKey(f.merge(ui), "cx:"); !it.Review {
		t.Fatalf("視窗關掉時用紀錄：%+v", it)
	}
	f.raw("response_item", `{"type":"custom_tool_call_output","call_id":"c1","output":"ok"}`)
	if it := findKey(f.merge(ui), "cx:"); it.Review || !it.Gen {
		t.Fatalf("有結果後回到生成中：%+v", it)
	}
	// 沙箱外執行指令（function_call 的寫法）也算；「代我核准」模式不算
	f.raw("response_item", `{"type":"function_call","call_id":"c2","name":"shell","arguments":"{\"cmd\":\"go test\",\"sandbox_permissions\":\"require_escalated\"}"}`)
	f.step(2 * time.Second)
	if it := findKey(f.merge(ui), "cx:"); !it.Review {
		t.Fatalf("沙箱外執行要算：%+v", it)
	}
	f.raw("turn_context", `{"turn_id":"t2","approval_policy":"on-request","approvals_reviewer":"auto_review"}`)
	if it := findKey(f.merge(ui), "cx:"); it.Review {
		t.Fatalf("代我核准不算：%+v", it)
	}
	// 一般工具呼叫不算
	f.raw("turn_context", `{"turn_id":"t3","approval_policy":"on-request","approvals_reviewer":"user"}`)
	f.event("task_complete")
	f.step(time.Second)
	f.event("task_started")
	f.raw("response_item", `{"type":"custom_tool_call","call_id":"c3","name":"exec","input":"text(await tools.exec_command({cmd:\"go build\"}))"}`)
	f.step(5 * time.Second)
	if it := findKey(f.merge(ui), "cx:"); it.Review {
		t.Fatalf("一般指令不算：%+v", it)
	}
}

// AIMonitor 重開時正在生成：開始時間對不上，但兩邊都只有一個 → 同一個
func TestCodexPairAfterRestart(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	f.event("task_started")
	f.step(5 * time.Minute)
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, Gen: true, GenSince: f.now.UnixMilli(), View: "範例對話"}
	if out := f.merge(ui); findKey(out, "app:chatgpt") != nil {
		t.Fatalf("只有一對時要配對：%+v", out)
	}
}

// 聊天模式（不寫紀錄）或開始時間對不上：畫面項目照舊
func TestCodexNoPair(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	f.event("task_started")
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, Gen: true, GenSince: f.now.UnixMilli() + 20000, View: "聊天"}
	bg := Item{Key: "app:chatgpt:bg:另一個", AI: "chatgpt", Gen: true, GenSince: f.now.UnixMilli() + 20000}
	out := f.merge(ui, bg)
	if findKey(out, "app:chatgpt") == nil || findKey(out, "cx:") == nil {
		t.Fatalf("時間對不上、又有兩個可能時不該配對：%+v", out)
	}
	// Codex CLI（不是 ChatGPT App）不跟畫面配對
	g := newCxFixture(t, cxID, "codex_cli_rs", `"cli"`)
	g.event("task_started")
	ui.GenSince = g.now.UnixMilli()
	if out := g.merge(ui); findKey(out, "app:chatgpt") == nil {
		t.Fatalf("CLI 不該跟 App 配對：%+v", out)
	}
}

// 經過 State：配對後只亮一個燈；背景完成要等點開那個對話才熄
func TestCodexWithState(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	f.event("task_started")
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, Gen: true, GenSince: f.now.UnixMilli(), View: "範例對話"}
	s.ApplyScan(f.merge(ui))
	if fr := s.BuildFrame(); fr.AI != "chatgpt" || fr.St != "working" || len(fr.O) != 0 {
		t.Fatalf("生成中只要一個燈：%+v", fr)
	}
	// 關掉視窗（畫面停在生成中、也不是前景），紀錄完成
	ui.Focused = false
	f.step(15 * time.Second)
	f.event("task_complete")
	s.ApplyScan(f.merge(ui))
	if fr := s.BuildFrame(); fr.St != "done" || len(fr.O) != 0 {
		t.Fatalf("背景完成：%+v", fr)
	}
	f.step(time.Minute)
	s.ApplyScan(f.merge(ui))
	if fr := s.BuildFrame(); fr.St != "done" {
		t.Fatalf("沒看過要一直亮：%+v", fr)
	}
	// 打開視窗看那個對話：8 秒後熄
	ui = Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, View: "範例對話"}
	s.ApplyScan(f.merge(ui))
	f.step(9 * time.Second)
	s.ApplyScan(f.merge(ui))
	if fr := s.BuildFrame(); fr.St != "idle" {
		t.Fatalf("看過 8 秒後要熄：%+v", fr)
	}
}

// 第一次掃描剛好碰到空檔 / 首行只寫了半行：補齊後同一個偵測器要認得（以前先標成讀過，之後一直沒燈）
func TestCodexMetaNotReadyYet(t *testing.T) {
	for _, cut := range []string{"empty", "half"} {
		f := newCxFixture(t, cxID, "codex_cli_rs", `"cli"`)
		full, _ := os.ReadFile(f.path)
		part := []byte{}
		if cut == "half" {
			part = full[:len(full)/2]
		}
		os.WriteFile(f.path, part, 0o644)
		os.Chtimes(f.path, *f.now, *f.now)
		if it := findKey(f.merge(), "cx:"); it != nil {
			t.Fatalf("%s：首行還沒寫完不該有項目：%+v", cut, it)
		}
		f.step(time.Second)
		os.WriteFile(f.path, full, 0o644)
		f.event("task_started")
		it := findKey(f.merge(), "cx:")
		if it == nil || !it.Gen {
			t.Fatalf("%s：補齊後應該是生成中：%+v", cut, it)
		}
		f.step(time.Second)
		f.event("task_complete")
		if it := findKey(f.merge(), "cx:"); it == nil || it.Gen || it.FinishedAt == 0 {
			t.Fatalf("%s：應該完成：%+v", cut, it)
		}
	}
}

// 續聊四天前建立的對話（紀錄寫回建立那天的資料夾）：也要亮燈，完成時正常完成
func TestCodexResumeOldThread(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_cli_rs", `"cli"`)
	old := filepath.Join(filepath.Dir(filepath.Dir(f.path)), "03") // 2026/11/03
	os.MkdirAll(old, 0o755)
	np := filepath.Join(old, filepath.Base(f.path))
	if err := os.Rename(f.path, np); err != nil {
		t.Fatal(err)
	}
	f.path = np
	f.c = NewCodex(filepath.Dir(filepath.Dir(filepath.Dir(old))))
	f.c.now = func() time.Time { return *f.now }
	f.event("task_started")
	it := findKey(f.merge(), "cx:")
	if it == nil || !it.Gen {
		t.Fatalf("續聊的舊對話應該是生成中：%+v", it)
	}
	f.step(time.Second)
	f.event("task_complete")
	if it := findKey(f.merge(), "cx:"); it == nil || it.Gen || it.FinishedAt == 0 {
		t.Fatalf("應該完成：%+v", it)
	}
	// 很久沒寫入的舊對話不收
	g := newCxFixture(t, "02b2c5f2-0000-0000-0000-000000000000", "codex_cli_rs", `"cli"`)
	gold := filepath.Join(filepath.Dir(filepath.Dir(g.path)), "01")
	os.MkdirAll(gold, 0o755)
	gp := filepath.Join(gold, filepath.Base(g.path))
	os.Rename(g.path, gp)
	ago := g.now.Add(-time.Hour)
	os.Chtimes(gp, ago, ago)
	g.c = NewCodex(filepath.Dir(filepath.Dir(filepath.Dir(gold))))
	g.c.now = func() time.Time { return *g.now }
	if it := findKey(g.merge(), "cx:"); it != nil {
		t.Fatalf("一小時沒動靜的舊對話不該收：%+v", it)
	}
}

// 把 fixture 的紀錄檔搬到 day（2026/11/<day>）資料夾、修改時間設成 ago 之前，換一個剛啟動的偵測器（Codex App 26.12：寫紀錄時修改時間不變）
func (f *cxFixture) moveOld(day string, ago time.Duration) time.Time {
	dir := filepath.Join(filepath.Dir(filepath.Dir(f.path)), day)
	os.MkdirAll(dir, 0o755)
	np := filepath.Join(dir, filepath.Base(f.path))
	if err := os.Rename(f.path, np); err != nil {
		f.t.Fatal(err)
	}
	f.path = np
	mt := f.now.Add(-ago)
	os.Chtimes(f.path, mt, mt)
	f.restart()
	return mt
}

func (f *cxFixture) restart() {
	f.c = NewCodex(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(f.path)))))
	f.c.now = func() time.Time { return *f.now }
}

// 寫一筆事件，修改時間維持 mt（Codex App 26.12 的行為）
func (f *cxFixture) eventStuck(kind string, mt time.Time) {
	f.event(kind)
	os.Chtimes(f.path, mt, mt)
}

// 外部審查（2026-12-15）P2：修改時間不變的舊對話在兩次整個列一次（15 秒）之間開始又完成，
// 第一次讀到就已經是完成：以前被 State 當成「程式剛啟動時看到的舊完成」，不亮、也不算統計
func TestCodexQuickTurnBetweenWalks(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	mt := f.moveOld("03", 14*time.Hour)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	if fin := s.ApplyScan(f.merge()); len(fin) != 0 {
		t.Fatalf("啟動時不該有完成：%v", fin)
	}
	f.step(time.Second)
	f.eventStuck("task_started", mt)
	var fin []string
	for i := 0; i < 14; i++ { // 每秒掃描一次；第 7 秒完成
		if i == 6 {
			f.eventStuck("task_complete", mt)
		}
		fin = append(fin, s.ApplyScan(f.merge())...)
		f.step(time.Second)
	}
	fin = append(fin, s.ApplyScan(f.merge())...) // 第 15 秒：整個列一次，大小變了
	if len(fin) != 1 || fin[0] != "chatgpt" {
		t.Fatalf("要算一次完成：%v", fin)
	}
	if fr := s.BuildFrame(); fr.AI != "chatgpt" || fr.St != "done" {
		t.Fatalf("背景完成要亮：%+v", fr)
	}
	done := s.TakeFinished()
	if len(done) != 1 || done[0].Dur != 6*time.Second {
		t.Fatalf("統計要記一次、6 秒：%+v", done)
	}
	f.step(time.Minute)
	if fin := s.ApplyScan(f.merge()); len(fin) != 0 {
		t.Fatalf("同一次完成不能再算：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "done" {
		t.Fatalf("沒看過要一直亮：%+v", fr)
	}
	// 重新啟動：剛才的完成是啟動前的事，不亮
	f.restart()
	s = NewState()
	s.now = func() time.Time { return *f.now }
	if fin := s.ApplyScan(f.merge()); len(fin) != 0 {
		t.Fatalf("重新啟動不該再算：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "idle" {
		t.Fatalf("啟動前的完成不亮：%+v", fr)
	}
}

// 外部審查（2026-12-15）P2：AIMonitor 重新啟動時，修改時間停在 14 小時前、正在生成（之後 30 秒都沒寫紀錄）的舊對話要認得
func TestCodexRestartWhileOldThreadGenerating(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	f.event("task_started")
	f.event("task_complete")
	mt := f.moveOld("03", 14*time.Hour)
	f.eventStuck("task_started", mt)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	for i := 0; i <= 30; i++ {
		s.ApplyScan(f.merge())
		if it := findKey(f.merge(), "cx:"); it == nil || !it.Gen {
			t.Fatalf("第 %d 秒：要是生成中：%+v", i, it)
		}
		f.step(time.Second)
	}
	if fr := s.BuildFrame(); fr.St != "working" {
		t.Fatalf("要亮生成中：%+v", fr)
	}
	f.eventStuck("task_complete", mt)
	f.step(time.Second)
	if fin := s.ApplyScan(f.merge()); len(fin) != 1 {
		t.Fatalf("完成要算一次：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "done" {
		t.Fatalf("要亮完成：%+v", fr)
	}
}

// 啟動時的檢查不能讓很久以前中斷的對話一直亮（cxStale），也不能把啟動前剛完成的當成新完成
func TestCodexRestartOldThreadStaleOrDone(t *testing.T) {
	// 兩小時前開始、之後沒有任何紀錄（App 當掉）：不是生成中
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	mt := f.moveOld("03", 14*time.Hour)
	f.step(-2 * time.Hour)
	f.eventStuck("task_started", mt)
	f.step(2 * time.Hour)
	f.restart()
	if it := findKey(f.merge(), "cx:"); it != nil && it.Gen {
		t.Fatalf("兩小時沒動靜不該是生成中：%+v", it)
	}
	// 一分鐘前剛完成：認得這個對話，但不亮
	g := newCxFixture(t, "02b2c5f2-0000-0000-0000-000000000000", "codex_work_desktop", `"vscode"`)
	gmt := g.moveOld("03", 14*time.Hour)
	g.step(-time.Minute)
	g.eventStuck("task_started", gmt)
	g.eventStuck("task_complete", gmt)
	g.step(time.Minute)
	g.restart()
	s := NewState()
	s.now = func() time.Time { return *g.now }
	if fin := s.ApplyScan(g.merge()); len(fin) != 0 {
		t.Fatalf("啟動前的完成不算：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "idle" {
		t.Fatalf("啟動前的完成不亮：%+v", fr)
	}
}

// 審查的原始重現：只在第 0 秒、第 15 秒掃描（中間第 1 秒開始、第 7 秒完成，修改時間不變）
func TestCodexQuickTurnTwoScans(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	mt := f.moveOld("03", 14*time.Hour)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	s.ApplyScan(f.merge())
	f.step(time.Second)
	f.eventStuck("task_started", mt)
	f.step(6 * time.Second)
	f.eventStuck("task_complete", mt)
	f.step(8 * time.Second)
	if fin := s.ApplyScan(f.merge()); len(fin) != 1 {
		t.Fatalf("finished=%v，要亮完成", fin)
	}
	if fr := s.BuildFrame(); fr.St != "done" {
		t.Fatalf("要亮完成：%+v", fr)
	}
}

// ChatGPT App 畫面看得到時，畫面那項已經亮過、算過這一輪（兩邊沒同時在生成，配對不起來）：紀錄晚到不能再算一次
func TestCodexQuickTurnSeenOnScreen(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	mt := f.moveOld("03", 14*time.Hour)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", View: "舊對話"}
	var fin []string
	fin = append(fin, s.ApplyScan(f.merge(ui))...)
	f.step(time.Second)
	f.eventStuck("task_started", mt)
	ui.Gen, ui.GenSince = true, f.now.UnixMilli()
	for i := 1; i < 15; i++ {
		if i == 7 {
			f.eventStuck("task_complete", mt)
			ui.Gen, ui.FinishedAt = false, f.now.UnixMilli()
		}
		fin = append(fin, s.ApplyScan(f.merge(ui))...)
		f.step(time.Second)
	}
	fin = append(fin, s.ApplyScan(f.merge(ui))...)
	if findKey(f.merge(ui), "cx:") == nil {
		t.Fatal("第 15 秒應該找到紀錄")
	}
	if len(fin) != 1 {
		t.Fatalf("同一輪只能算一次：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "done" || len(fr.O) != 0 {
		t.Fatalf("只亮一個完成：%+v", fr)
	}
	if done := s.TakeFinished(); len(done) != 1 {
		t.Fatalf("統計只算一次：%+v", done)
	}
}

// 同上，但生成途中把 ChatGPT App 視窗關掉（縮到系統匣）：畫面停在生成中，完成要由紀錄亮（只亮一個、只算一次），打開視窗看了才熄
func TestCodexQuickTurnWindowHidden(t *testing.T) {
	f := newCxFixture(t, cxID, "codex_work_desktop", `"vscode"`)
	mt := f.moveOld("03", 14*time.Hour)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", View: "舊對話"}
	var fin []string
	fin = append(fin, s.ApplyScan(f.merge(ui))...)
	f.step(time.Second)
	f.eventStuck("task_started", mt)
	ui.Gen, ui.GenSince = true, f.now.UnixMilli()
	for i := 1; i < 15; i++ {
		if i == 3 {
			ui.Hidden = true // 畫面停在生成中
		}
		if i == 7 {
			f.eventStuck("task_complete", mt)
		}
		fin = append(fin, s.ApplyScan(f.merge(ui))...)
		f.step(time.Second)
	}
	fin = append(fin, s.ApplyScan(f.merge(ui))...)
	if len(fin) != 1 {
		t.Fatalf("要算一次完成：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "done" || len(fr.O) != 0 {
		t.Fatalf("只亮一個完成（不是停住的生成中）：%+v", fr)
	}
	if done := s.TakeFinished(); len(done) != 1 || done[0].Dur != 6*time.Second {
		t.Fatalf("統計只算一次、6 秒：%+v", done)
	}
	// 打開視窗看那個對話：8 秒後熄
	ui = Item{Key: "app:chatgpt", AI: "chatgpt", Focused: true, View: "舊對話", FinishedAt: f.now.UnixMilli()}
	s.ApplyScan(f.merge(ui))
	f.step(9 * time.Second)
	if fin := s.ApplyScan(f.merge(ui)); len(fin) != 0 {
		t.Fatalf("打開視窗不能再算：%v", fin)
	}
	if fr := s.BuildFrame(); fr.St != "idle" {
		t.Fatalf("看過 8 秒後要熄：%+v", fr)
	}
}

func (f *cxFixture) started(trigger string) {
	f.write(fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"task_started","turn_id":"t1","turn_attribution":{"turn_id":"t1","turn_trigger":"%s"}}}`,
		f.now.UTC().Format(time.RFC3339Nano), trigger))
}

// 定時任務自己跑的那一輪：不亮燈、不算完成，畫面上同一個對話的「處理中」也不能接手亮；你自己送的那幾輪照常
func TestCodexScheduledTurn(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	bg := Item{Key: "app:chatgpt:bg:範例定時任務", AI: "chatgpt", Buttons: []string{"範例定時任務"}}
	scan := func() []string { return s.ApplyScan(f.merge(bg)) }
	run := func(trigger string) (fin []string, during string) {
		f.step(time.Second)
		f.started(trigger)
		bg.Gen, bg.GenSince = true, f.now.UnixMilli()
		f.step(time.Second)
		fin = append(fin, scan()...)
		during = s.Lights()
		f.step(30 * time.Second)
		f.event("task_complete")
		bg.Gen, bg.FinishedAt = false, f.now.UnixMilli()
		f.step(time.Second)
		return append(fin, scan()...), during
	}
	for i := 0; i < 2; i++ {
		if fin, l := run("automation_heartbeat_scheduled"); len(fin) != 0 || l != "" || s.Lights() != "" {
			t.Fatalf("定時的第 %d 輪：完成 %v、生成時 %q、之後 %q", i+1, fin, l, s.Lights())
		}
	}
	if n := len(s.TakeFinished()); n != 0 {
		t.Fatal("定時的不能算進統計：", n)
	}
	// 同一個對話你自己送的：照常亮、算一次
	if fin, l := run("composer"); len(fin) != 1 || l != "cx:00000001=working" || s.Lights() != "cx:00000001=done" {
		t.Fatalf("自己送的：完成 %v、生成時 %q、之後 %q", fin, l, s.Lights())
	}
	// 還沒看的完成，不會被之後的定時那一輪熄掉、也不會再算一次
	if fin, l := run("automation_heartbeat_scheduled"); len(fin) != 0 || l != "cx:00000001=done" || s.Lights() != "cx:00000001=done" {
		t.Fatalf("之後的定時：完成 %v、生成時 %q、之後 %q", fin, l, s.Lights())
	}
	if n := len(s.TakeFinished()); n != 1 {
		t.Fatal("統計應該只有自己送的那一次：", n)
	}
	// 定時的那一輪在等你核准：亮黃燈，核准後熄
	f.step(time.Second)
	f.started("automation_heartbeat_scheduled")
	bg.Gen, bg.GenSince, bg.Review, bg.ReviewSince = true, f.now.UnixMilli(), true, f.now.UnixMilli()
	f.step(time.Second)
	scan()
	if l := s.Lights(); l != "cx:00000001=review" {
		t.Fatal("等你核准要亮黃燈：", l)
	}
	bg.Review = false
	f.step(time.Second)
	scan()
	if l := s.Lights(); strings.Contains(l, "review") || strings.Contains(l, "working") {
		t.Fatal("核准後：", l)
	}
}

// 第一次讀到時定時的那一輪已經跑完、畫面先看到它在跑：之後也不能由畫面亮完成
func TestCodexScheduledSeenLate(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	f.started("automation_heartbeat_scheduled")
	bg := Item{Key: "app:chatgpt:bg:範例定時任務", AI: "chatgpt", Gen: true, GenSince: f.now.UnixMilli()}
	f.step(8 * time.Second)
	f.event("task_complete")
	s.ApplyScan(f.merge(bg))
	bg.Gen, bg.FinishedAt = false, f.now.UnixMilli()
	f.step(2 * time.Second)
	if fin := s.ApplyScan(f.merge(bg)); len(fin) != 0 || s.Lights() != "" {
		t.Fatal(fin, s.Lights())
	}
}

// Codex App 匯入以前的對話（2026-12-21 實測）：事件時間是匯入的那一刻，不是現在完成的。之後在裡面續聊照常
func TestCodexImportedThread(t *testing.T) {
	f := newCxFixture(t, cxID, "Codex Desktop", `"vscode"`)
	s := NewState()
	s.now = func() time.Time { return *f.now }
	os.Rename(f.path, f.path+".wait") // 啟動時還沒有這個檔
	s.ApplyScan(f.merge())
	f.step(8 * time.Second)
	os.Rename(f.path+".wait", f.path)
	for i := 1; i <= 3; i++ {
		for _, k := range []string{"task_started", "task_complete"} {
			f.write(fmt.Sprintf(`{"timestamp":"%s","type":"event_msg","payload":{"type":"%s","turn_id":"external-import-turn-%d","started_at":%d}}`,
				f.now.UTC().Format(time.RFC3339Nano), k, i, f.now.Add(-20*time.Hour).Unix()))
		}
	}
	f.step(4 * time.Second)
	if fin := s.ApplyScan(f.merge()); len(fin) != 0 || s.Lights() != "" {
		t.Fatal("匯入的不能亮燈：", fin, s.Lights())
	}
	f.step(time.Minute)
	f.started("composer")
	f.step(time.Second)
	s.ApplyScan(f.merge())
	if l := s.Lights(); l != "cx:00000001=working" {
		t.Fatal("續聊要亮：", l)
	}
	f.step(10 * time.Second)
	f.event("task_complete")
	f.step(time.Second)
	if fin := s.ApplyScan(f.merge()); len(fin) != 1 {
		t.Fatal("續聊完成要算：", fin)
	}
}

// Orca 的 Codex（originator 是 orca_desktop）不是 ChatGPT App 的：不跟 ChatGPT 的畫面配對，你在 Orca 打開它才算正在看
func TestCodexOrca(t *testing.T) {
	f := newCxFixture(t, cxID, "orca_desktop", `"vscode"`)
	here, term := false, true
	f.c.viewing = func(cwd string) bool { return here && cwd == `C:\proj\Demo` }
	f.c.termFg = func() bool { return term }
	f.started("composer")
	ui := Item{Key: "app:chatgpt", AI: "chatgpt", View: "別的聊天", Gen: true, GenSince: f.now.UnixMilli(), Focused: true}
	f.step(time.Second)
	list := f.merge(ui)
	if it := findKey(list, "cx:"); findKey(list, "app:chatgpt") == nil || it == nil || !it.Gen || it.Focused {
		t.Fatalf("不能跟 ChatGPT 畫面配對、前景是終端機也不算在看：%+v", list)
	}
	here = true
	if it := findKey(f.merge(ui), "cx:"); !it.Focused {
		t.Fatal("Orca 打開它了")
	}
	// Codex CLI：跟 Claude Code 一樣，終端機在前景就算在看
	g := newCxFixture(t, cxID, "codex_cli_rs", `"cli"`)
	g.c.termFg = func() bool { return term }
	g.started("composer")
	if it := findKey(g.merge(), "cx:"); !it.Focused {
		t.Fatal("終端機在前景")
	}
	term = false
	if it := findKey(g.merge(), "cx:"); it.Focused {
		t.Fatal("終端機不在前景")
	}
}

// 畫面上的項目是哪個對話：有編號就用編號（標題會變、會重複）
func TestChatGPTUIConv(t *testing.T) {
	for want, it := range map[string]Item{
		"#42.7.1": {Key: "app:chatgpt", View: "範例對話", Conv: "42.7.1"},
		"#42.7.2": {Key: "app:chatgpt:bg:2", Buttons: []string{"範例對話"}, Conv: "42.7.2"},
		"範例對話":    {Key: "app:chatgpt", View: "範例對話"},
		"":        {Key: "app:chatgpt", View: "ChatGPT"}, // 空白新對話
	} {
		if got := chatgptUIConv(it); got != want {
			t.Errorf("%s → %q（要 %q）", it.Key, got, want)
		}
	}
}
