package main

// 狀態整合：把偵測結果（App / 瀏覽器分頁）與 Claude 額度組合成要送給螢幕的畫面。
// 這個檔案不依賴 Windows，可以在任何平台跑單元測試。

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	doneShowWhenViewed = 8 * time.Second  // 正在看的 App / 分頁完成時，綠燈亮 8 秒
	ccSeenWindow       = 4 * time.Second  // Claude Code 完成的同時、桌面 App 的停止鈕也消失 → 是你正在看的對話
	appLag             = 6 * time.Second  // 畫面偵測（Claude App）比 Claude Code hooks 晚多久才跟上狀態
	doneOnTop          = time.Minute      // 背景完成後，在主燈最上面停留多久（之後排到生成中後面，避免來回對話時看不到呼吸燈）
	quotaFresh         = 15 * time.Minute // 額度資料多久內算有效
	forever            = int64(1) << 62
)

// 偵測程式（scan.go）回報的一個項目
type Item struct {
	Key         string   `json:"key"` // app:claude、web:chatgpt …
	AI          string   `json:"ai"`
	Focused     bool     `json:"focused"`
	Gen         bool     `json:"gen"`
	GenSince    int64    `json:"genSince"`
	Review      bool     `json:"review"`
	ReviewSince int64    `json:"reviewSince"`
	FinishedAt  int64    `json:"finishedAt"`
	Failed      bool     `json:"failed"` // 上一次是出錯結束：完成時改亮紅燈
	Msg         string   `json:"msg"`    // 錯誤的短字（螢幕顯示）
	Asking      bool     `json:"asking"` // 需審核是因為 Claude 問你問題（等你回覆），不是權限提示
	Buttons     []string `json:"buttons"`
	View        string   `json:"view"`           // 桌面 App 畫面上的對話標題（ChatGPT App 用來跟 Codex 紀錄配對）
	Conv        string   `json:"conv,omitempty"` // ChatGPT App：那個對話在側邊欄的編號（標題會變、會重複，配對用這個）
	Hidden      bool     `json:"hidden"`         // 桌面 App 的視窗隱藏了（縮到系統匣）：讀到的畫面停在隱藏那一刻

	doneUntil int64 // 完成 / 錯誤亮到何時；forever = 你還沒看過（背景發生的）
	// 第一次出現就已經完成，但來源確定是這次執行期間才發生、還沒回報過的完成（Codex 舊對話在兩次掃描之間開始又完成）：
	// 照樣亮燈、算統計。沒有這個的話第一次出現的完成一律當成程式剛啟動時看到的舊狀態
	freshFin  bool
	pairedFin int64 // app:claude：這次完成已經併到對應的 Claude Code 對話
	// Claude Code 對話確定是在 Orca 裡跑的：不會是 Claude App 畫面上的那個，不跟 app:claude 配對
	notInApp bool
	told     bool   // 這次完成已經用黃燈提醒過你（Claude App 在等你回答），或你標過已讀：不亮綠燈
	hold     bool   // 剛做完，還不知道該亮綠燈還是黃燈：畫面先不換（只影響顯示，統計和配對照真正的完成時間）
	usedAt   int64  // 最近一次在用的時間（開始、完成、還在跑）；來源可以先給一個
	here     bool   // 確定你正在看這個資料夾（問過 Orca），不是只知道終端機在前景；只有 quiet 用
	quiet    bool   // 忘掉的 Claude Code 對話，只記得你在這個資料夾用過 Claude：不亮燈、不列在設定視窗
	quota    string // 額度看哪一份（SetQuota 的 key），空的 = 跟 AI 同名那份。Antigravity CLI 亮 Gemini 的燈，但額度是自己的（agy.go）
}

func (it *Item) quotaKey() string {
	if it.quota != "" {
		return it.quota
	}
	return it.AI
}

