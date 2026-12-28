package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	claudeCode = NewClaudeCode()
	appPerms   = NewAppPerms(filepath.Join(os.Getenv("LOCALAPPDATA"), "Claude", "logs", "main.log"))
	appBox     = NewAppBox(filepath.Join(os.Getenv("LOCALAPPDATA"), "Claude-Data", "claude_*", "claude-code-sessions", "*", "*"))
	appAsks    = NewAppAsks(func() []string {
		return claudeAppStorageDirs(os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA"))
	}, func(st string) { logf("claude app dismissed boxes: %s", st) })
	codex        = NewCodex(codexSessionsDir())
	lastScanMu   sync.Mutex
	lastScanList []Item
	ccServerErr  string
)

func init() {
	claudeCode.appPerms = appPerms
	claudeCode.appBox = appBox
	claudeCode.log = logf
	claudeCode.appAsks = appAsks
	claudeCode.viewing = orcaView.Viewing
	codex.viewing = orcaView.Viewing
	codex.termFg = claudeCode.TerminalForeground
}

func ccSettingsPath() string {
	home, _ := os.UserHomeDir()
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json")
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// Codex 的對話紀錄（CODEX_HOME 預設 ~/.codex）
func codexSessionsDir() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return filepath.Join(d, "sessions")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex", "sessions")
}

