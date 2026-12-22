package main

// Claude App 一般聊天：用 claude.ai 伺服器的對話列表補上畫面讀不到的狀態（AIMonitor 1.18.0，2026-11-21 實測）。
//
// Claude App 5.x / 6.x 在 Code 模式時，畫面上完全沒有聊天的狀態（monitor.ps1 讀不到）；聊天模式下背景對話用工具時
// 側邊欄也不標「執行中」。伺服器的對話列表（設定視窗那個 claude.ai 網頁讀，ui.js __aimonConv）每個對話有
// updated_at、last_settled_at：
//   - 新對話生成中 last_settled_at 是空的，寫完那一秒填上
//   - 續聊舊對話：updated_at 先往前跳、last_settled_at 停在上次，寫完時換成新的值
//   - 用工具（Claude Docs）整段都還沒填；中途按停止也會馬上填上（不會卡在生成中）
//   延遲約 2 秒。last_settled_at 只到秒、updated_at 有微秒，寫完時也可能差 1 秒 → 不比大小，
//   「結束」= last_settled_at 變成跟開始追蹤時不同的非空值。last_read_at 幾乎都等於結束時間，分不出看過沒，不用。
//
// 只在有聊天可能在跑的時候讀（畫面上的聊天在生成、monitor 記著背景聊天、這裡在追蹤的還沒結束），每 2 秒一次。
// 開始追蹤要有本機佐證（App 剛剛顯示同名的聊天在跑），避免把網頁版、改名、加星號這些也當成生成。
// 讀不到（沒登入、斷網、欄位不見）就整個不用，照舊用 monitor 的結果，不推測。
// 只用標題與時間；對話 ID 只在記憶體裡，不寫進紀錄。

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	chatPollEvery   = 2 * time.Second
	chatArmFor      = 30 * time.Second // 最後一次有理由讀之後，再讀多久
	chatLocalWindow = 20 * time.Second // App 畫面說它在跑之後多久內，伺服器的在跑可以對上
	chatNewWindow   = 3 * time.Minute  // 還沒結束過的新對話：建立多久內才算這次的生成
	chatFailLimit   = 3                // 連續讀不到幾次就不用伺服器的資料
	chatMissLimit   = 3                // 追蹤中的對話連續幾次不在列表裡（刪掉了）就丟掉
	chatViewedKeep  = 10 * time.Second // 你點開看過的完成，再留多久（state.go 亮 8 秒）
	chatFreshAge    = 10 * time.Minute // 沒有 last_settled_at 的對話，第一次看到時建立多久內才算「還在寫」
	chatRunGap      = 5 * time.Second  // App 說它在跑的紀錄中斷超過這麼久，就算另一次
	chatDoneKeep    = 12 * time.Hour
	chatAwayArm     = 10 * time.Minute // monitor 記著的背景聊天最多讓這裡讀多久
)

// 頁面端（ui.js）只挑這幾個欄位傳過來
type serverConv struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Updated string `json:"upd"`
	Settled string `json:"set"` // "" = 還沒結束過
	Created string `json:"cre"`
	// 回應裡有沒有 last_settled_at 這個欄位（值可以是空的）；沒有 = 還沒寫完的新對話，或 claude.ai 改版了（schemaOKLocked）
	HasSettled bool `json:"hs"`
}

type chatTrack struct {
	key         string // 第一次送出時決定，之後改名也不換（換 key 的話 AIMonitor 會當成新出現的舊完成，不亮）
	name        string
	baseSettled string
	running     bool
	genSince    int64
	finishedAt  int64
	viewedAt    int64
	missing     int
	viaPH       bool // 開始追蹤時 App 只說「未命名」的聊天在跑（沒有標題可比對）
}

type ClaudeChats struct {
	mu         sync.Mutex
	now        func() time.Time
	enabled    bool
	tracks     map[string]*chatTrack // 對話 ID →
	localRun   map[string]int64      // 標題 → App 畫面最後一次說它在跑（停止鈕 / 側邊欄執行中）
	localFirst map[string]int64      // 標題 → 這一次在跑從什麼時候開始看到
	unsettled  map[string]int        // 剛建立時就看過、一直沒有 last_settled_at 的對話 ID（跨過 10 分鐘也不算異常）→ 連續幾次不在列表
	awayFirst  map[string]int64      // monitor 記著、不知道狀態的背景聊天 → 第一次看到的時間
	mode, view string                // monitor 回報的 Claude App 模式、畫面上的對話標題
	viewHidden bool                  // App 視窗隱藏了（畫面停在隱藏那一刻，view 不可信）
	viewFront  bool                  // App 在前景（你真的在看）
	armedUntil int64
	lastPoll   int64
	everOK     bool
	reported   int // 上次告訴呼叫端的狀態：0 還沒說過、1 讀得到、-1 讀不到
	failStreak int
	lastStatus int
}