type Quota struct {
	P5, PW float64 // -1 = 沒資料
	R5, RW int64   // 重置時間 epoch 秒
	T      time.Time
	// 設定視窗顯示的週期標籤（Gemini 的「今天」、ChatGPT 的「本月（30 天）」等），跟數字一起存進 quota.json：
	// 重開後背景網頁還沒讀到之前，快取的額度才不會被標成預設的「5 小時 / 本週」
	SLabel string `json:",omitempty"`
	WLabel string `json:",omitempty"`
}

type Frame struct {
	AI       string          `json:"ai"`
	St       string          `json:"st"`
	Msg      string          `json:"msg"`
	Age      int64           `json:"age"`
	Now      int64           `json:"now"`
	O        [][]string      `json:"o"`
	P5       *float64        `json:"p5,omitempty"`
	PW       *float64        `json:"pw,omitempty"`
	Red      int             `json:"red"` // 額度幾 % 以上螢幕顯示紅色（跟著額度重置提醒的門檻），0 = 不變紅
	R5       int64           `json:"r5,omitempty"`
	RW       int64           `json:"rw,omitempty"`
	TZ       int             `json:"tz"`             // 時區（秒），螢幕保護的時鐘用
	Saver    int             `json:"saver"`          // 螢幕保護分鐘數（0 = 關閉）
	SaverSec int             `json:"ss,omitempty"`   // 螢幕保護秒數（> 0 時韌體 1.10.47 起用這個、不看分鐘數；現在只有 30）
	Bri      int             `json:"bri,omitempty"`  // 背光亮度 5-255
	Rot      int             `json:"rot"`            // 螢幕方向 0-3（×90°）
	ARot     int             `json:"arot"`           // 1 = 有陀螺儀的螢幕（AMOLED）自動轉向，不理 rot
	Led      int             `json:"led"`            // 外接 WS2812 亮度 0-100（0 = 關閉）
	Mic      *int            `json:"mic,omitempty"`  // AMOLED 的 USB 麥克風：1 = 開、0 = 關（螢幕重開回一般 USB）；其他螢幕不送
	MG       *int            `json:"mg,omitempty"`   // 麥克風增益 0-14（ES7210，10 = 30 dB），只送給 AMOLED
	AV       *uint32         `json:"av,omitempty"`   // AMOLED 自訂動畫：要顯示哪一份（CRC32，0 = 原作者的 Clawd）
	D        [][]interface{} `json:"d,omitempty"`    // 今日統計 [[ai, 次數, 秒數], ...]
	Note     string          `json:"note,omitempty"` // 額度重置提醒（螢幕上的短字）
	NK       string          `json:"nk,omitempty"`   // soon / reset
	Upd      string          `json:"upd,omitempty"`  // 電腦端有新版：版本號，螢幕只在時鐘頁顯示（韌體 1.13.2 起）
	quota    string          // 這個畫面的額度是哪一份（Item.quotaKey），不送給螢幕
}

type Finish struct {
	AI  string
	Dur time.Duration
}

type pendingFinish struct {
	Finish
	at int64 // 完成時間
}

type State struct {
	mu        sync.Mutex
	pending   []pendingFinish  // Claude App 的完成：等幾秒確認不是 Claude Code 同一個對話，才算進統計
	genAcc    map[string]int64 // 每個項目這次生成累積的毫秒數（不含需審核）
	lastScan  int64
	done      []Finish
	items     map[string]*Item
	quota     map[string]*Quota
	quotaPath string            // 額度存檔（quotastore.go），空的 = 不存
	hist      *QuotaHist        // 額度歷史（quotahist.go，統計分頁的曲線），nil = 不記
	lastView  string            // 你最後在看的 AI（切到別的程式後，大家都待命時主畫面還是它）
	lastItem  map[string]string // 每家 AI 最後一次當主畫面的是哪個項目（idleItem）
	shown     string            // 主畫面現在顯示哪一份額度
	now       func() time.Time
}

func NewState() *State {
	return &State{genAcc: map[string]int64{}, items: map[string]*Item{}, quota: map[string]*Quota{}, lastItem: map[string]string{}, now: time.Now}
}

