package main

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// 外部審查（2026-12-11）的兩個重現案例。第二個連 ui.js 的 __aimonConv 一起測：用 node 跑真正的 ui.js（假的 fetch），
// 它送回來的 JSON 原封不動交給 ApplyServer（GitHub Actions 的 ubuntu 內建 node；沒裝 node 的電腦略過）

const uiConvScript = `
const vm = require("vm"), fs = require("fs");
const src = fs.readFileSync("ui.js", "utf8"), responses = JSON.parse(fs.readFileSync(0, "utf8"));
(async () => {
  const out = [];
  for (const r of responses) {
    const win = { __aimonOrg: "org", aimonConv: (s) => out.push(JSON.parse(s)) };
    vm.runInNewContext(src, { window: win, location: { hostname: "claude.ai", pathname: "/test" }, setTimeout() {},
      fetch: async () => ({ ok: true, status: 200, headers: { get: () => r.date }, json: async () => r.body }) });
    await win.__aimonConv();
  }
  console.log(JSON.stringify(out));
})();`

type uiResponse struct {
	Date string      `json:"date"`
	Body interface{} `json:"body"`
}

type uiConv struct {
	OK     bool         `json:"ok"`
	Status int          `json:"status"`
	Now    string       `json:"now"`
	Convs  []serverConv `json:"convs"`
}

func runUIConv(t *testing.T, resp []uiResponse) []uiConv {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("沒有 node，略過 ui.js 的測試")
	}
	in, _ := json.Marshal(resp)
	cmd := exec.Command(node, "-e", uiConvScript)
	cmd.Stdin = strings.NewReader(string(in))
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("ui.js 跑不起來：%v", err)
	}
	var out []uiConv
	if err := json.Unmarshal(raw, &out); err != nil || len(out) != len(resp) {
		t.Fatalf("ui.js 的回應不對：%v %s", err, raw)
	}
	return out
}

type js = map[string]interface{}

// 帳號的第一個聊天寫超過 10 分鐘：開始生成 → Code 模式 → 超過 10 分鐘仍是生成中 → 補上 last_settled_at → 亮完成。
// monitor 有沒有記著它都要對（沒記著的時候，以前完成燈整個漏掉）
func TestChatFirstConversationOverTenMinutes(t *testing.T) {
	for _, remembered := range []bool{false, true} {
		h := newChatHarness(t)
		start := h.now
		minutes := []float64{0, 1, 9.9, 10, 11, 25, 25.1, 25.2, 26}
		var resp []uiResponse
		for i, m := range minutes {
			c := js{"uuid": "c1", "name": "第一個聊天", "created_at": start.Format(time.RFC3339Nano), "updated_at": start.Format(time.RFC3339Nano)}
			if i == len(minutes)-1 {
				c["last_settled_at"] = start.Add(26 * time.Minute).Format(time.RFC3339)
			}
			at := start.Add(time.Duration(m * float64(time.Minute)))
			resp = append(resp, uiResponse{at.Format(http.TimeFormat), js{"data": []js{c}}})
		}
		const key = "app:claude:bg:第一個聊天"
		for i, d := range runUIConv(t, resp) {
			h.now = start.Add(time.Duration(minutes[i] * float64(time.Minute)))
			mode, mon := "code", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "Code 對話"}}
			if i == 0 {
				mode, mon = "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "第一個聊天"}}
			} else if remembered {
				mon = append(mon, Item{Key: key, AI: "claude", Buttons: []string{"第一個聊天"}})
			}
			h.chats.Observe(mon, mode)
			h.chats.ApplyServer(d.OK, d.Status, d.Now, d.Convs)
			h.state.ApplyScan(h.chats.Merge(mon))
			want := "working"
			if i == 0 {
				continue // 正在看著它跑：app:claude 負責
			} else if i == len(minutes)-1 {
				want = "done"
			}
			if got := h.light(key); got != want {
				t.Fatalf("monitor 記著=%v 第 %v 分鐘：要 %s，是 %s", remembered, minutes[i], want, got)
			}
		}
	}
}

