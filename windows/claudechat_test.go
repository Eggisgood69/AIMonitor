package main

import (
	"testing"
	"time"
)

// 2026-11-21 實測的伺服器數值（時間照抄，對話 ID 換成假的）。測試走 State.ApplyScan，確認螢幕上真的會亮

type chatHarness struct {
	t     *testing.T
	now   time.Time
	chats *ClaudeChats
	state *State
}

func newChatHarness(t *testing.T) *chatHarness {
	h := &chatHarness{t: t, now: time.Date(2026, 11, 20, 16, 16, 50, 0, time.UTC)}
	h.chats = NewClaudeChats(func() time.Time { return h.now })
	h.state = NewState()
	h.state.now = func() time.Time { return h.now }
	return h
}

// 一次 monitor 掃描 + （有的話）一次伺服器回應，再套進 State
func (h *chatHarness) step(d time.Duration, mode string, monitor []Item, convs []serverConv) {
	h.now = h.now.Add(d)
	h.chats.Observe(monitor, mode)
	if convs != nil {
		h.chats.ApplyServer(true, 200, h.now.Format(time.RFC1123), convs)
	}
	h.state.ApplyScan(h.chats.Merge(monitor))
}

func (h *chatHarness) light(key string) string {
	h.t.Helper()
	h.state.mu.Lock()
	defer h.state.mu.Unlock()
	it := h.state.items[key]
	if it == nil {
		return "-"
	}
	st, _ := status(it, h.now.UnixMilli())
	return st
}

// 新對話：看著它開始生成 → 切到 Code 模式 → 伺服器說寫完 → 亮完成（沒看過，一直亮）
func TestChatNewConversationFinishesInCodeMode(t *testing.T) {
	h := newChatHarness(t)
	viewGen := []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "台灣夜市小吃介紹"}}
	conv := func(set string) []serverConv {
		return []serverConv{{ID: "c1", Name: "台灣夜市小吃介紹", Updated: "2026-11-20T16:17:40.123456Z", Settled: set, Created: "2026-11-20T16:16:53.5Z"}}
	}
	h.step(time.Second, "chat", viewGen, conv(""))
	if h.light("app:claude:bg:台灣夜市小吃介紹") != "-" {
		t.Fatal("正在看著它跑的時候不該另外送一項（app:claude 負責）")
	}
	codeMon := []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "Code 對話"}}
	h.step(2*time.Second, "code", codeMon, conv(""))
	if got := h.light("app:claude:bg:台灣夜市小吃介紹"); got != "working" {
		t.Fatalf("Code 模式時伺服器說還沒寫完，應該是生成中：%s", got)
	}
	h.step(60*time.Second, "code", codeMon, conv("2026-11-20T16:18:41Z"))
	if got := h.light("app:claude:bg:台灣夜市小吃介紹"); got != "done" {
		t.Fatalf("伺服器填上結束時間，應該亮完成：%s", got)
	}
	h.step(5*time.Minute, "code", codeMon, nil)
	if got := h.light("app:claude:bg:台灣夜市小吃介紹"); got != "done" {
		t.Fatalf("背景完成要一直亮到你去看：%s", got)
	}
	// 切回聊天模式點開它：再亮 8 秒就熄
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "台灣夜市小吃介紹"}}, nil)
	h.step(9*time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "台灣夜市小吃介紹"}}, nil)
	if got := h.light("app:claude:bg:台灣夜市小吃介紹"); got == "done" {
		t.Fatalf("點開看過 8 秒後應該熄：%s", got)
	}
}

// 續聊：updated_at 跳到上次結束之後、結束時間停在舊的 → 生成中；換成新的結束時間 → 完成
func TestChatContinueOldConversation(t *testing.T) {
	h := newChatHarness(t)
	old := serverConv{ID: "c1", Name: "台灣夜市小吃介紹", Updated: "2026-11-20T16:18:41.5Z", Settled: "2026-11-20T16:18:41Z", Created: "2026-11-20T16:16:53Z"}
	// 已經寫完的舊對話：沒有本機佐證、也沒在跑，不追蹤
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", View: "別的對話"}}, []serverConv{old})
	if h.light("app:claude:bg:台灣夜市小吃介紹") != "-" {
		t.Fatal("寫完的舊對話不該出現")
	}
	cont := old
	cont.Updated = "2026-11-20T16:22:46.9Z"
	// 在 App 續聊（畫面上停止鈕）→ 切到別的對話
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "台灣夜市小吃介紹"}}, []serverConv{cont})
	h.step(2*time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", View: "別的對話"}}, []serverConv{cont})
	if got := h.light("app:claude:bg:台灣夜市小吃介紹"); got != "working" {
		t.Fatalf("續聊中應該是生成中：%s", got)
	}
	done := cont
	done.Updated, done.Settled = "2026-11-20T16:22:57.2Z", "2026-11-20T16:22:57Z"
	h.step(10*time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", View: "別的對話"}}, []serverConv{done})
	if got := h.light("app:claude:bg:台灣夜市小吃介紹"); got != "done" {
		t.Fatalf("續聊寫完應該亮完成：%s", got)
	}
}

// 中途按停止：結束時間馬上填上，燈不會卡在生成中
func TestChatStoppedMidway(t *testing.T) {
	h := newChatHarness(t)
	run := serverConv{ID: "c3", Name: "台灣茶介紹", Updated: "2026-11-20T16:23:40.1Z", Created: "2026-11-20T16:23:40Z"}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "台灣茶介紹"}}, []serverConv{run})
	h.step(time.Second, "code", nil, []serverConv{run})
	stop := run
	stop.Updated, stop.Settled = "2026-11-20T16:23:43.3Z", "2026-11-20T16:23:43Z"
	h.step(2*time.Second, "code", nil, []serverConv{stop})
	if got := h.light("app:claude:bg:台灣茶介紹"); got == "working" {
		t.Fatalf("按了停止不該還是生成中：%s", got)
	}
}

