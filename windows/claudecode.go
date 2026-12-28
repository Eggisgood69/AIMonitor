package main

// Claude Code（終端機的 Agent 模式）：透過 Claude Code 官方的 hooks，
// 在「送出任務 / 需要你允許 / 工具執行完 / 完成」時把事件 POST 到 AIMonitor，
// 轉成和桌面 App、瀏覽器分頁一樣的偵測項目（Key = "cc:<session>"）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const ccPort = "47322"
const ccURL = "http://127.0.0.1:" + ccPort + "/cc"

// 你按下允許時 Claude Code 不會送任何事件（要等工具跑完才有 PostToolUse）。
// 但提示等了約 6 秒還沒人回答時，一定會送 permission_prompt 通知；
// 所以 7 秒內沒收到通知 = 你已經回答了，黃燈轉回綠燈，不用等長指令跑完。
const ccReviewGrace = 7 * time.Second

type ccSession struct {
	ID          string
	Cwd         string
	Gen, Review bool
	GenSince    int64
	ReviewSince int64
	AskAt       int64  // 最近一次 PermissionRequest
	Waiting     bool   // 收到 permission_prompt 通知：確定還在等你
	Asking      bool   // 黃燈是因為 Claude 問你問題（不是權限提示）：等你回覆
	AskAfter    bool   // 這輪結尾會問你問題（Claude App 的「下一步」方塊）：Stop 時亮黃燈
	AskID       string // 那個「下一步」方塊的 wrap_up tool_use_id：你按叉叉收掉時 App 會記下它（appask.go）
	FinishedAt  int64
	Failed      bool   // 上一次是因為 API 錯誤結束（StopFailure）
	ErrMsg      string // 螢幕上的短字，例如 RATE LIMIT
	Last        time.Time
	Home        string    // 第一次看到時的資料夾：對話中途會 cd 到別處，判斷你在 Orca 裡看的是不是它要用這個
	Host        string    // 在哪個程式裡跑：對話紀錄的 entrypoint（orca、claude-desktop、cli …），空的 = 還不知道
	hostAt      time.Time // 上次看 entrypoint 的時間（不存檔）
	Transcript  string    // 對話紀錄檔（.jsonl），用來發現你按了中斷
	checkedAt   time.Time // 上次看紀錄檔的時間（不存檔）
	PromptAt    int64     // 你最近一次送出訊息的時間：紀錄檔裡比這早的「中斷」是上一輪的
	stoppedAt   time.Time // 從紀錄檔看到你按了中斷的時間（不存檔）
	AskAgent    string    // 黃燈是哪個子代理要的（agent_id，空的 = 主對話）：別的代理還在跑不算你回答了
	BoxFin      int64     // 哪一次完成（FinishedAt）因為 App 說在等你亮過黃燈：黃燈熄了不要再接著亮綠燈
	SeenFin     int64     // 哪一次完成你已經標為已讀，或按叉叉收掉了方塊：App 還說在等你也不要再亮
}

type ClaudeCode struct {
	mu       sync.Mutex
	sessions map[string]*ccSession
	quiet    map[string]*ccSession // 忘掉的對話，每個資料夾留最近一個（forgetLocked）
	lastAt   time.Time
	now      func() time.Time
	termFg   bool                  // 前景視窗是終端機 / 編輯器：當作你正在看 Claude Code
	viewing  func(cwd string) bool // 你正在 Orca 裡看這個資料夾的對話嗎（orca.go），nil = 不支援
	store    string                // 對話狀態存檔路徑（AIMonitor 重啟後讀回來；空 = 不存）
	loadedAt time.Time             // 從檔案讀回來的時間
	// Claude App 紀錄檔裡還沒回答的權限詢問（applog.go；hooks 不知道的那種，例如內建瀏覽器執行 JavaScript）
	appPerms interface {
		Waiting(cliID string) (time.Time, bool)
	}
	// Claude App 的對話做完後在不在等你回答（appbox.go）
	appBox interface {
		Asking(cliID string, since int64) bool
		AskUUID(cliID string) string // 在等你的是哪一則回答（方塊的 ID）
	}
	log func(format string, a ...interface{}) // 寫紀錄（nil = 不寫）
	// Claude App 裡已經按叉叉收掉的「下一步」方塊（appask.go；hooks 不知道），nil = 不支援
	appAsks interface {
		Dismissed(ids []string) map[string]bool
	}
}