// 異常回應還是要擋：舊對話也沒有 last_settled_at（改版了）、沒有 updated_at、格式不對；正常的要收
func TestChatServerSchemaCheck(t *testing.T) {
	now := time.Date(2026, 11, 20, 16, 16, 50, 0, time.UTC)
	conv := func(id string, age time.Duration, extra js) js {
		at := now.Add(-age).Format(time.RFC3339Nano)
		c := js{"uuid": id, "name": id, "created_at": at, "updated_at": at}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	noUpd := conv("a", time.Minute, js{"last_settled_at": "2026-11-20T16:16:00Z"})
	delete(noUpd, "updated_at")
	cases := []struct {
		name string
		body interface{}
		ok   bool
	}{
		{"剛建立、還在寫", js{"data": []js{conv("a", time.Minute, nil)}}, true},
		{"欄位在、值是 null", js{"data": []js{conv("a", time.Hour, js{"last_settled_at": nil})}}, true},
		{"還在寫的 + 寫完的舊對話", js{"data": []js{conv("a", time.Hour, nil), conv("b", 48*time.Hour, js{"last_settled_at": "2026-11-18T16:00:00Z"})}}, true},
		{"空列表", js{"data": []js{}}, true},
		{"沒看過的舊對話沒有欄位", js{"data": []js{conv("a", 11*time.Minute, nil)}}, false},
		{"剛建立的 + 舊對話都沒有欄位", js{"data": []js{conv("a", time.Minute, nil), conv("b", time.Hour, nil)}}, false},
		{"沒有 updated_at", js{"data": []js{noUpd}}, false},
		{"沒有 data", js{"items": []js{}}, false},
	}
	var resp []uiResponse
	for _, c := range cases {
		resp = append(resp, uiResponse{now.Format(http.TimeFormat), c.body})
	}
	for i, d := range runUIConv(t, resp) {
		chats := NewClaudeChats(func() time.Time { return now })
		_, healthy := chats.ApplyServer(d.OK, d.Status, d.Now, d.Convs)
		if healthy != cases[i].ok {
			t.Errorf("%s：要 %v，是 %v", cases[i].name, cases[i].ok, healthy)
		}
		if !cases[i].ok && chats.Status()["status"] != -3 {
			t.Errorf("%s：狀態碼要是 -3：%v", cases[i].name, chats.Status()["status"])
		}
	}

	// 追蹤中的那個跨過 10 分鐘可以，但這時出現沒看過的舊對話也沒有欄位 = 改版了，照樣擋
	chats := NewClaudeChats(func() time.Time { return now })
	c := func(id string) serverConv {
		at := now.Format(time.RFC3339Nano)
		return serverConv{ID: id, Name: id, Updated: at, Created: at}
	}
	chats.ApplyServer(true, 200, now.Format(http.TimeFormat), []serverConv{c("a")})
	later := now.Add(time.Hour).Format(http.TimeFormat)
	chats.ApplyServer(true, 200, later, []serverConv{c("a")})
	if chats.failStreak != 0 {
		t.Error("剛建立時看過的，過了 10 分鐘還是要收")
	}
	chats.ApplyServer(true, 200, later, []serverConv{c("a"), c("b")})
	if chats.failStreak != 1 {
		t.Error("沒看過的舊對話沒有欄位，要擋")
	}
}

// 本機聊天從「New chat」換成正式標題後，網頁版同時在寫的新對話不能靠舊的「未命名」紀錄算進來
func TestChatPlaceholderConsumedByTitle(t *testing.T) {
	view := func(title string, gen bool) []Item {
		return []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: gen, View: title}}
	}
	conv := func(id, name, set string) serverConv {
		return serverConv{ID: id, Name: name, Updated: "2026-11-20T16:16:51Z", Created: "2026-11-20T16:16:51Z", Settled: set}
	}
	tracked := func(t *testing.T, h *chatHarness, want ...string) {
		t.Helper()
		ids := map[string]bool{}
		for id := range h.chats.tracks {
			ids[id] = true
		}
		ok := len(ids) == len(want)
		for _, id := range want {
			ok = ok && ids[id]
		}
		if !ok {
			t.Fatalf("應該只追蹤 %v：%v", want, ids)
		}
	}
	a, b := conv("a", "本機 A", ""), conv("b", "網頁 B", "")
	for _, list := range [][]serverConv{{a, b}, {b, a}} { // 列表順序不影響
		h := newChatHarness(t)
		h.step(time.Second, "chat", view("New chat", true), nil)
		for i := 0; i < 5; i++ {
			h.step(2*time.Second, "chat", view("本機 A", true), list)
			tracked(t, h, "a")
		}
		if got := h.light("app:claude:bg:網頁 B"); got != "-" {
			t.Fatalf("網頁版的聊天不該亮燈：%s", got)
		}
	}

	t.Run("靠未命名追蹤的寫完後", func(t *testing.T) {
		h := newChatHarness(t)
		h.step(time.Second, "chat", view("New chat", true), []serverConv{conv("a", "", "")})
		tracked(t, h, "a")
		done := conv("a", "本機 A", "2026-11-20T16:16:53Z")
		h.step(2*time.Second, "code", view("Code 對話", false), []serverConv{b, done})
		h.step(2*time.Second, "code", view("Code 對話", false), []serverConv{b, done})
		tracked(t, h, "a")
	})

	t.Run("切去看另一個在跑的聊天不算換標題", func(t *testing.T) {
		h := newChatHarness(t)
		old := serverConv{ID: "o", Name: "舊聊天", Updated: "2026-11-20T16:16:50Z", Settled: "2026-11-19T10:00:00Z", Created: "2026-11-19T09:00:00Z"}
		h.step(time.Second, "chat", view("New chat", true), nil)
		h.step(2*time.Second, "chat", view("舊聊天", true), []serverConv{conv("n", "新聊天", ""), old})
		tracked(t, h, "n", "o")
	})

	t.Run("有標題之後再開的新聊天", func(t *testing.T) {
		h := newChatHarness(t)
		h.step(time.Second, "chat", view("New chat", true), nil)
		h.step(2*time.Second, "chat", view("本機 A", true), nil)
		h.step(2*time.Second, "chat", view("New chat", true), []serverConv{a, conv("n", "", "")})
		tracked(t, h, "a", "n")
	})
}