// 主燈的優先順序：「你沒看到的事」優先，你正在看的對話自己看得到。
//
//	70 背景需審核      60 正在看的需審核
//	50 背景錯誤（沒看過）  40 背景完成（沒看過，完成後 1 分鐘內）
//	30 背景生成中      20 正在看的生成中
//	15 背景完成（沒看過，超過 1 分鐘：還是一直亮，但沒有 AI 在跑時才輪到主燈）
//	10 看過的錯誤 / 完成（亮 8 秒）  0 待機
func rank(it *Item, st string, nowMs int64) int {
	switch st {
	case "review":
		if it.Focused {
			return 60
		}
		return 70
	case "error", "done":
		if it.doneUntil != forever {
			return 10
		}
		if st == "error" {
			return 50
		}
		if nowMs-it.FinishedAt > doneOnTop.Milliseconds() {
			return 15
		}
		return 40
	case "working":
		if it.Focused {
			return 20
		}
		return 30
	}
	return 0
}

// 有明確開始事件的來源（hooks、對話紀錄、Orca）：沒完成就停、之後又開始 = 新的一輪。
// 看畫面判斷的（app: / web: / ext:）不算：背景聊天用工具時「執行中」會暫時不見、切去別的對話再回來，都還是同一輪
func exactStart(key string) bool {
	return strings.HasPrefix(key, "cc:") || strings.HasPrefix(key, "cx:") || strings.HasPrefix(key, "or:")
}

// 套用偵測程式的一次回報。回傳剛完成的項目要重讀哪一份額度（quotaKey）
func (s *State) ApplyScan(list []Item) (finished []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := s.now().UnixMilli()
	dt := nowMs - s.lastScan
	if s.lastScan == 0 || dt < 0 || dt > 3000 {
		dt = 0 // 太久沒掃描（電腦睡眠等）就不算
	}
	s.lastScan = nowMs
	seen := map[string]bool{}
	for i := range list {
		it := list[i]
		seen[it.Key] = true
		prev := s.items[it.Key]
		if prev != nil && prev.Gen && !prev.Review {
			s.genAcc[it.Key] += dt
		}
		// 新的一輪：上一輪被你停掉的話沒有「完成」，秒數不能算到這一輪。
		// Codex 停掉馬上重送時，兩件事可能在同一次讀到（前後都是生成中、開始時間不同）；同時還讀到完成的話，秒數是那一輪的，下面會算進去。
		// Claude Code 生成中再送一則訊息也會換開始時間，但還是同一輪，所以只看 cx
		if prev != nil && it.Gen && it.GenSince != prev.GenSince && exactStart(it.Key) &&
			(!prev.Gen || strings.HasPrefix(it.Key, "cx:") && it.FinishedAt == prev.FinishedAt) {
			s.genAcc[it.Key] = 0
		}
		it.usedAt = max(it.usedAt, it.GenSince, it.ReviewSince, it.FinishedAt)
		if prev != nil {
			it.usedAt = max(it.usedAt, prev.usedAt)
		}
		if it.Gen || it.Review {
			it.usedAt = max(it.usedAt, nowMs)
		}
		newFin := false
		if prev != nil {
			it.doneUntil, it.pairedFin = prev.doneUntil, prev.pairedFin
			newFin = it.FinishedAt != 0 && it.FinishedAt != prev.FinishedAt
		} else if it.FinishedAt != 0 && it.freshFin {
			newFin = true
			if it.GenSince > 0 && it.GenSince <= it.FinishedAt {
				s.genAcc[it.Key] = it.FinishedAt - it.GenSince // 沒看到它生成：用來源記的開始、完成時間
			}
		} else if it.FinishedAt != 0 && !it.Failed {
			it.doneUntil = 0 // 程式剛啟動時看到的舊完成狀態不亮
		} else if it.Failed {
			it.doneUntil = forever // 錯誤要等你看過（或長按 BOOT）才熄
		}
		if newFin {
			finished = append(finished, it.quotaKey())
			fin := Finish{it.AI, time.Duration(s.genAcc[it.Key]) * time.Millisecond}
			if it.Key == "app:claude" {
				s.pending = append(s.pending, pendingFinish{fin, it.FinishedAt})
			} else {
				s.done = append(s.done, fin)
			}
			s.genAcc[it.Key] = 0
			if it.Focused {
				it.doneUntil = nowMs + doneShowWhenViewed.Milliseconds() // 你看著它完成：亮 8 秒
			} else {
				it.doneUntil = forever // 背景完成：等你切回去看（或長按 BOOT）才熄
			}
		}
		if it.Gen || it.told {
			it.doneUntil = 0
		}
		// 切回來看了：綠燈再亮 8 秒就熄
		if it.Focused && it.doneUntil == forever {
			it.doneUntil = nowMs + doneShowWhenViewed.Milliseconds()
		}
		cp := it
		s.items[it.Key] = &cp
	}
	for k := range s.items {
		if !seen[k] {
			delete(s.items, k)
			delete(s.genAcc, k)
		}
	}
	s.matchClaudeApp()
	s.flushPending(nowMs)
	return finished
}