// 從檔案讀回來的「生成中」：這麼久都沒有新事件，就當作在 AIMonitor 重啟期間已經結束（漏掉了 Stop）
const ccRestoredStale = 10 * time.Minute

// AIMonitor 重啟（例如裝新版）後讀回對話狀態：等你回覆 / 允許的對話不會再送事件，不存的話黃燈就消失了
func (c *ClaudeCode) Load(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store = path
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var saved map[string]*ccSession
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	now := c.now()
	c.loadedAt = now
	for id, s := range saved {
		if s != nil && now.Sub(s.Last) < 3*time.Hour {
			c.sessions[id] = s
		}
	}
}

// 寫檔（呼叫時要持有 c.mu）；先寫暫存檔再改名，寫到一半不會壞掉
func (c *ClaudeCode) saveLocked() {
	if c.store == "" {
		return
	}
	b, err := json.Marshal(c.sessions)
	if err != nil {
		return
	}
	tmp := c.store + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, c.store)
	}
}

// 會跑 Claude Code 的終端機、編輯器（前景行程名稱，小寫、不含 .exe）
var terminalProcs = map[string]bool{
	"windowsterminal": true, "cmd": true, "powershell": true, "pwsh": true, "conhost": true,
	"wezterm-gui": true, "alacritty": true, "mintty": true, "code": true, "cursor": true,
}

// 偵測程式每次掃描回報前景視窗的行程名稱
func (c *ClaudeCode) SetForeground(proc string) {
	c.mu.Lock()
	c.termFg = terminalProcs[strings.ToLower(proc)]
	c.mu.Unlock()
}

func (c *ClaudeCode) TerminalForeground() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.termFg
}

// 你正在看這個對話嗎（呼叫時要持有 c.mu）。在 Orca 裡跑的只看 Orca 打開的工作區：前景是別的終端機 / 編輯器時看不到它。
// 其他的照舊看終端機在不在前景；Orca 裡的終端機分頁也能跑 Claude Code（entrypoint 是 cli），所以也問 Orca
func (c *ClaudeCode) focusedLocked(s *ccSession) bool {
	inOrca := s.Host != "claude-desktop" && c.viewing != nil && (c.viewing(s.Home) || c.viewing(s.Cwd))
	if s.Host == "orca" {
		return inOrca
	}
	return c.termFg || inOrca
}

func NewClaudeCode() *ClaudeCode {
	return &ClaudeCode{sessions: map[string]*ccSession{}, quiet: map[string]*ccSession{}, now: time.Now}
}

// 忘掉的對話多久內還記得「你在這個資料夾用過 Claude」（跟 Codex 紀錄的 cxKeep 一樣長）
const ccQuietKeep = cxKeep

// 忘掉一個對話：燈熄掉、不再列出來，但記得你在這個資料夾用過 Claude（呼叫時要持有 c.mu）。
// Codex 的對話會記 12 小時，只有 Claude 忘掉的話，同一個工作區就變成「只看著 Codex」，主畫面自己跳到 ChatGPT（1.19.12）。
// Claude App 裡的不用：App 自己有一項
func (c *ClaudeCode) forgetLocked(id string, s *ccSession) {
	delete(c.sessions, id)
	if s.Host == "claude-desktop" || s.usedAt() == 0 {
		return
	}
	k := strings.ToLower(s.Home + "|" + s.Cwd)
	if old := c.quiet[k]; old == nil || s.usedAt() > old.usedAt() {
		c.quiet[k] = s
	}
}