// 外部審查（2026-12-15）P3：帳號唯一的聊天寫超過 10 分鐘，中間伺服器成功回一次空列表（經過 ui.js）：
// 以前空列表把 unsettled 清掉，之後原對話已建立超過 10 分鐘又沒有 last_settled_at → 當成改版（-3），完成時不亮
func TestChatEmptyListKeepsUnsettled(t *testing.T) {
	h := newChatHarness(t)
	start := h.now
	minutes := []float64{0, 1, 11, 11.1, 11.2, 11.3, 11.4, 12}
	const empty = 3 // 第 11.1 分鐘回空列表
	var resp []uiResponse
	for i, m := range minutes {
		at := start.Add(time.Duration(m * float64(time.Minute)))
		c := js{"uuid": "c1", "name": "第一個聊天", "created_at": start.Format(time.RFC3339Nano), "updated_at": start.Format(time.RFC3339Nano)}
		if i == len(minutes)-1 {
			c["last_settled_at"] = at.Format(time.RFC3339)
		}
		data := []js{c}
		if i == empty {
			data = []js{}
		}
		resp = append(resp, uiResponse{at.Format(http.TimeFormat), js{"data": data}})
	}
	const key = "app:claude:bg:第一個聊天"
	for i, d := range runUIConv(t, resp) {
		if !d.OK {
			t.Fatalf("第 %v 分鐘：ui.js 應該回 ok：%+v", minutes[i], d)
		}
		h.now = start.Add(time.Duration(minutes[i] * float64(time.Minute)))
		mode, mon := "code", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "Code 對話"}}
		if i == 0 {
			mode, mon = "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "第一個聊天"}}
		}
		h.chats.Observe(mon, mode)
		h.chats.ApplyServer(d.OK, d.Status, d.Now, d.Convs)
		h.state.ApplyScan(h.chats.Merge(mon))
		if i == 0 {
			continue
		}
		if st := h.chats.Status(); st["ok"] != true {
			t.Fatalf("第 %v 分鐘：不該判成格式異常：%v", minutes[i], st)
		}
		want := "working"
		if i == len(minutes)-1 {
			want = "done"
		}
		if got := h.light(key); got != want {
			t.Fatalf("第 %v 分鐘：要 %s，是 %s", minutes[i], want, got)
		}
	}
}
