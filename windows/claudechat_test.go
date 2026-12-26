package main

import (
	"fmt"
	"strings"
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
	viewGen := []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "範例聊天標題之一"}}
	conv := func(set string) []serverConv {
		return []serverConv{{ID: "c1", Name: "範例聊天標題之一", Updated: "2026-11-20T16:17:40.123456Z", Settled: set, Created: "2026-11-20T16:16:53.5Z"}}
	}
	h.step(time.Second, "chat", viewGen, conv(""))
	if h.light("app:claude:bg:範例聊天標題之一") != "-" {
		t.Fatal("正在看著它跑的時候不該另外送一項（app:claude 負責）")
	}
	codeMon := []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "Code 對話"}}
	h.step(2*time.Second, "code", codeMon, conv(""))
	if got := h.light("app:claude:bg:範例聊天標題之一"); got != "working" {
		t.Fatalf("Code 模式時伺服器說還沒寫完，應該是生成中：%s", got)
	}
	h.step(60*time.Second, "code", codeMon, conv("2026-11-20T16:18:41Z"))
	if got := h.light("app:claude:bg:範例聊天標題之一"); got != "done" {
		t.Fatalf("伺服器填上結束時間，應該亮完成：%s", got)
	}
	h.step(5*time.Minute, "code", codeMon, nil)
	if got := h.light("app:claude:bg:範例聊天標題之一"); got != "done" {
		t.Fatalf("背景完成要一直亮到你去看：%s", got)
	}
	// 切回聊天模式點開它：再亮 8 秒就熄
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "範例聊天標題之一"}}, nil)
	h.step(9*time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "範例聊天標題之一"}}, nil)
	if got := h.light("app:claude:bg:範例聊天標題之一"); got == "done" {
		t.Fatalf("點開看過 8 秒後應該熄：%s", got)
	}
}

// 續聊：updated_at 跳到上次結束之後、結束時間停在舊的 → 生成中；換成新的結束時間 → 完成
func TestChatContinueOldConversation(t *testing.T) {
	h := newChatHarness(t)
	old := serverConv{ID: "c1", Name: "範例聊天標題之一", Updated: "2026-11-20T16:18:41.5Z", Settled: "2026-11-20T16:18:41Z", Created: "2026-11-20T16:16:53Z"}
	// 已經寫完的舊對話：沒有本機佐證、也沒在跑，不追蹤
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", View: "別的對話"}}, []serverConv{old})
	if h.light("app:claude:bg:範例聊天標題之一") != "-" {
		t.Fatal("寫完的舊對話不該出現")
	}
	cont := old
	cont.Updated = "2026-11-20T16:22:46.9Z"
	// 在 App 續聊（畫面上停止鈕）→ 切到別的對話
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "範例聊天標題之一"}}, []serverConv{cont})
	h.step(2*time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", View: "別的對話"}}, []serverConv{cont})
	if got := h.light("app:claude:bg:範例聊天標題之一"); got != "working" {
		t.Fatalf("續聊中應該是生成中：%s", got)
	}
	done := cont
	done.Updated, done.Settled = "2026-11-20T16:22:57.2Z", "2026-11-20T16:22:57Z"
	h.step(10*time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", View: "別的對話"}}, []serverConv{done})
	if got := h.light("app:claude:bg:範例聊天標題之一"); got != "done" {
		t.Fatalf("續聊寫完應該亮完成：%s", got)
	}
}

// 中途按停止：結束時間馬上填上，燈不會卡在生成中
func TestChatStoppedMidway(t *testing.T) {
	h := newChatHarness(t)
	run := serverConv{ID: "c3", Name: "範例聊天二", Updated: "2026-11-20T16:23:40.1Z", Created: "2026-11-20T16:23:40Z"}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "範例聊天二"}}, []serverConv{run})
	h.step(time.Second, "code", nil, []serverConv{run})
	stop := run
	stop.Updated, stop.Settled = "2026-11-20T16:23:43.3Z", "2026-11-20T16:23:43Z"
	h.step(2*time.Second, "code", nil, []serverConv{stop})
	if got := h.light("app:claude:bg:範例聊天二"); got == "working" {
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
	mon := []Item{{Key: "app:claude:bg:範例四", AI: "claude", Gen: true, Buttons: []string{"範例四"}}}
	h.now = h.now.Add(time.Second)
	h.chats.Observe(mon, "chat")
	h.chats.ApplyServer(false, 401, "", nil)
	got := h.chats.Merge(mon)
	if len(got) != 1 || got[0].Key != "app:claude:bg:範例四" || !got[0].Gen {
		t.Fatalf("讀不到伺服器時要原樣通過：%+v", got)
	}
}