// 伺服器說在跑，但 App 畫面從沒說它在跑（網頁版、別的裝置、改名）：不追蹤
func TestChatNoLocalEvidenceNoTracking(t *testing.T) {
	h := newChatHarness(t)
	conv := []serverConv{{ID: "c9", Name: "網頁上的對話", Updated: "2026-11-20T16:17:00Z", Created: "2026-11-20T16:16:59Z"}}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "別的"}}, conv)
	if h.light("app:claude:bg:網頁上的對話") != "-" {
		t.Fatal("沒有本機佐證不該追蹤")
	}
}

// 讀不到伺服器：照舊用 monitor 的背景項目，不亮伺服器的
func TestChatServerFailureFallsBack(t *testing.T) {
	h := newChatHarness(t)
	mon := []Item{{Key: "app:claude:bg:拉麵", AI: "claude", Gen: true, Buttons: []string{"拉麵"}}}
	h.now = h.now.Add(time.Second)
	h.chats.Observe(mon, "chat")
	h.chats.ApplyServer(false, 401, "", nil)
	got := h.chats.Merge(mon)
	if len(got) != 1 || got[0].Key != "app:claude:bg:拉麵" || !got[0].Gen {
		t.Fatalf("讀不到伺服器時要原樣通過：%+v", got)
	}
}

// 同名的 monitor 背景項目換成伺服器的；在等你允許的黃燈沿用 monitor 的
func TestChatMergeReplacesSameTitleKeepsReview(t *testing.T) {
	h := newChatHarness(t)
	conv := []serverConv{{ID: "c1", Name: "咖啡器材比較文件", Updated: "2026-11-20T16:23:12Z", Created: "2026-11-20T16:23:12Z"}}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "咖啡器材比較文件"}}, conv)
	mon := []Item{
		{Key: "app:claude", AI: "claude", View: "別的"},
		{Key: "app:claude:bg:咖啡器材比較文件", AI: "claude", Gen: true, Review: true, ReviewSince: 123, Buttons: []string{"咖啡器材比較文件"}},
		{Key: "app:claude:bg:另一個", AI: "claude", Gen: true, Buttons: []string{"另一個"}},
	}
	h.now = h.now.Add(time.Second)
	h.chats.Observe(mon, "chat")
	got := h.chats.Merge(mon)
	n, other := 0, false
	for _, it := range got {
		if it.Key == "app:claude:bg:咖啡器材比較文件" {
			n++
			if !it.Review || it.ReviewSince != 123 || !it.Gen {
				t.Fatalf("要沿用 monitor 的等你允許：%+v", it)
			}
		}
		if it.Key == "app:claude:bg:另一個" {
			other = true
		}
	}
	if n != 1 || !other {
		t.Fatalf("同名只留一項、其他原樣通過：%+v", got)
	}
}

// 刪掉的對話（連續幾次不在列表裡）就丟掉
func TestChatDeletedConversationDropped(t *testing.T) {
	h := newChatHarness(t)
	conv := []serverConv{{ID: "c1", Name: "拉麵", Updated: "2026-11-20T16:17:00Z", Created: "2026-11-20T16:16:59Z"}}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "拉麵"}}, conv)
	for i := 0; i < chatMissLimit; i++ {
		h.step(2*time.Second, "code", nil, []serverConv{})
	}
	if h.light("app:claude:bg:拉麵") != "-" {
		t.Fatal("刪掉的對話應該丟掉")
	}
}

// 只在有理由的時候讀：沒有聊天在跑就不讀
func TestChatPollOnlyWhenArmed(t *testing.T) {
	h := newChatHarness(t)
	h.chats.Observe([]Item{{Key: "app:claude", AI: "claude", View: "x"}}, "chat")
	if h.chats.ShouldPoll() {
		t.Fatal("沒有聊天在跑不該讀")
	}
	h.chats.Observe([]Item{{Key: "app:claude", AI: "claude", Gen: true, View: "x"}}, "chat")
	if !h.chats.ShouldPoll() {
		t.Fatal("畫面上的聊天在跑，應該讀")
	}
	if h.chats.ShouldPoll() {
		t.Fatal("2 秒內不該再讀")
	}
	h.now = h.now.Add(chatArmFor + time.Second)
	h.chats.Observe([]Item{{Key: "app:claude", AI: "claude", View: "x"}}, "chat")
	if h.chats.ShouldPoll() {
		t.Fatal("沒有理由 30 秒後就不讀")
	}
	h.chats.SetEnabled(false)
	h.chats.Observe([]Item{{Key: "app:claude", AI: "claude", Gen: true, View: "x"}}, "chat")
	if h.chats.ShouldPoll() {
		t.Fatal("關掉了不該讀")
	}
}