// Claude Code 的 hooks 不會說你正在看哪個對話。在桌面 App 裡跑的對話完成時，
// App 畫面上的「停止」鈕也會同時消失：時間對得上，就是你正在看的那個（只亮 8 秒）
//
// 時間對得上 = 同一個對話：
//   - App 在前景（當時或之後切回來）→ 兩個都算看過，跟 App 一起熄
//   - App 不在前景 → 還是沒看過，但只留 Claude Code 這一項（名稱較清楚），App 那項不重複亮燈
func (s *State) matchClaudeApp() {
	app := s.items["app:claude"]
	if app == nil || app.FinishedAt == 0 {
		return
	}
	for k, it := range s.items {
		if !strings.HasPrefix(k, "cc:") || it.notInApp || it.doneUntil != forever && !it.told || it.FinishedAt == 0 {
			continue
		}
		if d := it.FinishedAt - app.FinishedAt; d <= -ccSeenWindow.Milliseconds() || d >= ccSeenWindow.Milliseconds() {
			continue
		}
		if it.told { // 已經用黃燈提醒過或標過已讀：App 那項（可能晚幾秒才看到停止鈕消失）也不要亮綠燈
			if !app.Failed {
				app.doneUntil, app.pairedFin = 0, app.FinishedAt
			}
			continue
		}
		if app.Focused {
			if app.pairedFin == app.FinishedAt {
				it.doneUntil = s.now().UnixMilli() + doneShowWhenViewed.Milliseconds() // 之後才切回來看：從現在再亮 8 秒
			} else {
				it.doneUntil = it.FinishedAt + doneShowWhenViewed.Milliseconds() // 看著它完成
			}
			if it.Failed {
				app.doneUntil = 0 // 看著它出錯：App 那邊只看到停止鈕消失（像完成），不要蓋掉紅燈
				app.pairedFin = app.FinishedAt
			}
		} else if app.doneUntil == forever || app.pairedFin == app.FinishedAt {
			app.doneUntil = 0 // 同一件事：App 這項不亮
			app.pairedFin = app.FinishedAt
		}
	}
}

// 今日統計：Claude App 的完成等 ccSeenWindow，期間有 Claude Code 對話同時完成 = 同一個對話，只算一次
func (s *State) flushPending(nowMs int64) {
	keep := s.pending[:0]
	for _, p := range s.pending {
		if nowMs-p.at < ccSeenWindow.Milliseconds() {
			keep = append(keep, p)
			continue
		}
		dup := false
		for k, it := range s.items {
			if d := it.FinishedAt - p.at; strings.HasPrefix(k, "cc:") && !it.notInApp && it.FinishedAt != 0 &&
				d > -ccSeenWindow.Milliseconds() && d < ccSeenWindow.Milliseconds() {
				dup = true
			}
		}
		if !dup {
			s.done = append(s.done, p.Finish)
		}
	}
	s.pending = keep
}

// 取出上次以來完成的生成（今日統計用）
func (s *State) TakeFinished() []Finish {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.done
	s.done = nil
	return d
}