// 同名的 monitor 背景項目換成伺服器的；在等你允許的黃燈沿用 monitor 的
func TestChatMergeReplacesSameTitleKeepsReview(t *testing.T) {
	h := newChatHarness(t)
	conv := []serverConv{{ID: "c1", Name: "範例文件標題之三", Updated: "2026-11-20T16:23:12Z", Created: "2026-11-20T16:23:12Z"}}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "範例文件標題之三"}}, conv)
	mon := []Item{
		{Key: "app:claude", AI: "claude", View: "別的"},
		{Key: "app:claude:bg:範例文件標題之三", AI: "claude", Gen: true, Review: true, ReviewSince: 123, Buttons: []string{"範例文件標題之三"}},
		{Key: "app:claude:bg:另一個", AI: "claude", Gen: true, Buttons: []string{"另一個"}},
	}
	h.now = h.now.Add(time.Second)
	h.chats.Observe(mon, "chat")
	got := h.chats.Merge(mon)
	n, other := 0, false
	for _, it := range got {
		if it.Key == "app:claude:bg:範例文件標題之三" {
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
	conv := []serverConv{{ID: "c1", Name: "範例四", Updated: "2026-11-20T16:17:00Z", Created: "2026-11-20T16:16:59Z"}}
	h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "範例四"}}, conv)
	for i := 0; i < chatMissLimit; i++ {
		h.step(2*time.Second, "code", nil, []serverConv{})
	}
	if h.light("app:claude:bg:範例四") != "-" {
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

// 審查（2026-11-29）：App 視窗隱藏、或你在別的程式時，畫面上停著同名的聊天也不算你看過了（不然背景完成一下就熄）
func TestChatDoneNotReadWhenAppHiddenOrBackground(t *testing.T) {
	for _, tc := range []struct {
		name            string
		focused, hidden bool
	}{{"隱藏", false, true}, {"在別的程式", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newChatHarness(t)
			conv := func(set string) []serverConv {
				return []serverConv{{ID: "c1", Name: "範例四", Updated: "2026-11-20T16:17:00Z", Settled: set, Created: "2026-11-20T16:16:59Z"}}
			}
			h.step(time.Second, "chat", []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "範例四"}}, conv(""))
			h.step(2*time.Second, "code", []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "Code 對話"}}, conv(""))
			if got := h.light("app:claude:bg:範例四"); got != "working" {
				t.Fatalf("Code 模式：應該是生成中：%s", got)
			}
			away := []Item{{Key: "app:claude", AI: "claude", Focused: tc.focused, Hidden: tc.hidden, View: "範例四"}}
			h.step(2*time.Second, "chat", away, conv("2026-11-20T16:18:00Z"))
			h.step(20*time.Second, "chat", away, conv("2026-11-20T16:18:00Z"))
			if got := h.light("app:claude:bg:範例四"); got != "done" {
				t.Fatalf("你沒在看，完成要一直亮：%s", got)
			}
			// 回到 App（前景、看得到）才算看過
			front := []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "範例四"}}
			h.step(time.Second, "chat", front, conv("2026-11-20T16:18:00Z"))
			h.step(11*time.Second, "chat", front, conv("2026-11-20T16:18:00Z"))
			if got := h.light("app:claude:bg:範例四"); got == "done" {
				t.Fatalf("回到 App 看過後應該熄：%s", got)
			}
		})
	}
}

