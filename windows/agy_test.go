package main

import (
	"math"
	"testing"
	"time"
)

// agy 1.6.4 免費方案的實機輸出（2026-12-26）
const agySample = `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t96%\t2026-12-31T15:50:59Z\n","command":{"name":"usage","data":{"description":"Within each group, models share a weekly limit.","groups":[{"name":"Gemini Models","description":"Models within this group: Gemini Helium, Gemini Hydrogen","buckets":[{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.9551151990890503,"reset_time":"2026-12-31T15:50:59Z"}]}]}}}`

func TestParseAgyUsage(t *testing.T) {
	q, err := parseAgyUsage([]byte(agySample))
	if err != nil || q.P5 != -1 || q.R5 != 0 || math.Abs(q.PW-4.488) > 0.01 || q.RW != time.Date(2026, 12, 31, 15, 50, 59, 0, time.UTC).Unix() {
		t.Fatalf("%+v %v", q, err)
	}
	groups := func(g string) string { return `{"status":"SUCCESS","command":{"data":{"groups":[` + g + `]}}}` }
	// 兩種上限都有、另一組是別家模型：只看 Gemini
	q, err = parseAgyUsage([]byte(groups(`{"name":"Claude and GPT models","buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":0.1}]},
		{"name":"Gemini Models","buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0.25,"reset_time":"2026-12-26T10:00:00Z"},{"id":"gemini-weekly","window":"weekly","remaining_fraction":0}]}`)))
	if err != nil || q.P5 != 75 || q.R5 == 0 || q.PW != 100 {
		t.Fatalf("%+v %v", q, err)
	}
	for name, s := range map[string]string{
		"不是 JSON":      "You are not logged in",
		"失敗":           `{"status":"ERROR"}`,
		"沒有額度":         groups(""),
		"沒寫剩多少":        groups(`{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly"}]}`),
		"超出範圍":         groups(`{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":96}]}`),
		"沒看過的週期":       groups(`{"name":"Gemini Models","buckets":[{"id":"gemini-x","window":"daily","remaining_fraction":0.5}]}`),
		"24 小時不是 5 小時": groups(`{"name":"Gemini Models","buckets":[{"id":"gemini-24h","window":"24_hours","remaining_fraction":0.5}]}`),
		"只有別家的模型":      groups(`{"name":"Claude and GPT models","buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":0.5}]}`),
	} {
		if q, err := parseAgyUsage([]byte(s)); err == nil {
			t.Errorf("%s：不應該有額度 %+v", name, q)
		}
	}
}

// agy 的額度跟 Gemini 網頁是兩份：主畫面是哪個就顯示哪份，不混用；熄燈、切走之後數字不能換成另一份
func TestAgyQuotaOnScreen(t *testing.T) {
	s, now := newTestState()
	s.SetQuota("gemini", Quota{P5: 10, PW: 20})
	web := Item{Key: "app:gemini", AI: "gemini"} // Gemini 桌面程式開著、從沒跑過（待命時排在最前面）
	agy := Item{Key: "or:a", AI: "gemini", Focused: true, Gen: true, GenSince: ms(*now), quota: quotaAgy}
	show := func(name string, items []Item, st, key string, p5, pw float64) {
		t.Helper()
		*now = now.Add(time.Second)
		s.ApplyScan(items)
		f := s.BuildFrame()
		val := func(p *float64) float64 {
			if p == nil {
				return -1
			}
			return *p
		}
		if f.AI != "gemini" || f.St != st || f.quota != key || s.QuotaShown() != key || val(f.P5) != p5 || val(f.PW) != pw {
			t.Fatalf("%s：%s %s 額度=%s p5=%v pw=%v", name, f.AI, f.St, f.quota, val(f.P5), val(f.PW))
		}
	}
	show("還沒讀到：不能拿網頁的代替", []Item{web, agy}, "working", quotaAgy, -1, -1)
	s.SetQuota(quotaAgy, Quota{P5: -1, PW: 4.488})
	show("生成中", []Item{web, agy}, "working", quotaAgy, -1, 4.5)
	*now = now.Add(time.Second)
	agy.Gen, agy.FinishedAt = false, ms(*now)
	if fin := s.ApplyScan([]Item{web, agy}); len(fin) != 1 || fin[0] != quotaAgy {
		t.Fatal("做完要重讀 agy 那份：", fin)
	}
	show("完成", []Item{web, agy}, "done", quotaAgy, -1, 4.5)
	*now = now.Add(9 * time.Second)
	show("熄了", []Item{web, agy}, "idle", quotaAgy, -1, 4.5)
	agy.Focused = false
	show("切到別的程式", []Item{web, agy}, "idle", quotaAgy, -1, 4.5)
	web.Focused = true
	show("去看 Gemini 網頁", []Item{web, agy}, "idle", "gemini", 10, 20)
	web.Focused = false
	show("再切到別的程式", []Item{web, agy}, "idle", "gemini", 10, 20)
	// 同一個工作區還有一個沒跑完過的 Gemini CLI，兩個都算正在看：留在原本那一項
	agy.Focused = true
	show("回來看 agy", []Item{web, agy}, "idle", quotaAgy, -1, 4.5)
	cli := Item{Key: "or:b", AI: "gemini", Focused: true}
	show("旁邊有 Gemini CLI", []Item{web, agy, cli}, "idle", quotaAgy, -1, 4.5)
	// 統計照舊算 Gemini
	if d := s.TakeFinished(); len(d) != 1 || d[0].AI != "gemini" {
		t.Fatal(d)
	}
	// 太久沒讀到：寫「--」
	agy.Focused = true
	*now = now.Add(quotaFresh)
	show("過期", []Item{web, agy}, "idle", quotaAgy, -1, -1)
}

// 主畫面是它時重讀的間隔要比有效時間短，不然數字會不見
func TestAgyEvery(t *testing.T) {
	if agyEvery*2 > quotaFresh {
		t.Fatal(agyEvery)
	}
}

// 只有 Antigravity CLI 用 agy 那份；Gemini CLI 的額度 agy 不知道
func TestOrcaAgentQuota(t *testing.T) {
	now := time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC)
	got := map[string]string{}
	for _, a := range orcaAgents([]byte(`[{"paneKey":"a","agentType":"antigravity","state":"done"},{"paneKey":"b","agentType":"gemini","state":"done"}]`), "", now) {
		got[a.label] = a.quota
	}
	if len(got) != 2 || got["Antigravity"] != quotaAgy || got["Gemini CLI"] != "" {
		t.Fatal(got)
	}
}
