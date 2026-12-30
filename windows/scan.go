package main

// 畫面偵測的判斷規則：桌面 App（Claude / ChatGPT / Gemini）和 Google 試算表裡的 Claude 側欄。
// 「停止」按鈕 = 生成中，「允許」按鈕 = 需審核，停止按鈕消失 = 完成。
// 這裡只有規則、不碰 Windows；讀畫面在 uia_windows.go，每秒掃一次的迴圈在 scan_windows.go。
// claude.ai、chatgpt.com、gemini.google.com 網頁由瀏覽器擴充功能偵測（windows/extension/）：
// 畫面上只讀得到每個視窗正在顯示的分頁，切到別的分頁就不見了，有時亮有時不亮反而讓人以為壞掉

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// 畫面元素的種類（UI Automation 的 ControlType）
const (
	uiButton      = 50000
	uiEdit        = 50004
	uiImage       = 50006
	uiListItem    = 50007
	uiRadioButton = 50013
	uiStatusBar   = 50017
	uiDocument    = 50030
)

// 名稱裡的空白可能是不換行空白等，Go 的 \s 只認 ASCII
const (
	ws    = `[\s\x0b\x{85}\p{Z}]`
	notWS = `[^\s\x0b\x{85}\p{Z}]`
)

var (
	// 「停止生成」按鈕 → 生成中；「允許 / 核准」按鈕 → 需審核
	// Gemini 的停止鈕名稱各語言版本不同（例如「停止回覆」「停止產生回覆」），所以「停止 / Stop 開頭的短名稱」都算
	stopRE = regexp.MustCompile(`(?i)^(stop( (response|responding|generating|streaming|generation))?|停止.{0,6}|中止.{0,4}|停止 .{0,8})$`)
	// 排除：Claude App 背景任務的「停止此任務」、預覽伺服器的「停止此伺服器」（都不是生成中）、分享 / 錄音 / 朗讀等
	stopNotRE = regexp.MustCompile(`(?i)(分享|共用|錄|播放|朗讀|語音|任務|伺服器|share|record|play|read aloud|voice|sharing|task|server)`)
	// 允許按鈕的說法常變（允許一次、允許這次、允許本次工作階段、Allow for this chat…）：「允許 / allow」開頭的短名稱都算
	reviewRE = regexp.MustCompile(`(?i)^(allow( .{1,30})?|always allow|approve|允許.{0,8}|一律允許|永遠允許|核准)$`)
	// Claude App 側邊欄：背景在跑的對話旁有「執行中」狀態（橘點）；上方模式切換也會變成「Code，執行中」
	busyRE = regexp.MustCompile(`(?i)^(.*[，,]` + ws + `*)?(執行中|running)$`)
	// 背景聊天在等你允許：側邊欄是「等待輸入」，Code 模式時模式按鈕是「Claude，正在等待您的輸入」
	waitRE = regexp.MustCompile(`(?i)^(.*[，,]` + ws + `*)?(等待輸入|正在等待您的輸入|waiting for (your )?input|needs? (your )?input)$`)
	// 回答完、還沒點開的對話：側邊欄狀態「未讀回應」（2026-11 實測；英文介面沒實測過）
	unreadRE = regexp.MustCompile(`(?i)^(未讀回應|未讀|unread( response)?)$`)
	// 新對話還沒有標題時的名稱（2026-11-14 實測「未命名」；英文沒實測過）
	placeholderRE = regexp.MustCompile(`(?i)^(未命名|untitled|new chat|新對話)$`)
	// 出錯：ChatGPT 聊天模式生成失敗時停止鈕消失、出現「再試一次」（2026-11 實測）。舊訊息上的也會一直留著，
	// 所以要比生成開始時多一個才算這次出錯。Codex 模式斷網只會「正在重新連線 n/5」，網路回來自己接著做完，不算錯誤
	retryRE = regexp.MustCompile(`(?i)^(再試一次|重試|重新嘗試|try again|retry)$`)
	// ChatGPT 圖片回覆下面那排動作圖示的 ↻ 也叫「再試一次」：每生成一張圖就多一個，不是出錯
	iconRE = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])button-icon($|[^\p{L}\p{N}_])`)

	renameRE    = regexp.MustCompile(`(?i)重新命名|rename`)
	renameCutRE = regexp.MustCompile(`(?i)` + ws + `*[，,]` + ws + `*(重新命名|rename).*$`)

	claudeURLRE = regexp.MustCompile(`(?i)^https://claude\.ai/`)
	hostRE      = regexp.MustCompile(`(?i)^(https?://)?(www\.)?(claude\.ai|chatgpt\.com|chat\.openai\.com|gemini\.google\.com)(/|$|\?)`)
	addrRE      = regexp.MustCompile(`^` + notWS + `+\.` + notWS + `+$`) // 看起來像網址的輸入框（網址列）
	// Google 試算表：Claude for Sheets 側欄（生成時「Stop」、等允許時「Allow once」）。試算表也有 Gemini 側欄，
	// 所以只在看得到 Claude 側欄自己的按鈕時才算；除錯清單只留判斷用的按鈕（工具列很多、帳戶按鈕有 email）
	sheetsRE    = regexp.MustCompile(`(?i)^(https?://)?docs\.google\.com/spreadsheets/`)
	sheetsCutRE = regexp.MustCompile(`[#?].*$`)
	schemeRE    = regexp.MustCompile(`(?i)^https?://`)
)