// 審查（2026-11-29）：App 剛送出的新對話還叫「未命名」時，網頁版也有新對話在寫 → 兩個都對得上，不猜；
// 只有一個候選才追蹤，而且同時只認一個
func TestChatPlaceholderNeedsSingleCandidate(t *testing.T) {
	h := newChatHarness(t)
	unnamed := []Item{{Key: "app:claude", AI: "claude", Focused: true, Gen: true, View: "New chat"}}
	codeMon := []Item{{Key: "app:claude", AI: "claude", Focused: true, View: "Code 對話"}}
	two := []serverConv{
		{ID: "a", Name: "", Updated: "2026-11-20T16:16:51Z", Created: "2026-11-20T16:16:51Z"},
		{ID: "w", Name: "", Updated: "2026-11-20T16:16:50Z", Created: "2026-11-20T16:16:50Z"},
	}
	h.step(time.Second, "chat", unnamed, two)
	h.step(time.Second, "code", codeMon, two)
	if n := len(h.chats.tracks); n != 0 {
		t.Fatalf("兩個候選不該追蹤任何一個：%d", n)
	}

	h = newChatHarness(t)
	one := []serverConv{{ID: "a", Name: "", Updated: "2026-11-20T16:16:51Z", Created: "2026-11-20T16:16:51Z"}}
	h.step(time.Second, "chat", unnamed, one)
	if n := len(h.chats.tracks); n != 1 {
		t.Fatalf("只有一個候選：應該追蹤它：%d", n)
	}
	// 伺服器那邊改名了、App 還是 New chat；網頁版又開了一個新對話 → 不是 App 這個
	later := []serverConv{
		{ID: "a", Name: "範例聊天二", Updated: "2026-11-20T16:16:55Z", Created: "2026-11-20T16:16:51Z"},
		{ID: "w", Name: "", Updated: "2026-11-20T16:16:56Z", Created: "2026-11-20T16:16:56Z"},
	}
	h.step(2*time.Second, "chat", unnamed, later)
	if _, ok := h.chats.tracks["w"]; ok {
		t.Fatal("已經靠「未命名」追蹤一個了，網頁版的新對話不該被認進來")
	}
}

// unsettled 的清理：連續 chatMissLimit 次不在列表才丟（刪掉了），寫完就丟，關掉同步時清空；
// 丟掉之後同一個沒有 last_settled_at 的舊對話又出現，照樣當成格式異常
func TestChatUnsettledCleanup(t *testing.T) {
	h := newChatHarness(t)
	cre := h.now.Format(time.RFC3339Nano)
	conv := serverConv{ID: "c1", Name: "聊天", Updated: cre, Created: cre}
	apply := func(convs ...serverConv) bool {
		h.chats.ApplyServer(true, 200, h.now.Format(time.RFC1123), convs)
		return h.chats.Status()["status"] != -3
	}
	unsettled := func() bool {
		h.chats.mu.Lock()
		defer h.chats.mu.Unlock()
		_, ok := h.chats.unsettled["c1"]
		return ok
	}
	if !apply(conv) || !unsettled() {
		t.Fatal("剛建立、還沒寫完：要記著")
	}
	h.now = h.now.Add(11 * time.Minute)
	for i := 1; i < chatMissLimit; i++ {
		apply()
		if !unsettled() {
			t.Fatalf("空列表 %d 次就丟掉了", i)
		}
	}
	if !apply(conv) || !unsettled() {
		t.Fatal("回來了：繼續記著、不算異常")
	}
	for i := 0; i < chatMissLimit; i++ {
		apply()
	}
	if unsettled() {
		t.Fatal("連續不在列表要丟")
	}
	if apply(conv) {
		t.Fatal("丟掉之後、建立超過 10 分鐘又沒有 last_settled_at：要當成格式異常")
	}
	// 寫完就丟
	g := newChatHarness(t)
	h = g
	cre = h.now.Format(time.RFC3339Nano)
	conv = serverConv{ID: "c1", Name: "聊天", Updated: cre, Created: cre}
	apply(conv)
	done := conv
	done.Settled, done.HasSettled = h.now.Add(time.Minute).Format(time.RFC3339), true
	apply(done)
	if unsettled() {
		t.Fatal("寫完了要丟")
	}
	// 關掉同步：清空
	apply(conv)
	h.chats.SetEnabled(false)
	if unsettled() {
		t.Fatal("關掉同步要清空")
	}
}

// 從啟動起一次都讀不到：連續失敗 3 次要說一次（以前紀錄裡完全看不到），之後不重複；恢復時再說
func TestClaudeChatsReportsNeverWorking(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	c := NewClaudeChats(func() time.Time { return now })
	var got []string
	for i := 0; i < 8; i++ {
		ok := i >= 6
		if changed, healthy := c.ApplyServer(ok, 200, now.Format(time.RFC1123), nil); changed {
			got = append(got, fmt.Sprint(i, healthy))
		}
	}
	if strings.Join(got, ",") != "2 false,6 true" {
		t.Fatal(got)
	}
}