// 螢幕上的 BOOT 鍵：全部標為已讀
func (s *State) Acknowledge() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.items {
		it.doneUntil = 0
	}
}

func (s *State) SetQuota(ai string, q Quota) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q.T = s.now()
	s.quota[ai] = &q
	if ai != quotaAgy { // 統計分頁的曲線只有三家
		s.hist.Add(ai, q.P5, q.PW)
	}
	s.saveQuotasLocked()
}

// 主畫面現在顯示哪一份額度
func (s *State) QuotaShown() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shown
}

func (s *State) GetQuota(ai string) *Quota {
	s.mu.Lock()
	defer s.mu.Unlock()
	if q := s.quota[ai]; q != nil {
		c := *q
		return &c
	}
	return nil
}

func status(it *Item, nowMs int64) (string, int64) {
	switch {
	case it.Review:
		return "review", it.ReviewSince
	case it.Gen || it.hold:
		return "working", it.GenSince
	case it.FinishedAt != 0 && nowMs < it.doneUntil && it.Failed:
		return "error", it.FinishedAt
	case it.FinishedAt != 0 && nowMs < it.doneUntil:
		return "done", it.FinishedAt
	case it.FinishedAt != 0:
		return "idle", it.FinishedAt
	default:
		return "idle", nowMs
	}
}

type ranked struct {
	it    *Item
	st    string
	since int64
	rank  int
}

// 大家都待命、主畫面要留在 ai 時用哪一項：你正在看的優先，再來是上次顯示的那一項。
// 同一家可能有好幾項、額度還不是同一份（Gemini 網頁和 Antigravity CLI），隨便挑的話熄燈後數字會跳成另一份
func (s *State) idleItem(list []ranked, ai string) *ranked {
	var best *ranked
	better := func(a, b *Item) bool {
		if a.Focused != b.Focused {
			return a.Focused
		}
		if a.Focused && a.usedAt != b.usedAt {
			return a.usedAt > b.usedAt // 都在看：最近用過的那項
		}
		return a.Key == s.lastItem[ai] && b.Key != a.Key
	}
	for i := range list {
		if r := &list[i]; r.rank == 0 && r.it.AI == ai && (best == nil || better(r.it, best.it)) {
			best = r
		}
	}
	return best
}

// 同時看著兩家（Orca 的工作區、終端機）、都待命：這裡最近用過的那家。一樣近（例如都沒用過）就留在上次顯示的
func (s *State) recentViewed(list []ranked) string {
	ai, at := "", int64(-1)
	for i := range list {
		it := list[i].it
		if it.Focused && (it.usedAt > at || it.usedAt == at && it.AI == s.lastView) {
			ai, at = it.AI, it.usedAt
		}
	}
	return ai
}