var sheetsClaude = map[string]bool{"model and response options": true, "queue message": true, "ask before edits": true, "chat history": true}

func isStop(n string) bool { return stopRE.MatchString(n) && !stopNotRE.MatchString(n) }

// 畫面上的一個元素
type uiNode struct {
	typ         int
	name, class string
	off         bool // 捲到畫面外
	sel         bool // 選取中（模式按鈕）

	id  string // 列的編號（只有 ChatGPT App 有）
	cur bool   // 正在看的（只有 ChatGPT App 有）

	title bool // 對話標題的按鈕，不是控制按鈕（只有 ChatGPT App 有）
}

// 按鈕名稱，照畫面上的順序。捲到畫面外的不算
func buttonNames(nodes []uiNode) (names []string) {
	for _, e := range nodes {
		n := strings.TrimSpace(e.name)
		if e.typ != uiButton || n == "" || e.title {
			continue
		}
		if retryRE.MatchString(n) {
			if iconRE.MatchString(e.class) {
				continue
			}
			// 捲到畫面外的「再試一次」也要算（前面加 ~，不會被當成別的按鈕）：只算畫面上的話，捲動或縮小視窗時數量會變，誤判成出錯
			if e.off {
				names = append(names, "~"+n)
				continue
			}
		}
		if !e.off {
			names = append(names, n)
		}
	}
	return names
}

// 畫面上是哪個對話：Claude App 標題列的「<對話名稱>，重新命名工作階段」按鈕
// 只取對話名稱：載入中還會多「，對話載入後即可重新命名」
func viewTitle(names []string) string {
	for _, n := range names {
		if renameRE.MatchString(n) {
			return renameCutRE.ReplaceAllString(n, "")
		}
	}
	return ""
}

// 側邊欄對話列的按鈕名稱是「<標題> <狀態>」（2026-11 App 改版後名稱帶狀態），去掉狀態才對得上畫面上的對話。
// 狀態後面還可能接別的（實測「<標題> 未讀回應 包含成品」），從狀態那裡整段去掉
func cutRowStatus(button, status string) string {
	re := regexp.MustCompile(`(?i)` + ws + `+` + regexp.QuoteMeta(strings.TrimSpace(status)) + `(` + ws + `.*)?$`)
	return strings.TrimSpace(re.ReplaceAllString(strings.TrimSpace(button), ""))
}

// 一個項目（app:claude、app:chatgpt:bg:<編號>、web:claude:sheets …）
type scanItem struct {
	Item
	seen     int64
	genOffAt int64
	genView  string
	genConv  string
	badWas   bool // 跑的時候就有失敗標記（scan_gpt.go）
	retries  int
}