func (s *ccSession) usedAt() int64 { return max(s.GenSince, s.ReviewSince, s.FinishedAt) }

type ccEvent struct {
	SessionID        string          `json:"session_id"`
	Cwd              string          `json:"cwd"`
	HookEventName    string          `json:"hook_event_name"`
	NotificationType string          `json:"notification_type"`
	Message          string          `json:"message"`
	Error            json.RawMessage `json:"error"` // StopFailure 的錯誤種類（rate_limit、server_error …）
	ToolName         string          `json:"tool_name"`
	ToolInput        json.RawMessage `json:"tool_input"`
	ToolUseID        string          `json:"tool_use_id"`
	TranscriptPath   string          `json:"transcript_path"`
	Prompt           string          `json:"prompt"`   // UserPromptSubmit：這一輪的內容
	Reason           string          `json:"reason"`   // SessionEnd：clear / logout / other …
	AgentID          string          `json:"agent_id"` // 在子代理裡觸發時才有
}

// 不是你送的那一輪：Claude App 自動叫醒（別的工作階段回報、背景工作結束、工作階段之間傳訊息）。
// 你自己打的訊息前面也可能先有 <system-reminder> 提示，所以先拿掉那些，剩下的是空的或是這些標記開頭才算
var ccReminderRE = regexp.MustCompile(`(?s)^\s*<system-reminder>.*?</system-reminder>`)

func ccAutoPrompt(p string) bool {
	for {
		q := ccReminderRE.ReplaceAllString(p, "")
		if q == p {
			break
		}
		p = q
	}
	p = strings.TrimSpace(p)
	if p == "" {
		return true
	}
	for _, tag := range []string{"<side-sessions-event>", "<cross-session-message", "<task-notification>", "[SYSTEM NOTIFICATION"} {
		if strings.HasPrefix(p, tag) {
			return true
		}
	}
	return false
}

// 對話在哪個程式裡跑：紀錄檔每則對話都有 entrypoint。同一個對話可以換程式接著跑（Claude App 開的、之後在 Orca 續聊），看最後一則
const ccHostCheck = 5 * time.Second

func ccTranscriptHost(path string) string {
	if !strings.EqualFold(filepath.Ext(path), ".jsonl") {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 64 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		f.Seek(st.Size()-tail, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, tail))
	lines := bytes.Split(b, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var l struct {
			Entrypoint string `json:"entrypoint"`
		}
		if json.Unmarshal(lines[i], &l) == nil && l.Entrypoint != "" {
			return l.Entrypoint
		}
	}
	return ""
}

// 你按了中斷（Esc / 停止）時 Claude Code 不送 Stop，綠燈會一直亮：
// 改看對話紀錄檔，最後一則對話是「[Request interrupted by user…」就當作停了
// 紀錄檔是非同步寫入的：中斷後馬上再送一則，新訊息可能還沒寫進去，最後一則還是上一輪的中斷。
// since = 這一輪送出的時間（ms，0 = 不知道），比它早的中斷不算（以前會把剛開始的這一輪熄掉，純文字回答整輪不亮）
const ccInterruptCheck = 2 * time.Second

// 按停止後多久內的 SessionEnd 算是同一件事（實測同一秒到；紀錄檔可能先被看到）
const ccStopEnd = 10 * time.Second