func (s *State) BuildFrame() Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	nowMs := now.UnixMilli()

	// 忘掉的 Claude Code 對話（quiet）只用來決定「都待命時顯示哪一家」。這裡還有別的對話時一起比誰最近用過；
	// 只有它時不能讓主燈離開別家亮著的燈，而且要 Orca 說你真的在看那個資料夾才算（打開不相關的終端機不算）
	live := false
	for _, it := range s.items {
		live = live || it.Focused && !it.quiet
	}
	quietSeen := false

	var list []ranked
	for _, it := range s.items {
		if it.quiet && it.Focused && !live {
			cp := *it
			cp.Focused = it.here
			it = &cp
		}
		quietSeen = quietSeen || it.quiet && it.Focused
		st, since := status(it, nowMs)
		list = append(list, ranked{it, st, since, rank(it, st, nowMs)})
	}
	// 依優先度、時間排序（結果穩定）
	sort.Slice(list, func(i, j int) bool {
		if list[i].rank != list[j].rank {
			return list[i].rank > list[j].rank
		}
		if list[i].since != list[j].since {
			return list[i].since > list[j].since
		}
		return list[i].it.Key < list[j].it.Key
	})

	// 最需要注意的優先（見 rank）；同一級時，你正在看的 App / 分頁優先
	var main *ranked
	for i := range list {
		if main == nil {
			main = &list[i]
		}
		if list[i].rank != list[0].rank {
			break
		}
		if list[i].it.Focused {
			main = &list[i]
			break
		}
	}
	// 你切到另一個 AI（例如從 Claude App 切到 Gemini 網頁）：主燈跟著你看的那個 AI（連額度一起），
	// 其他 AI 的完成 / 生成中放在小圓點。需審核、錯誤例外：工作停了，不管看哪裡都顯示
	// 換成你看的那家 AI 裡最需要注意的一項（list 已排好），不一定是畫面上那一項：
	// 你在 Claude App 看著待機的對話、另一個 Claude Code 對話在跑時，要顯示在跑的那個（以前換成待機的那項，呼吸燈不亮）
	// 可能同時看著兩家（Orca 的工作區裡有 Claude Code 也有 Codex）：主燈已經是其中一家就不換。
	// 以前看到另一家就換過去，背景有 Claude 在跑時主燈變成待命（1.19.5 修）
	viewed := map[string]bool{}
	for i := range list {
		if list[i].it.Focused && !list[i].it.quiet {
			viewed[list[i].it.AI] = true
		}
	}
	if main != nil && main.rank < 50 && len(viewed) > 0 && !viewed[main.it.AI] {
		for i := range list {
			if viewed[list[i].it.AI] {
				main = &list[i]
				break
			}
		}
	}
	// 大家都待命、你也沒在看任何 AI（切到別的程式 / 別的網站）：主畫面留在你最後看的那家。
	// 以前照排序最後一個條件（名稱）選，app:chatgpt 排在 app:claude 前面，點到別的視窗就跳成 GPT
	// 同時看著兩家時記螢幕顯示的那家
	// 看著的兩家都待命：待命項目的排序是「從沒完成過的排最前面」，不擋的話 Claude 的綠燈一熄，
	// 旁邊一個沒跑過的 Codex 對話就把主畫面搶走（終端機在前景時兩家都算正在看，很常發生）
	// 看「這裡」最近用過哪家，不是留在最後看的那家（1.19.12）：中間去看了 ChatGPT 網頁再回到 Orca，要回到這裡在用的 Claude
	// 忘掉的 Claude 對話（quiet）到這裡才一起比：上面的「跟著你看的那家」不算它，不然別的工作區的 Claude 會蓋掉眼前在跑的 Codex
	if main != nil && main.rank == 0 && (len(viewed) > 1 || quietSeen) {
		ai := s.recentViewed(list)
		for i := range list {
			if list[i].it.AI == ai {
				main = &list[i] // 這家裡最需要注意的一項（別的工作區在跑的）；都待命就用眼前這一項
				break
			}
		}
		if r := s.idleItem(list, ai); r != nil && main.rank == 0 {
			main = r
		}
		viewed[ai] = true
	}
	if main != nil && viewed[main.it.AI] {
		s.lastView = main.it.AI
	} else {
		for i := range list {
			if list[i].it.Focused {
				s.lastView = list[i].it.AI
				break
			}
		}
	}
	if main != nil && main.rank == 0 {
		ai := main.it.AI
		if !main.it.Focused && s.lastView != "" && s.idleItem(list, s.lastView) != nil {
			ai = s.lastView
		}
		main = s.idleItem(list, ai)
	}
	if main != nil {
		s.lastItem[main.it.AI] = main.it.Key
	}
	// 主燈是 Claude App 時，畫面上的對話通常也是一個 Claude Code 對話：用它（名稱清楚、小圓點不重複）。
	// 你看著它完成時兩項都是完成，App 那項晚 1-2 秒、排在前面；不換的話 Claude Code 那項會變成多出來的小圓點
	if main != nil && main.it.Key == "app:claude" {
		for i := range list {
			if strings.HasPrefix(list[i].it.Key, "cc:") && !list[i].it.notInApp && list[i].st == main.st {
				main = &list[i]
				break
			}
		}
	}

	_, tz := now.Zone()
	f := Frame{AI: "none", St: "idle", Now: now.Unix(), O: [][]string{}, TZ: tz}
	ai, qk := "", ""
	if main != nil {
		ai, qk = main.it.AI, main.it.quotaKey()
		f.St = main.st
		if f.St == "error" {
			f.Msg = main.it.Msg
		}
		f.Age = (nowMs - main.since) / 1000
		if f.Age < 0 {
			f.Age = 0
		}
		// 小圓點：每個對話一個點。例外：Claude App 畫面上的對話，通常也會以 Claude Code 對話出現一次
		// （畫面偵測 + hooks），狀態相同時就當成同一個，不重複畫
		// 畫面偵測比 hooks 慢 2-3 秒（每秒掃一次、停止鈕要消失 1.5 秒才算），所以 Claude Code 剛開始 / 剛完成的那幾秒，
		// App 那項的狀態會跟它對不上（例如 Claude Code 已完成、App 還是生成中）：這段時間 App 那項也不畫
		ccSt := map[string]bool{}
		ccJustChanged := false
		for _, r := range list {
			if strings.HasPrefix(r.it.Key, "cc:") && !r.it.notInApp {
				ccSt[r.st] = true
				if d := nowMs - r.it.FinishedAt; r.it.FinishedAt != 0 && d >= 0 && d < appLag.Milliseconds() {
					ccJustChanged = true
				}
				if d := nowMs - r.it.GenSince; r.it.Gen && d >= 0 && d < appLag.Milliseconds() {
					ccJustChanged = true
				}
			}
		}
		for _, r := range list {
			if r.it == main.it || r.st == "idle" || len(f.O) >= 5 { // 螢幕最多畫 5 個點
				continue
			}
			if r.it.Key == "app:claude" && (ccSt[r.st] || ccJustChanged) {
				continue
			}
			f.O = append(f.O, []string{r.it.AI, r.st})
		}
	} else if q := s.quota["claude"]; q != nil && now.Sub(q.T) < quotaFresh {
		ai, qk = "claude", "claude" // 沒有任何 AI 開著：顯示 Claude 帳號額度
	}
	if ai != "" {
		f.AI = ai
	}
	f.quota, s.shown = qk, qk
	if q := s.quota[qk]; ai != "" && q != nil && now.Sub(q.T) < quotaFresh {
		p5, pw := q.P5, q.PW
		if q.R5 != 0 && q.R5 < now.Unix() {
			p5 = 0 // 已過重置時間
		}
		if q.RW != 0 && q.RW < now.Unix() {
			pw = 0
		}
		if p5 >= 0 {
			v := round1(p5)
			f.P5, f.R5 = &v, q.R5
		}
		if pw >= 0 {
			v := round1(pw)
			f.PW, f.RW = &v, q.RW
		}
	}
	return f
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