// 看不到停止鈕、只能看側邊欄狀態的背景對話
type bgChat struct {
	gen, review                                           bool
	genSince, genOffAt, finishedAt, viewedAt, reviewSince int64
	away                                                  bool // 還在跑但看不到狀態：先記著、不亮
	awaySince                                             int64
	key                                                   string // 改名前就在用的 key

	// 以下只有 ChatGPT App 用
	title  string
	failed bool
	goneAt int64 // 從什麼時候開始看不到這一列
}

type scanner struct {
	items map[string]*scanItem
	bg    map[string]*bgChat // Claude App 背景對話：標題 → 狀態
	bgGPT map[string]*bgChat // ChatGPT App 背景對話：那一列的編號 → 狀態（scan_gpt.go）

	gptRows    []gptRow                      // 上一次看到的列（每個視窗合起來的）
	gptIDs     map[uintptr]map[string]string // 每個視窗看過的列：它的編號 → 第一次認得時的編號
	gptViews   map[uintptr]gptLook           // 每個視窗上一次正在看的
	gptSince   map[uintptr]int64             // 每個視窗什麼時候開始看到的
	gptRunIn   map[string]uintptr            // 在跑的對話是哪個視窗送出的
	gptLost    bool                          // 正在看的對話在別的視窗跑，但那個視窗現在看不到它
	gptSeen    int64                         // 正在看的那個在跑的，上一次看到它那一列是什麼時候
	gptRanAt   int64                         // 上一次有視窗在跑是什麼時候（不算剛開的）
	gptMainWin uintptr                       // 上一次看的視窗（gptPick）
	gptBadAt   int64                         // 從什麼時候開始整個讀不到
	gptTook    int64                         // 這一次剛點開一個在跑的背景對話：它的開始時間

	mode         string // Claude App 目前的模式：chat / code / 空的 = 讀不到
	modeSince    int64
	modeBusySeen bool // 看過「Claude，執行中」模式按鈕：App 又會寫了，Code 模式不用猜
	chatView     string
	chatViewBusy bool
	chatViewWait bool
	chatBusyAt   int64
	viewStopView string
	viewStopAt   int64
	unreadPrev   map[string]bool
	lastNewRunAt int64
	sideNote     string // 除錯用

	spell map[string]string // 對話標題（小寫）→ 第一次看到的寫法
}

func newScanner() *scanner {
	return &scanner{items: map[string]*scanItem{}, bg: map[string]*bgChat{}, bgGPT: map[string]*bgChat{}, gptIDs: map[uintptr]map[string]string{}, gptViews: map[uintptr]gptLook{}, gptSince: map[uintptr]int64{}, gptRunIn: map[string]uintptr{}, spell: map[string]string{}}
}

// 只差大小寫的標題當成同一個對話（改名、畫面和側邊欄的寫法不同）：一律換成第一次看到的寫法再比
func (s *scanner) same(title string) string {
	if title == "" {
		return ""
	}
	low := strings.ToLower(title)
	if s.spell[low] == "" {
		if len(s.spell) > 2000 { // 開很久、看過很多對話：重新記，只留還在用的
			clear(s.spell)
			for t := range s.bg {
				s.spell[strings.ToLower(t)] = t
			}
			for _, t := range []string{s.chatView, s.viewStopView} {
				s.spell[strings.ToLower(t)] = t
			}
			for _, it := range s.items {
				s.spell[strings.ToLower(it.genView)] = it.genView
			}
			delete(s.spell, "")
		}
		s.spell[low] = title
	}
	return s.spell[low]
}

func (s *scanner) sameAll(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[s.same(k)] = true
	}
	return out
}

// 停止按鈕會短暫消失，要連續消失這麼久才算真的結束
const stopGone = 1500

// busy / wait：側邊欄說畫面上這個對話「執行中」「在等你允許」（停止鈕、允許鈕暫時讀不到時也不會中斷）
func (s *scanner) update(key, ai string, focused bool, names []string, now int64, view string, busy, wait bool) *scanItem {
	return s.updateConv(key, ai, focused, names, now, view, "", busy, wait)
}