func ccInterrupted(path string, since int64) bool {
	if !strings.EqualFold(filepath.Ext(path), ".jsonl") {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	const tail = 64 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		f.Seek(st.Size()-tail, 0)
	}
	b := make([]byte, tail)
	n, _ := f.Read(b)
	lines := bytes.Split(b[:n], []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var l struct {
			Type      string `json:"type"`
			Timestamp string `json:"timestamp"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(lines[i], &l) != nil || (l.Type != "user" && l.Type != "assistant") {
			continue // 第一行可能被切斷；其他種類（附件、系統紀錄…）不算對話
		}
		if l.Type != "user" {
			return false
		}
		text := string(l.Message.Content)
		var parts []struct {
			Type, Text string
		}
		if json.Unmarshal(l.Message.Content, &parts) == nil {
			text = ""
			for _, p := range parts {
				if p.Type == "text" {
					text += p.Text
				}
			}
		} else {
			json.Unmarshal(l.Message.Content, &text)
		}
		if !strings.HasPrefix(strings.TrimSpace(text), "[Request interrupted by user") {
			return false
		}
		at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		return err != nil || at.UnixMilli() >= since // 沒有時間就照舊當作這一輪的
	}
	return false
}

// Claude 問你問題用的工具（看工具，不看按鈕文字：按鈕每次都不一樣）
//
//	now：題目一出現就在等你（選擇題 AskUserQuestion、核准計畫 ExitPlanMode）
//	after：這輪結束時才問（Claude App 的「下一步」方塊 = wrap_up 工具帶 ask）
func ccAskKind(tool string, input json.RawMessage) string {
	switch {
	case tool == "AskUserQuestion" || tool == "ExitPlanMode":
		return "now"
	case strings.HasSuffix(tool, "wrap_up"):
		var in struct {
			Ask string `json:"ask"`
		}
		if json.Unmarshal(input, &in) == nil && strings.TrimSpace(in.Ask) != "" {
			return "after"
		}
	}
	return ""
}

// StopFailure 的錯誤種類 → 螢幕上的短字（螢幕只有英文字型，用大寫）
func ccErrMsg(raw json.RawMessage) string {
	var kind string
	if json.Unmarshal(raw, &kind) != nil {
		var obj struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			kind = obj.Type
		}
	}
	switch k := strings.ToLower(kind); {
	case strings.Contains(k, "rate_limit"), strings.Contains(k, "overloaded"):
		return "RATE LIMIT"
	case strings.Contains(k, "auth"):
		return "AUTH FAILED"
	case strings.Contains(k, "billing"):
		return "BILLING"
	case strings.Contains(k, "max_output_tokens"):
		return "TOO LONG"
	default:
		return "API ERROR"
	}
}

// hook 的內容：PostToolUse 帶著整個工具結果，好幾 MB 是正常的（2026-12-21 實測 2.7 MB）。
// 以前只讀 1 MB，後面切掉就解析失敗、整個事件不見：剛好是你按允許後的那一個時，黃燈會一直亮到下一個事件
const ccMaxBody = 64 << 20

func ccReadBody(r io.Reader) ([]byte, error) { return io.ReadAll(io.LimitReader(r, ccMaxBody)) }

// 收到一個 hook 事件
func (c *ClaudeCode) Handle(body []byte) error {
	var e ccEvent
	if err := json.Unmarshal(body, &e); err != nil {
		return err
	}
	if e.SessionID == "" || e.HookEventName == "" {
		return errors.New("missing session_id / hook_event_name")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	ms := now.UnixMilli()
	c.lastAt = now
	s := c.sessions[e.SessionID]
	if s == nil {
		if e.HookEventName == "SessionEnd" {
			return nil
		}
		s = &ccSession{ID: e.SessionID}
		c.sessions[e.SessionID] = s
	}
	if e.Cwd != "" {
		s.Cwd = e.Cwd
		if s.Home == "" {
			s.Home = e.Cwd
		}
	}
	if e.TranscriptPath != "" {
		s.Transcript = e.TranscriptPath
	}
	s.Last = now
	startGen := func() {
		if !s.Gen {
			s.Gen, s.GenSince = true, ms
		}
	}
	switch e.HookEventName {
	case "UserPromptSubmit":
		// 自動叫醒的一輪：你還沒回答的問題方塊還在，這一輪結束時要亮回黃燈（除非這一輪的 wrap_up 換掉了方塊）
		keepAsk := s.Review && s.Asking && e.Prompt != "" && ccAutoPrompt(e.Prompt)
		s.Gen, s.GenSince, s.Review, s.PromptAt = true, ms, false, ms
		s.Failed, s.ErrMsg = false, ""
		s.stoppedAt = time.Time{}
		s.Asking, s.AskAfter = false, keepAsk
	case "PermissionRequest":
		startGen()
		if !s.Review {
			s.Review, s.ReviewSince = true, ms
		}
		s.AskAt, s.Waiting, s.AskAgent = ms, false, e.AgentID
	case "Notification":
		// 只有「等你允許」的通知才算需審核（idle_prompt 等其他通知不理）
		if e.NotificationType == "permission_prompt" || (e.NotificationType == "" && strings.Contains(strings.ToLower(e.Message), "permission")) {
			startGen()
			if !s.Review {
				s.Review, s.ReviewSince = true, ms
			}
			s.Waiting = true
		}
	case "PreToolUse", "PostToolUse", "PostToolUseFailure", "PermissionDenied", "SubagentStop":
		// 正在用工具 = 正在工作（AIMonitor 中途重啟、沒看到 UserPromptSubmit 時也能補回來）；
		// 你按了允許（或拒絕）之後，它也是靠這些事件繼續工作
		startGen()
		if e.HookEventName == "PreToolUse" {
			switch ccAskKind(e.ToolName, e.ToolInput) {
			case "now": // 題目出現了：等你回答（回答後的 PostToolUse 會熄）
				if !s.Review {
					s.ReviewSince = ms
				}
				s.Review, s.Waiting, s.Asking, s.AskAgent = true, true, true, e.AgentID
				c.saveLocked() // 這裡就結束了：不存的話 AIMonitor 這時重開，黃燈會變回生成中
				return nil
			case "after":
				s.AskAfter, s.AskID = true, e.ToolUseID
			default:
				if strings.HasSuffix(e.ToolName, "wrap_up") {
					s.AskAfter = false // 最後一次 wrap_up 說了算：帶 ask 那次被拒絕、改成不帶 ask 再呼叫時不要亮黃燈
				}
			}
		}
		if e.HookEventName == "PostToolUseFailure" && strings.HasSuffix(e.ToolName, "wrap_up") {
			s.AskAfter = false // 帶 ask 的 wrap_up 失敗了：方塊沒出現，不算要問你
		}
		// 還在等你允許、這個事件卻是別的代理（子代理跟主對話同時在跑）：不是你回答了，黃燈留著。
		// 同一個代理同時用好幾個工具時分不出來，照舊當作回答了（PermissionRequest 沒有工具呼叫的 id 可以對）
		if !s.Review || e.AgentID == s.AskAgent {
			s.Review, s.Asking, s.AskAgent = false, false, ""
		}
	case "Stop":
		if s.Gen || s.Review {
			s.FinishedAt = ms
		}
		s.Gen, s.Review = false, false
		s.Failed, s.ErrMsg = false, ""
		if s.AskAfter { // 結尾問了你問題：等你回覆（送出下一則訊息才熄）
			s.Review, s.ReviewSince, s.Waiting, s.Asking, s.AskAfter = true, ms, true, true, false
		}
	case "StopFailure":
		// API 錯誤（額度用完、伺服器錯誤…）：紅燈，就算 AIMonitor 晚開、沒看到開始也要亮
		s.FinishedAt = ms
		s.Gen, s.Review = false, false
		s.Failed, s.ErrMsg = true, ccErrMsg(e.Error)
	case "SessionEnd":
		// 在 Orca 裡按停止會直接結束對話，下一則訊息再用同一個 id 續聊：對話還開著，留著當待命（跟其他待命的對話一樣，太久沒動靜才移除）。
		// 以前馬上拿掉，同一個工作區有閒置的 Codex 時主畫面就跳到 ChatGPT，再送訊息才跳回來
		// 只限 Orca、這一輪還沒做完的：終端機 / Claude App 關掉、/clear、做完或問完問題之後才結束的，照舊馬上拿掉
		stopped := s.Gen || !s.stoppedAt.IsZero() && now.Sub(s.stoppedAt) < ccStopEnd
		if h := ccTranscriptHost(s.Transcript); h != "" {
			s.Host = h // 剛開始的對話可能還沒看過；最後一則太長讀不到時用之前記下的
		}
		if stopped && e.Reason != "clear" && e.Reason != "logout" && s.Host == "orca" {
			s.Gen, s.Review, s.Waiting, s.Asking, s.AskAfter = false, false, false, false, false // 不亮完成
			break
		}
		if e.Reason == "other" && s.Host == "orca" {
			c.forgetLocked(e.SessionID, s) // 你關掉的，或 Orca 自己收掉閒置的對話（約 30 分鐘），分不出來
			break
		}
		delete(c.sessions, e.SessionID)
	}
	c.saveLocked()
	return nil
}

// 轉成偵測項目（每次掃描時和桌面 App / 瀏覽器的結果合併）
func (c *ClaudeCode) Items() []Item {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	var out []Item
	changed := false
	defer func() {
		if changed {
			c.saveLocked()
		}
	}()
	for id, s := range c.sessions {
		if s.Review && !s.Waiting && s.AskAt != 0 && now.UnixMilli()-s.AskAt > ccReviewGrace.Milliseconds() {
			s.Review = false // 沒收到「還在等你」的通知：你已經按了允許，工具正在跑
			changed = true
		}
		if s.Gen && !s.Review && !c.loadedAt.IsZero() && s.Last.Before(c.loadedAt) && now.Sub(c.loadedAt) > ccRestoredStale {
			s.Gen = false // 讀回來的生成中一直沒新事件：重啟期間已經結束了（不算完成，不亮綠燈）
			changed = true
		}
		if (s.Gen || s.Review) && s.Transcript != "" && now.Sub(s.checkedAt) >= ccInterruptCheck {
			s.checkedAt = now
			if ccInterrupted(s.Transcript, s.PromptAt) {
				s.Gen, s.Review, s.Waiting, s.Asking, s.AskAfter = false, false, false, false, false // 你自己停的：不亮完成
				s.stoppedAt = now
				changed = true
			}
		}
		// 剛開始的那幾秒紀錄檔可能還沒寫到這一輪（換程式續聊時最後一則還是舊的），所以在跑的時候隔幾秒再看一次、結束後再看一次
		if s.Transcript != "" && now.Sub(s.hostAt) >= ccHostCheck && (s.Gen || s.Review || s.hostAt.Before(s.Last.Add(ccHostCheck))) {
			s.hostAt = now
			if h := ccTranscriptHost(s.Transcript); h != "" && h != s.Host {
				s.Host, changed = h, true
			}
		}
		idle := !s.Gen && !s.Review
		// 很久沒動靜的工作階段就移除（終端機直接關掉時不一定有 SessionEnd）
		if (idle && now.Sub(s.Last) > 15*time.Minute) || now.Sub(s.Last) > 3*time.Hour {
			c.forgetLocked(id, s)
			changed = true
			continue
		}
		short := shortID(id)
		label := "Claude Code"
		if s.Cwd != "" {
			label += " · " + filepath.Base(strings.ReplaceAll(s.Cwd, "\\", "/"))
		}
		it := Item{
			Key: "cc:" + short, AI: "claude", Focused: c.focusedLocked(s), notInApp: s.Host == "orca",
			Gen: s.Gen, GenSince: s.GenSince, Review: s.Review, ReviewSince: s.ReviewSince, FinishedAt: s.FinishedAt,
			Failed: s.Failed, Msg: s.ErrMsg, Asking: s.Review && s.Asking,
			Buttons: []string{label},
		}
		if c.appPerms != nil && s.Gen && !s.Review {
			if at, ok := c.appPerms.Waiting(id); ok { // App 跳出權限詢問在等你（hooks 不會說）
				it.Review, it.ReviewSince = true, at.UnixMilli()
			}
		}
		if c.appBox != nil && s.boxCandidate() {
			// 只疊在這次的結果上，不改 s.Review：不然「15 分鐘沒動靜就移除」和完成次數都會跟著變
			// AIMonitor 在這一輪中途才開的話沒有 PromptAt，用看到它開始跑的時間：對話檔還停在上一輪就不算
			if c.appBox.Asking(id, max(s.PromptAt, s.GenSince)) && s.SeenFin != s.FinishedAt {
				it.Review, it.ReviewSince, it.Asking = true, s.FinishedAt, true
				if s.BoxFin != s.FinishedAt {
					s.BoxFin, changed = s.FinishedAt, true
					if c.log != nil {
						c.log("claude app: %s is waiting for your answer (seen %d ms after stop)", shortID(id), now.UnixMilli()-s.FinishedAt)
					}
				}
			}
			it.hold = s.BoxFin != s.FinishedAt && s.SeenFin != s.FinishedAt && now.UnixMilli()-s.FinishedAt < boxSettle.Milliseconds()
		}
		it.told = s.FinishedAt != 0 && (s.BoxFin == s.FinishedAt || s.SeenFin == s.FinishedAt)
		out = append(out, it)
	}
	for k, s := range c.quiet {
		if now.UnixMilli()-s.usedAt() > ccQuietKeep.Milliseconds() {
			delete(c.quiet, k)
			continue
		}
		out = append(out, Item{Key: "cc:quiet:" + k, AI: "claude", Focused: c.focusedLocked(s), notInApp: true, quiet: true, usedAt: s.usedAt(),
			here: c.viewing != nil && (c.viewing(s.Home) || c.viewing(s.Cwd))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// 去抖：App 比 Stop 事件晚 40～60 ms（實測）才寫下「在等你」。做完 0.4 秒後才換燈，不要先閃一下綠燈再變黃。
// 只延後畫面（Item.hold）：完成時間、次數、額度重讀都照真正的完成時間算
const boxSettle = 400 * time.Millisecond

// 在 Claude App 裡、正常做完、沒有在等你允許的對話：App 可能在等你回答。
// 剛開始的對話還不知道在哪個程式裡跑（Claude Code 的紀錄檔晚幾秒才寫），也要問：App 的對話檔裡有它就是 App 的
func (s *ccSession) boxCandidate() bool {
	return (s.Host == "claude-desktop" || s.Host == "") && !s.Gen && !s.Review && !s.Failed && s.FinishedAt != 0
}

// 要看 App 對話檔的對話（沒有就不用讀檔）
func (c *ClaudeCode) AppBoxIDs() (ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, s := range c.sessions {
		if s.boxCandidate() {
			ids = append(ids, id)
		}
	}
	return ids
}

// 只接受 Claude Code 的 http hook：不帶 Origin（瀏覽器發的請求一定會帶）、Content-Type 是 JSON
// （網頁要送 JSON 必須先過 CORS 預檢，我們不回應預檢，所以網頁送不進來）
func ccRequestAllowed(origin, contentType string) bool {
	return origin == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "application/json")
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// 長按 BOOT：「等你回覆」的黃燈標為已讀（權限提示不熄：工作真的卡在那裡）
func (c *ClaudeCode) AckQuestions() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.sessions {
		if s.Asking && !s.Gen {
			s.Review, s.Asking = false, false
		}
		if s.boxCandidate() {
			s.SeenFin = s.FinishedAt
		}
	}
	c.saveLocked()
}

// 「下一步」方塊被你按叉叉收掉了：黃燈熄掉（每次掃描呼叫；沒有方塊在等你就不讀 App 的檔案）
func (c *ClaudeCode) PollDismissed() {
	c.mu.Lock()
	var ids []string
	for id, s := range c.sessions {
		if k := c.openAskLocked(id, s); k != "" {
			ids = append(ids, k)
		}
	}
	asks := c.appAsks
	c.mu.Unlock()
	if len(ids) == 0 || asks == nil {
		return
	}
	gone := asks.Dismissed(ids) // 讀檔案時不鎖著：hook 事件不用等
	if len(gone) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for id, s := range c.sessions {
		if gone[c.openAskLocked(id, s)] {
			s.Review, s.Waiting, s.Asking = false, false, false
			s.SeenFin = s.FinishedAt
			changed = true
		}
	}
	if changed {
		c.saveLocked()
	}
}

// 正在等你的「下一步」方塊的 ID，沒有就是空的（選擇題、權限提示不算：那些回答時有事件）。
// 舊版 App 是 wrap_up 的 tool_use_id，新版是 App 對話檔裡那則回答的 ID（呼叫時要持有 c.mu）
func (c *ClaudeCode) openAskLocked(id string, s *ccSession) string {
	if s.Review && s.Asking && !s.Gen {
		return s.AskID
	}
	if c.appBox != nil && s.boxCandidate() && s.BoxFin == s.FinishedAt && s.SeenFin != s.FinishedAt {
		return c.appBox.AskUUID(id)
	}
	return ""
}

func (c *ClaudeCode) Status() (sessions int, last time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sessions), c.lastAt
}

// ---------- ~/.claude/settings.json 的 hooks 設定 ----------

// 要掛上的事件（Notification 只聽「等你允許」）
var ccEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "PermissionDenied", "Notification", "Stop", "StopFailure", "SessionEnd"}

func isOurGroup(g interface{}) bool {
	m, ok := g.(map[string]interface{})
	if !ok {
		return false
	}
	hs, _ := m["hooks"].([]interface{})
	for _, h := range hs {
		if hm, ok := h.(map[string]interface{}); ok {
			if u, _ := hm["url"].(string); strings.Contains(u, "127.0.0.1:"+ccPort+"/cc") {
				return true
			}
		}
	}
	return false
}

// 回傳加上（install=true）或移除（false）AIMonitor hooks 後的設定內容；其他設定原封不動
func ccPatchSettings(orig []byte, install bool) ([]byte, error) {
	root := map[string]interface{}{}
	if len(bytes.TrimSpace(orig)) > 0 {
		d := json.NewDecoder(bytes.NewReader(orig))
		d.UseNumber()
		if err := d.Decode(&root); err != nil {
			return nil, errors.New("settings.json 格式無法解析，為了安全不修改它：" + err.Error())
		}
	}
	hooks, _ := root["hooks"].(map[string]interface{})
	if hooks == nil {
		if root["hooks"] != nil {
			return nil, errors.New("settings.json 的 hooks 格式不是預期的物件，為了安全不修改它")
		}
		hooks = map[string]interface{}{}
	}
	// 先移除舊的（避免重複）
	for ev, v := range hooks {
		arr, ok := v.([]interface{})
		if !ok {
			continue
		}
		var keep []interface{}
		for _, g := range arr {
			if !isOurGroup(g) {
				keep = append(keep, g)
			}
		}
		if len(keep) == 0 {
			delete(hooks, ev)
		} else {
			hooks[ev] = keep
		}
	}
	if install {
		for _, ev := range ccEvents {
			h := map[string]interface{}{"type": "http", "url": ccURL, "timeout": 2}
			g := map[string]interface{}{"hooks": []interface{}{h}}
			if ev == "Notification" {
				g["matcher"] = "permission_prompt"
			}
			arr, _ := hooks[ev].([]interface{})
			hooks[ev] = append(arr, g)
		}
	}
	if len(hooks) == 0 {
		delete(root, "hooks")
	} else {
		root["hooks"] = hooks
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ccInstalledIn(b []byte) bool {
	return bytes.Contains(b, []byte("127.0.0.1:"+ccPort+"/cc"))
}