// 狀態頁顯示用
func (s *State) Snapshot() []map[string]interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := s.now().UnixMilli()
	var out []map[string]interface{}
	for _, it := range s.items {
		if it.quiet {
			continue
		}
		st, _ := status(it, nowMs)
		out = append(out, map[string]interface{}{
			"key": it.Key, "ai": it.AI, "st": st, "focused": it.Focused, "buttons": it.Buttons,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["key"].(string) < out[j]["key"].(string) })
	return out
}

// 紀錄用：每個沒在待命的項目「key=狀態」（主燈只看得到顏色，追查是誰亮著要靠這個）；你正在看的加 *
func (s *State) Lights() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := s.now().UnixMilli()
	var out []string
	for _, it := range s.items {
		if st, _ := status(it, nowMs); st != "idle" {
			if it.Focused {
				st += "*"
			}
			out = append(out, logKey(it.Key)+"="+st)
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// 背景聊天的 key 帶著標題，寫進紀錄只留前 6 個字，夠分辨就好：標題可能就是你打的那句話，不能整句寫進去
func logKey(k string) string {
	i := strings.Index(k, ":bg:")
	if i < 0 {
		return k
	}
	i += len(":bg:")
	title := []rune(strings.Join(strings.Fields(k[i:]), "_")) // 用空白分隔項目，標題裡不能有
	if len(title) > 6 {
		title = append(title[:6:6], '…')
	}
	return k[:i] + string(title)
}

// 有沒有要問 Orca 才知道你在不在看的對話（Claude Code / Codex），待命的也算
func (s *State) HasCLI() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.items {
		if strings.HasPrefix(k, "cc:") || strings.HasPrefix(k, "cx:") {
			return true
		}
	}
	return false
}

// claude.ai 用量 API 的回應 → Quota
func parseClaudeUsage(raw json.RawMessage) (Quota, bool) {
	// 回應裡有很多其他欄位（null、物件、布林…），只挑需要的兩個解析
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return Quota{}, false
	}
	type window struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    string   `json:"resets_at"`
	}
	get := func(k string) *window {
		v, ok := all[k]
		if !ok || len(v) == 0 || string(v) == "null" {
			return nil
		}
		var w window
		if json.Unmarshal(v, &w) != nil || w.Utilization == nil {
			return nil
		}
		return &w
	}
	q := Quota{P5: -1, PW: -1}
	ok := false
	if w := get("five_hour"); w != nil {
		q.P5, q.R5, ok = *w.Utilization, parseTime(w.ResetsAt), true
	}
	if w := get("seven_day"); w != nil {
		q.PW, q.RW, ok = *w.Utilization, parseTime(w.ResetsAt), true
	}
	return q, ok
}