// 本機 HTTP：只聽 127.0.0.1，接收 Claude Code hooks
func startClaudeCodeServer() {
	claudeCode.Load(filepath.Join(appDir, "cc-sessions.json")) // 重啟前的對話狀態
	mux := http.NewServeMux()
	mux.HandleFunc("/cc", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if !ccRequestAllowed(r.Header.Get("Origin"), r.Header.Get("Content-Type")) {
			// 瀏覽器裡的網頁也能對 127.0.0.1 送請求（會帶 Origin）：擋掉，免得網頁亂亮燈
			logf("claude code hook rejected: origin=%q content-type=%q", r.Header.Get("Origin"), r.Header.Get("Content-Type"))
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		body, err := ccReadBody(r.Body)
		if err != nil {
			logf("claude code hook: read body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}")) // 先回應，Claude Code 不用等
		if err := claudeCode.Handle(body); err != nil {
			logf("claude code hook: %v", err)
			return
		}
		// 記下收到的事件（除錯用；每個工具都會觸發的 Pre/PostToolUse 不記，避免洗版）
		var e ccEvent
		if json.Unmarshal(body, &e) == nil && e.HookEventName != "PreToolUse" && e.HookEventName != "PostToolUse" {
			extra := e.NotificationType
			if e.HookEventName == "UserPromptSubmit" && e.Prompt != "" && ccAutoPrompt(e.Prompt) {
				extra = "(auto)" // App 自動叫醒的一輪，不是你送的（不記內容）
			}
			if e.HookEventName == "SessionEnd" {
				extra = e.Reason
			}
			logf("claude code hook: %s %s %s", e.HookEventName, shortID(e.SessionID), extra)
		}
		if e.HookEventName == "Stop" {
			appBox.Refresh()
		}
		go rescan()
		if e.HookEventName == "Stop" {
			time.AfterFunc(boxSettle+20*time.Millisecond, rescan) // Claude App 的對話：這時才知道是綠燈還是黃燈
		}
	})
	mux.HandleFunc("/ext", extHandler) // 瀏覽器擴充功能（ext_windows.go）
	if err := writeExtension(); err != nil {
		logf("extension files: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+ccPort)
	if err != nil {
		ccServerErr = "連接埠 " + ccPort + " 被占用：" + err.Error()
		logf("claude code server: %v", err)
		return
	}
	srv := &http.Server{Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	go srv.Serve(ln)
}

// 偵測程式每次掃描的結果 + Claude Code 的工作階段 + 瀏覽器擴充功能的分頁
func mergedScan(fromMonitor []Item) []Item {
	lastScanMu.Lock()
	if fromMonitor != nil {
		lastScanList = fromMonitor
	}
	base := append([]Item(nil), lastScanList...)
	lastScanMu.Unlock()
	appPerms.Poll() // Claude App 紀錄檔新增的部分（權限詢問）
	if ids := claudeCode.AppBoxIDs(); len(ids) > 0 {
		appBox.Poll(ids) // 做完的對話：App 說在等你回答嗎
	}
	claudeCode.PollDismissed() // 方塊按叉叉收掉了
	base = append(base, claudeCode.Items()...)
	base = append(base, orcaView.Items()...) // Orca 裡的 Google CLI
	if ext := extension.Items(); extEnabled() {
		base = append(base, ext...)
	}
	// 加上 Codex 對話，拿掉跟它重複的 ChatGPT App 畫面項目；Claude App 的背景聊天換成 claude.ai 伺服器的狀態（claudechat.go）
	return claudeChats.Merge(codex.Merge(base))
}

// 合併 + 套用要一次做完：畫面偵測（每秒）、hook 事件、擴充功能都會各自掃描，
// 以前沒有鎖在一起，先合併好的舊結果可能晚套用（完成 → 生成中 → 完成），同一次完成算兩次
var scanMu sync.Mutex

func applyScan(fromMonitor []Item) (finished []string) {
	scanMu.Lock()
	defer scanMu.Unlock()
	return state.ApplyScan(mergedScan(fromMonitor))
}

// hook 事件進來時立刻更新螢幕（不用等下一次掃描）
func rescan() {
	afterScan(applyScan(nil), true)
}

// 每次套用偵測結果之後（畫面偵測每秒一次、Claude Code 事件一進來）：
// 今日統計、送畫面；有 AI 剛完成就過幾秒重新讀它的額度
func afterScan(finished []string, force bool) {
	for _, f := range state.TakeFinished() {
		stats.Add(f.AI, f.Dur)
	}
	pushFrame(force)
	for _, ai := range finished {
		logf("%s finished: re-read quota", ai)
		if ai == "claude" {
			rereadQuota(ai, 3*time.Second)
		} else {
			rereadQuota(ai, 5*time.Second)
		}
	}
}

// 過一會兒重新讀這份額度（quotaKey）
func rereadQuota(key string, after time.Duration) {
	go func() {
		time.Sleep(after)
		switch key {
		case "claude":
			pollUsage()
		case quotaAgy:
			readAgyQuota()
		default:
			pollProviders(key)
		}
	}()
}

func ccInstalled() bool {
	b, err := os.ReadFile(ccSettingsPath())
	return err == nil && ccInstalledIn(b)
}

func ccSetInstalled(install bool) error {
	p := ccSettingsPath()
	orig, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := ccPatchSettings(orig, install)
	if err != nil {
		return err
	}
	if len(orig) > 0 {
		bak := p + ".aimonitor-backup"
		if _, e := os.Stat(bak); os.IsNotExist(e) { // 只保留第一次的原始備份
			os.WriteFile(bak, orig, 0o644)
		}
	}
	os.MkdirAll(filepath.Dir(p), 0o755)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

var ccMsgMu sync.Mutex
var ccMsg string

func ccCmd(install bool) {
	err := ccSetInstalled(install)
	ccMsgMu.Lock()
	defer ccMsgMu.Unlock()
	switch {
	case err != nil:
		ccMsg = "失敗：" + err.Error()
	case install:
		ccMsg = "已連接。新開的 Claude Code 工作階段就會亮燈（已開著的請重新啟動 Claude Code）"
	default:
		ccMsg = "已移除"
	}
	logf("claude code hooks install=%v err=%v", install, err)
}

func claudeCodeStatus() map[string]interface{} {
	n, last := claudeCode.Status()
	ccMsgMu.Lock()
	msg := ccMsg
	ccMsgMu.Unlock()
	m := map[string]interface{}{"installed": ccInstalled(), "sessions": n, "msg": msg, "err": ccServerErr, "path": ccSettingsPath()}
	if !last.IsZero() {
		m["lastAgo"] = fmt.Sprintf("%d", int(time.Since(last).Seconds()))
	}
	return m
}