// conv = 畫面上這個對話的編號（只有 ChatGPT App 有）：有的話用它認，標題會變
func (s *scanner) updateConv(key, ai string, focused bool, names []string, now int64, view, conv string, busy, wait bool) *scanItem {
	it := s.items[key]
	if it == nil {
		it = &scanItem{Item: Item{Key: key}}
		s.items[key] = it
	}
	it.AI, it.Focused, it.View, it.Conv, it.seen = ai, focused, view, conv, now
	view = s.same(view)
	// 畫面上還是同一個對話嗎？看不到標題的當成是
	same := it.genView == "" || view == "" || view == it.genView
	if conv != "" && conv == it.genConv {
		same = true // 只是改名
	}
	var stops, reviews, rest []string
	retries := 0
	for _, n := range names {
		if isStop(n) {
			stops = append(stops, n)
		}
		if reviewRE.MatchString(n) {
			reviews = append(reviews, n)
		}
		if retryRE.MatchString(strings.TrimPrefix(n, "~")) {
			retries++
		}
		if !strings.HasPrefix(n, "~") {
			rest = append(rest, n)
		}
	}
	// 除錯畫面只列 30 個：判斷依據（停止 / 允許）排最前面，才不會被一般按鈕擠掉
	it.Buttons = firstUnique(30, stops, reviews, rest)
	gen, review := len(stops) > 0 || busy, len(reviews) > 0 || wait
	if gen {
		if !it.Gen || it.genView != view {
			it.retries = retries // 開始生成 / 換了對話：記下畫面上原本有幾個「再試一次」
		}
		if !it.Gen || conv != "" || !same {
			it.genConv = conv
		}
		if !it.Gen {
			it.Gen, it.GenSince, it.Failed, it.Msg = true, now, false, ""
		}
		it.genOffAt, it.genView = 0, view
	} else if it.Gen {
		if it.genOffAt == 0 {
			it.genOffAt = now
		}
		if now-it.genOffAt > stopGone {
			it.Gen = false
			// 畫面已經換成別的對話：是你切走了（那個對話還在跑），不算完成
			if same {
				it.FinishedAt = now
				// 「再試一次 / Try again」變多 = 出錯（ChatGPT、Gemini）。Claude 不用：對話模式每則回答下面本來就有「重試」，
				// 回答完才出現，會被誤判成出錯
				if ai != "claude" && retries > it.retries {
					it.Failed, it.Msg = true, "FAILED"
				}
			}
		}
	}
	if review && !it.Review {
		it.ReviewSince = now
	}
	it.Review = review
	return it
}