// 重置時間是伺服器時鐘，BuildFrame 用電腦時鐘判斷「過了沒」：電腦時鐘不準時（實測快約 2 分鐘）額度會提早歸零。
// 用同一份回應的 Date 標頭換成電腦時鐘（跟 ChatGPT 的 reset_after_seconds 同樣的效果）。
// 差 5 秒內不動：Date 只到秒、回應也有延遲，沒必要讓重置時間跟著跳
func (q *Quota) toLocalClock(serverDate string, now time.Time) {
	sv, ok := parseServerTime(serverDate)
	if !ok {
		return
	}
	d := now.Unix() - sv.Unix()
	if abs64(d) <= 5 {
		return
	}
	if q.R5 != 0 {
		q.R5 += d
	}
	if q.RW != 0 {
		q.RW += d
	}
}

// 本週用量依來源分（Claude Code / 聊天 / Cowork…）的一列
type UsageSource struct {
	Key   string  `json:"key"`
	Name  string  `json:"name"`  // 伺服器給的名稱，設定視窗不認得 Key 時才用
	Pct   float64 `json:"pct"`   // 佔本週已用量的 %（全部加起來約 100）
	Limit float64 `json:"limit"` // 佔每週上限的 %
}

// 用量回應的 seven_day_breakdown → 照佔每週上限的 % 大到小（跟 claude.ai 用量頁「本週」展開的數字一樣，0% 的不列）。沒有這個欄位、格式不對、全部是 0 → nil（不影響額度本身的解析）
func parseUsageSources(raw json.RawMessage) []UsageSource {
	var d struct {
		B *struct {
			Rows []struct {
				Key   string  `json:"key"`
				Name  string  `json:"display_name"`
				Pct   float64 `json:"percent"`
				Limit float64 `json:"percent_of_limit"`
			} `json:"rows"`
		} `json:"seven_day_breakdown"`
	}
	if json.Unmarshal(raw, &d) != nil || d.B == nil {
		return nil
	}
	clip := func(s string) string {
		if r := []rune(s); len(r) > 30 {
			return string(r[:30])
		}
		return s
	}
	var out []UsageSource
	for _, r := range d.B.Rows {
		if r.Key == "" || r.Limit < 0.5 || len(out) >= 8 {
			continue
		}
		out = append(out, UsageSource{Key: clip(r.Key), Name: clip(r.Name), Pct: max(0, min(r.Pct, 100)), Limit: min(r.Limit, 100)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Limit > out[j].Limit })
	return out
}

func parseTime(s string) int64 {
	if s == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t.Unix()
		}
	}
	return 0
}