func NewClaudeChats(now func() time.Time) *ClaudeChats {
	if now == nil {
		now = time.Now
	}
	return &ClaudeChats{now: now, enabled: true, tracks: map[string]*chatTrack{}, localRun: map[string]int64{}, localFirst: map[string]int64{}, unsettled: map[string]int{}}
}

func (c *ClaudeChats) SetEnabled(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enabled = on
	if !on {
		c.tracks, c.unsettled = map[string]*chatTrack{}, map[string]int{}
		c.everOK, c.failStreak, c.reported = false, 0, 0
	}
}

func bgTitle(it Item) string {
	if len(it.Buttons) > 0 && it.Buttons[0] != "" {
		return it.Buttons[0]
	}
	return strings.TrimPrefix(it.Key, "app:claude:bg:")
}

func isPlaceholderTitle(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "未命名", "untitled", "new chat", "新對話":
		return true
	}
	return false
}

// 每次畫面偵測（monitor.ps1，每秒）：記下 App 說在跑的聊天，決定要不要讀伺服器
func (c *ClaudeChats) Observe(items []Item, mode string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now().UnixMilli()
	c.mode, c.view, c.viewHidden, c.viewFront = mode, "", false, false
	arm := false
	seenAway := map[string]int64{}
	tracked := map[string]bool{}
	for _, t := range c.tracks {
		tracked[t.name] = true
		if t.running {
			arm = true
		}
	}
	for _, it := range items {
		switch {
		case it.Key == "app:claude":
			c.view, c.viewHidden, c.viewFront = it.View, it.Hidden, it.Focused && !it.Hidden
			if it.Gen && mode == "chat" {
				title := it.View
				if isPlaceholderTitle(title) {
					title = "未命名"
				}
				c.noteRunLocked(title, now)
				arm = true
			}
		case strings.HasPrefix(it.Key, "app:claude:bg:"):
			title := bgTitle(it)
			if it.Gen {
				if isPlaceholderTitle(title) {
					title = "未命名"
				}
				c.noteRunLocked(title, now)
				arm = true
			} else if it.FinishedAt == 0 && !tracked[title] {
				// monitor 記著、不知道狀態的（Code 模式、用工具時）：最多讀 10 分鐘（monitor 會記到 6 小時，對不上伺服器的話不要一直讀）
				first, ok := c.awayFirst[title]
				if !ok {
					first = now
				}
				seenAway[title] = first
				if now-first < chatAwayArm.Milliseconds() {
					arm = true
				}
			}
		}
	}
	for k, t := range c.localRun {
		if now-t > chatLocalWindow.Milliseconds() {
			delete(c.localRun, k)
			delete(c.localFirst, k)
		}
	}
	c.awayFirst = seenAway
	if arm {
		c.armedUntil = now + chatArmFor.Milliseconds()
	}
}

func (c *ClaudeChats) noteRunLocked(title string, now int64) {
	if last, ok := c.localRun[title]; !ok || now-last > chatRunGap.Milliseconds() {
		c.localFirst[title] = now
	}
	c.localRun[title] = now
}

func (c *ClaudeChats) localRecentLocked(title string, now int64) bool {
	t, ok := c.localRun[title]
	return ok && now-t <= chatLocalWindow.Milliseconds()
}

// 現在要不要讀一次（呼叫了就算讀了）
func (c *ClaudeChats) ShouldPoll() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now().UnixMilli()
	if !c.enabled || now >= c.armedUntil || now-c.lastPoll < chatPollEvery.Milliseconds() {
		return false
	}
	c.lastPoll = now
	return true
}

func parseServerTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := http.ParseTime(s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// 跟上次說的不一樣才算變了。從啟動起一次都沒讀到過的，連續失敗 chatFailLimit 次也要說一次（以前完全沒有紀錄，看不出這個功能沒在作用）
func (c *ClaudeChats) reportLocked() (changed, healthy bool) {
	healthy = c.healthyLocked()
	now := c.reported
	if healthy {
		now = 1
	} else if c.failStreak >= chatFailLimit {
		now = -1
	}
	changed = now != c.reported
	c.reported = now
	return changed, healthy
}

// 伺服器的回應。ok = false：讀不到（status 是 HTTP 狀態，或負數 = 頁面端的錯誤）。回傳健康狀態有沒有變（要不要記紀錄）
func (c *ClaudeChats) ApplyServer(ok bool, status int, serverNow string, convs []serverConv) (changed bool, healthy bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now().UnixMilli()
	sNow, okNow := parseServerTime(serverNow)
	if ok && !c.schemaOKLocked(convs, sNow, okNow) {
		ok, status = false, -3
	}
	c.lastStatus = status
	if !ok {
		c.failStreak++
		return c.reportLocked()
	}
	c.failStreak, c.everOK = 0, true
	names := map[string]int{}
	for _, v := range convs {
		names[displayName(v.Name)]++
	}
	seen := map[string]bool{}
	var phCand []serverConv // 只有「未命名」佐證的新對話
	for _, v := range convs {
		seen[v.ID] = true
		name := displayName(v.Name)
		if t := c.tracks[v.ID]; t != nil {
			t.missing = 0
			t.name = name
			if t.running && v.Settled != "" && v.Settled != t.baseSettled {
				t.running, t.finishedAt, t.baseSettled = false, now, v.Settled // 寫完了（或按了停止）
				if t.viaPH && c.localFirst["未命名"] <= t.genSince {
					delete(c.localRun, "未命名") // 那個「未命名」就是它，寫完了就不能再拿去配別的對話
				}
			} else if ok, ph := c.startEvidenceLocked(v, name, names, sNow, okNow, now); !t.running && ok && !ph {
				// 同一個對話又開始新的一輪（續聊）：updated_at 跳到結束時間之後、App 也說它在跑
				t.running, t.genSince, t.finishedAt, t.viewedAt, t.baseSettled, t.viaPH = true, now, 0, 0, v.Settled, false
			}
			continue
		}
		if ok, ph := c.startEvidenceLocked(v, name, names, sNow, okNow, now); ok && ph {
			phCand = append(phCand, v)
		} else if ok {
			c.tracks[v.ID] = &chatTrack{key: "app:claude:bg:" + name, name: name, baseSettled: v.Settled, running: true, genSince: now}
			// App 的「未命名」拿到標題了：換標題前的「未命名」就是它，不能再拿去配別的（網頁版開的）對話。
			// 看到標題之後又出現的「未命名」是另一個新對話，留著
			if v.Settled == "" && c.localRun["未命名"] <= c.localFirst[name] {
				delete(c.localRun, "未命名")
			}
		}
	}
	// App 只說「未命名」在跑（剛送出、還沒標題）：沒有標題可比對，伺服器剛好只有一個候選才是它；
	// 網頁版 / 別的裝置同時也開了新對話時兩個都對得上，不猜。已經有一個靠「未命名」追蹤、還沒結束的，也不再認第二個
	// （它改名後 App 那邊可能還是「未命名」，這時新出現的對話是別的地方開的）
	if len(phCand) == 1 && c.localRecentLocked("未命名", now) {
		busy := false
		for _, t := range c.tracks {
			if t.running && t.viaPH {
				busy = true
			}
		}
		if !busy {
			v := phCand[0]
			name := displayName(v.Name)
			c.tracks[v.ID] = &chatTrack{key: "app:claude:bg:" + name, name: name, baseSettled: v.Settled, running: true, genSince: now, viaPH: true}
		}
	}
	for id, t := range c.tracks {
		if !seen[id] {
			if t.missing++; t.missing >= chatMissLimit {
				delete(c.tracks, id) // 刪掉了（或被擠出列表）
			}
			continue
		}
		if !t.running && t.finishedAt != 0 && now-t.finishedAt > chatDoneKeep.Milliseconds() {
			delete(c.tracks, id)
		}
	}
	return c.reportLocked()
}

// 欄位不見 = claude.ai 改版了，不用這份資料（不然追蹤中的對話永遠等不到結束、燈一直亮生成中）。
// 還沒寫完的新對話本來就沒有 last_settled_at：列表裡有任何一個對話有它就好；一個都沒有時（帳號的第一個對話還在寫），
// 每個都要是剛建立的，或剛建立時就看過、一直還沒寫完的（寫超過 10 分鐘）。舊對話也沒有 = 改版了。
// 記著的對話這次不在列表裡（伺服器偶爾回空列表、被擠出前 30 個）先留著，跟 tracks 一樣連續 chatMissLimit 次才丟：
// 以前一次空列表就清掉，之後原對話回來時已建立超過 10 分鐘，被當成改版（-3），完成燈也沒亮。寫完（有 last_settled_at）就丟
func (c *ClaudeChats) schemaOKLocked(convs []serverConv, sNow time.Time, okNow bool) bool {
	if !okNow {
		sNow = c.now()
	}
	any, allNew := false, true
	next := map[string]int{}
	present := map[string]bool{}
	for _, v := range convs {
		present[v.ID] = true
		if v.HasSettled || v.Settled != "" {
			any = true
			continue
		}
		cre, okC := parseServerTime(v.Created)
		if _, known := c.unsettled[v.ID]; known || okC && sNow.Sub(cre) < chatFreshAge {
			next[v.ID] = 0
		} else {
			allNew = false
		}
	}
	if !any && !allNew {
		return false
	}
	for id, miss := range c.unsettled {
		if !present[id] && miss+1 < chatMissLimit {
			next[id] = miss + 1
		}
	}
	c.unsettled = next
	return true
}

func displayName(n string) string {
	if isPlaceholderTitle(n) {
		return "未命名"
	}
	return n
}

// 伺服器說它在跑、而且 App 畫面剛剛也說同名的聊天在跑，才開始追蹤。
// ph = 只對上 App 的「未命名」（沒有標題可比對，呼叫端要確認候選只有一個）
func (c *ClaudeChats) startEvidenceLocked(v serverConv, name string, names map[string]int, sNow time.Time, okNow bool, now int64) (ok, ph bool) {
	upd, okU := parseServerTime(v.Updated)
	if !okU {
		return false, false
	}
	local := func(title string) bool { return c.localRecentLocked(title, now) }
	if v.Settled == "" {
		// 還沒結束過的新對話：建立不久，App 剛剛顯示它（或還沒標題的新對話）在跑
		cre, okC := parseServerTime(v.Created)
		if okNow && okC && sNow.Sub(cre) > chatNewWindow {
			return false, false
		}
		if name != "未命名" && local(name) {
			return true, false
		}
		if local("未命名") {
			return true, true
		}
		return false, false
	}
	// 續聊：updated_at 比上次結束晚（只到秒的結束時間，留 2 秒），同名的只有一個，App 剛剛說它在跑
	set, okS := parseServerTime(v.Settled)
	if !okS || upd.Sub(set) < 2*time.Second || names[name] != 1 {
		return false, false
	}
	return local(name), false
}

func (c *ClaudeChats) healthyLocked() bool {
	return c.enabled && c.everOK && c.failStreak < chatFailLimit
}

// 把伺服器追蹤的聊天併進偵測結果：同名的 monitor 背景項目換成這裡的（等你允許的黃燈沿用 monitor 的），
// 正在看的那個交給 app:claude。讀不到伺服器時原樣通過
func (c *ClaudeChats) Merge(items []Item) []Item {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.healthyLocked() || len(c.tracks) == 0 {
		return items
	}
	now := c.now().UnixMilli()
	byName := map[string]*chatTrack{}
	for _, t := range c.tracks {
		byName[t.name] = t
		if k := strings.TrimPrefix(t.key, "app:claude:bg:"); k != t.name {
			byName[k] = t
		}
	}
	review := map[*chatTrack]Item{}
	out := make([]Item, 0, len(items)+len(c.tracks))
	for _, it := range items {
		if strings.HasPrefix(it.Key, "app:claude:bg:") {
			if t := byName[bgTitle(it)]; t != nil {
				if it.Review {
					review[t] = it
				}
				continue
			}
		}
		out = append(out, it)
	}
	for id, t := range c.tracks {
		// 畫面上就是它（去重）：視窗隱藏時畫面停在隱藏那一刻，不算。
		// 你看過了（熄燈）：還要 App 在前景；你在別的程式時畫面上照樣是它，但你沒看到它寫完
		onScreen := c.mode == "chat" && c.view != "" && c.view == t.name && !c.viewHidden
		viewed := onScreen && c.viewFront
		if onScreen && t.running {
			continue // 畫面上的它在跑：app:claude（停止鈕）負責
		}
		it := Item{Key: t.key, AI: "claude", Gen: t.running, GenSince: t.genSince, FinishedAt: t.finishedAt, Buttons: []string{t.name}}
		if viewed && !t.running {
			if t.viewedAt == 0 {
				t.viewedAt = now
			}
			it.Focused = true // 點開看了：state.go 再亮 8 秒就熄
		}
		if t.viewedAt != 0 && now-t.viewedAt > chatViewedKeep.Milliseconds() {
			delete(c.tracks, id)
			continue
		}
		if r, ok := review[t]; ok && t.running {
			it.Review, it.ReviewSince = true, r.ReviewSince
		}
		out = append(out, it)
	}
	return out
}

// 設定視窗顯示用
func (c *ClaudeChats) Status() map[string]interface{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	run := 0
	for _, t := range c.tracks {
		if t.running {
			run++
		}
	}
	return map[string]interface{}{"enabled": c.enabled, "ok": c.healthyLocked(), "failing": c.enabled && c.failStreak >= chatFailLimit, "status": c.lastStatus, "running": run}
}