func firstUnique(max int, lists ...[]string) []string {
	out, seen := []string{}, map[string]bool{}
	for _, l := range lists {
		for _, n := range l {
			if len(out) < max && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// 這次沒看到的項目移除（App 關掉、分頁換走）
func (s *scanner) sweep(now int64) {
	for k, it := range s.items {
		if it.seen != now {
			delete(s.items, k)
		}
	}
}

func (s *scanner) list() []Item {
	out := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		out = append(out, it.Item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Claude App 側邊欄的一格：模式按鈕（RadioButton）或對話的狀態（StatusBar）
type sideRow struct {
	typ   int
	name  string
	sel   bool
	title string // 有狀態的那一列是哪個對話
}

// 這個狀態要知道是哪個對話的（要多問畫面，所以只問需要的）
func needTitle(typ int, name string) bool {
	return typ == uiStatusBar && (busyRE.MatchString(name) || waitRE.MatchString(name) || unreadRE.MatchString(name))
}

// 送出一個背景對話。記著、不亮的（away）也要照常送出（gen = false = 待命）：沒送的項目 AIMonitor 會忘掉，
// 之後再出現時已經是完成，會被當成「程式剛啟動時看到的舊完成」不亮（state.go，2026-11-14 實測回答完了卻沒亮）
// c.key：「未命名」改名後換了標題，送出的 key 沿用原本的（換 key 的話 AIMonitor 也會當成新出現的舊完成）
func (s *scanner) emitBg(prefix, ai, t string, c *bgChat, focused, hidden bool, now int64) {
	k := c.key
	if k == "" {
		k = prefix + t
	}
	s.items[k] = &scanItem{seen: now, Item: Item{Key: k, AI: ai, Focused: focused, Gen: c.gen, GenSince: c.genSince,
		Review: c.review && c.gen, ReviewSince: c.reviewSince, FinishedAt: c.finishedAt, Hidden: hidden, Buttons: []string{t}}}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

const (
	claudeBgKey = "app:claude:bg:"
	gptAppKey   = "app:chatgpt"
	gptBgKey    = "app:chatgpt:bg:"
	bgViewedFor = 10000          // 背景對話看過之後多久移除（亮 8 秒）
	bgKeepDone  = 12 * 3600000   // 完成後一直沒看，最多留多久
	bgKeepAway  = 6 * 3600000    // 記著、不亮的最多留多久
	bgKeepNew   = 30 * 60 * 1000 // 還沒有標題的只留這麼久
)

// Claude App 的背景對話（一般聊天）：切到別的對話後畫面上就沒有停止鈕，改看側邊欄對話旁的狀態：
// 「執行中」= 生成中、「等待輸入」= 在等你允許（亮黃燈）。出錯時狀態只會消失，跟完成分不出來（只能當完成）。
// 每個背景對話一個項目 app:claude:bg:<標題>；畫面上正在看的那個由 app:claude 負責。
//
// Code 模式時看不到聊天的狀態（2026-11 App 改版後「Claude」模式按鈕不再寫「執行中」，畫面上也沒有任何聊天的元素，實測完全一樣）。
// 不猜：切過去時還在跑的聊天先熄燈、記著（away）；切回聊天模式再看側邊欄：
// 還「執行中」就亮回生成中、「未讀回應」= 你不在的時候回答完了（亮完成）、都沒有就繼續記著、不亮。
// 聊天模式也一樣：背景對話用工具時側邊欄不標執行中，「執行中」不見了只是不知道，只有「未讀回應」才算完成。
// 模式按鈕如果又寫「執行中」（modeBusySeen），就照舊相信它
func (s *scanner) claudeSide(rows []sideRow, focused bool, view string, now int64, viewStop bool) (busy, wait bool) {
	view = s.same(view)
	mode, chatBusy, chatWait := "", false, false
	running, waiting, unread := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, x := range rows {
		x.title = s.same(x.title)
		low := strings.ToLower(x.name)
		switch {
		case x.typ == uiRadioButton && strings.HasPrefix(low, "claude"):
			if x.sel {
				mode = "chat"
			}
			chatBusy = chatBusy || busyRE.MatchString(x.name)
			chatWait = chatWait || waitRE.MatchString(x.name)
		case x.typ == uiRadioButton:
			if strings.HasPrefix(low, "code") && x.sel {
				mode = "code"
			}
		case x.title == "":
		case waitRE.MatchString(x.name):
			running[x.title], waiting[x.title] = true, true
		case busyRE.MatchString(x.name):
			running[x.title] = true
		case unreadRE.MatchString(x.name):
			unread[x.title] = true
		}
	}
	if chatBusy || chatWait {
		s.modeBusySeen = true
	}
	if mode != s.mode {
		s.mode, s.modeSince = mode, now
	}
	s.sideNote = fmt.Sprintf("Claude 模式 %s：側邊欄執行中 %d、未讀 %d", mode, len(running), len(unread))
	chat, code := mode == "chat", mode == "code"
	// 剛切回聊天模式時側邊欄還沒畫好（實測第一次讀只有 51 個元素）：讀到任何一列的狀態就算畫好了，都沒有的話等 3 秒
	// （實測側邊欄 1 秒內就畫好；只等 3 秒的話，切回來看一眼就走時判斷不到）
	sideReady := chat && (len(running)+len(unread) > 0 || now-s.modeSince > 3000)
	// 新對話的標題列叫「New chat」、側邊欄叫「未命名」（2026-11-14 實測）：當成同一個，不然畫面上的對話會被多算一個背景對話
	if placeholderRE.MatchString(view) {
	find:
		for _, m := range []map[string]bool{running, unread} {
			for _, k := range sortedKeys(m) {
				if placeholderRE.MatchString(k) {
					view = k
					break find
				}
			}
		}
	}
	// 畫面上的停止鈕會短暫消失（跑工具時），3 秒內看過都算（同一個對話）
	if view != s.viewStopView {
		s.viewStopView, s.viewStopAt = view, 0
	}
	if chat && viewStop {
		s.viewStopAt = now
	}
	viewStop = chat && s.viewStopAt != 0 && now-s.viewStopAt < 3000

	// 這次在跑（或在等你允許）的背景對話
	var add []string
	addAway := ""
	if chat {
		for _, t := range sortedKeys(running) {
			if t != view || !viewStop { // 跟畫面上同名、畫面上卻沒有停止鈕 = 同名的另一個對話在跑
				add = append(add, t)
			}
		}
		// 你切到別的對話時它還在跑、側邊欄卻沒標執行中（用工具時就會這樣，2026-11-14 實測 Claude Docs）：先記著、不亮，等側邊欄說執行中 / 未讀回應
		// （「未命名」換成自動標題也會讓畫面上的標題變掉：畫面上還有停止鈕 = 同一個對話改名，不算）
		if s.chatViewBusy && s.chatView != "" && view != s.chatView && (!placeholderRE.MatchString(s.chatView) || !viewStop) && !running[s.chatView] {
			addAway = s.chatView
		}
		// 記下畫面上的聊天對話：切到 Code 模式時它還在跑，就轉成背景對話（不然沒人追蹤它）
		// 在跑 = 側邊欄說執行中，或畫面上有停止鈕（側邊欄對畫面上這個對話常常晚好幾秒才標，2026-11-14 實測）；停止鈕會短暫消失，2 秒內看過都算
		if view != s.chatView {
			s.chatBusyAt = 0
		}
		s.chatView = view
		if view != "" && (running[view] || viewStop) {
			s.chatBusyAt = now
		}
		s.chatViewBusy = view != "" && s.chatBusyAt != 0 && now-s.chatBusyAt < 2000
		s.chatViewWait = view != "" && waiting[view]
	} else if code && s.chatViewBusy && (chatBusy || chatWait || !s.modeBusySeen) {
		add = []string{s.chatView}
		s.chatViewBusy = false
	}
	for _, t := range add {
		c := s.bg[t]
		if c == nil {
			if !placeholderRE.MatchString(t) {
				s.lastNewRunAt = now // 這次才開始追蹤的執行中對話（「未命名」改名後的新標題也會在這裡出現）
			}
			c = &bgChat{review: code && s.chatViewWait} // 剛從聊天模式轉過來：沿用當時的狀態
			s.bg[t] = c
		}
		if !c.gen {
			c.gen, c.genSince, c.viewedAt = true, now, 0
		}
		c.away, c.genOffAt = false, 0
	}
	if addAway != "" && s.bg[addAway] == nil {
		s.bg[addAway] = &bgChat{away: true, awaySince: now}
	}
	anyReview := false
	for _, c := range s.bg {
		anyReview = anyReview || c.gen && c.review
	}
	for _, t := range sortedKeys(s.bg) {
		c := s.bg[t]
		// Code 模式時看不到它：熄燈、記著
		if code && !s.modeBusySeen && c.gen {
			c.gen, c.review, c.away, c.awaySince = false, false, true, now
		}
		// 記著、不亮的：側邊欄說執行中就亮回生成中、說「未讀回應」= 你不在的時候回答完了（亮完成），都沒有就繼續記著
		if c.away && sideReady {
			switch {
			case running[t]:
				c.away, c.gen, c.genSince, c.genOffAt = false, true, now, 0
			case unread[t]:
				c.away, c.finishedAt = false, now
			case t == view:
				delete(s.bg, t) // 你正看著它：交給 app:claude（停止鈕）
				continue
			case placeholderRE.MatchString(t):
				// 「未命名」在你不在的時候改成了自動標題（2026-11-14 實測：送出後馬上切走就會這樣）：
				// 找離開前不是未讀、現在是「未讀回應」、也沒在追蹤的對話，剛好一個就是它（兩個以上不猜）；改名後還在跑的會被當成新的執行中對話追蹤
				var cand []string
				for u := range unread {
					if s.unreadPrev != nil && !s.unreadPrev[u] && s.bg[u] == nil && !placeholderRE.MatchString(u) {
						cand = append(cand, u)
					}
				}
				if len(cand) == 1 {
					delete(s.bg, t)
					c.away, c.finishedAt, c.key = false, now, claudeBgKey+t
					s.bg[cand[0]] = c
					s.emitBg(claudeBgKey, "claude", cand[0], c, false, false, now)
					continue
				}
				// 改名後還在跑：新標題這次被當成新的執行中對話追蹤了，這個不用了
				// （聊天模式下改名時，舊名那一列不見、新名出現執行中，前後差 1.5 秒左右）
				if s.lastNewRunAt >= c.awaySince-5000 || now-c.awaySince > bgKeepNew {
					delete(s.bg, t)
					continue
				}
			case now-c.awaySince > bgKeepAway:
				delete(s.bg, t)
				continue
			}
		}
		if c.away {
			s.emitBg(claudeBgKey, "claude", t, c, false, false, now)
			continue
		}
		// 畫面上的對話跟它同名：可能就是它，也可能是另一個同名的對話（實測遇過：看著舊的那個時新的被當成畫面上的、丟掉了）
		if chat && t == view {
			// 畫面上有停止鈕 = 就是它在跑：交給 app:claude（切回來時側邊欄對畫面上這個對話晚好幾秒才標「執行中」，2026-11-14 實測 7 秒，停止鈕比較準）
			// 沒有停止鈕、側邊欄也沒說執行中 / 未讀：就是你正看著的這個，也交給 app:claude
			// （側邊欄說執行中 = 同名的另一個還在跑；說未讀 = 同名的另一個回答完了：照背景對話處理）
			if c.gen && (viewStop || !running[t] && !unread[t]) {
				delete(s.bg, t)
				continue
			}
			if !c.gen && focused && c.viewedAt == 0 && !unread[t] {
				c.viewedAt = now // 已完成：算看過，亮 8 秒後移除
			}
		}
		if c.viewedAt != 0 && now-c.viewedAt > bgViewedFor {
			delete(s.bg, t)
			continue
		}
		// 在等你允許：聊天模式看這一列；Code 模式分不出是哪個對話，模式按鈕說在等就沿用（沒有人標著的話全部標上）
		still, w := c.gen, c.review
		if chat {
			still, w = running[t], waiting[t]
		} else if code {
			still, w = chatBusy || chatWait, chatWait && (c.review || !anyReview)
		}
		if w && !c.review {
			c.reviewSince = now
		}
		c.review = w && c.gen
		if still {
			c.genOffAt = 0
		} else if c.gen {
			if c.genOffAt == 0 {
				c.genOffAt = now
			}
			if now-c.genOffAt > stopGone {
				c.gen, c.review = false, false
				if chat && !unread[t] {
					// 「執行中」不見了不一定是完成：背景對話用工具時側邊欄也不標（2026-11-14 實測），回答完一定會變「未讀回應」
					// 新對話一開始叫「未命名」、中途改成自動標題時那一列也會不見（改名）：一樣先記著，新標題出現執行中 / 未讀回應時再對（上面）
					c.away, c.awaySince = true, now
					s.emitBg(claudeBgKey, "claude", t, c, false, false, now)
					continue
				}
				c.finishedAt = now
			}
		}
		if !c.gen && c.finishedAt != 0 && now-c.finishedAt > bgKeepDone {
			delete(s.bg, t)
			continue
		}
		s.emitBg(claudeBgKey, "claude", t, c, c.viewedAt != 0 && focused, false, now)
	}
	if sideReady {
		s.unreadPrev = unread // 記下這次的未讀回應：之後新出現的才算（「未命名」改名時用）
	}
	return chat && view != "" && running[view], chat && view != "" && waiting[view]
}

// Google 試算表的按鈕：看得到 Claude 側欄才算，只留判斷用的
func sheetsButtons(names []string) (out []string) {
	claude := false
	for _, n := range names {
		claude = claude || sheetsClaude[strings.ToLower(n)]
	}
	for _, n := range names {
		if claude && (stopRE.MatchString(n) || reviewRE.MatchString(n)) {
			out = append(out, n)
		}
	}
	return out
}
