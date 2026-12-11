package main

// claude.ai 對話列表（claudechat.go）的 Windows 端：設定、定時叫設定視窗那個網頁讀（ui.js __aimonConv）、收回應

import (
	"encoding/json"
	"time"

	webview2 "github.com/jchv/go-webview2"
)

var claudeChats = NewClaudeChats(nil)

func chatSyncEnabled() bool {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return !settings.NoChatSync
}

func setChatSync(on bool) {
	settingsMu.Lock()
	settings.NoChatSync = !on
	settingsMu.Unlock()
	saveSettings()
	claudeChats.SetEnabled(on)
	logf("claude chats: server sync %s", map[bool]string{true: "on", false: "off"}[on])
	rescan()
}

// 有聊天可能在跑時每 2 秒讀一次（Observe 決定；沒有就完全不讀）。
// 用主視窗的網頁讀：背景 WebView 不能 await Go 的綁定，主視窗可以；頁面送回來的只有標題與時間
func chatPollLoop(w webview2.WebView) {
	for range time.Tick(500 * time.Millisecond) {
		if !claudeChats.ShouldPoll() {
			continue
		}
		w.Dispatch(func() { w.Eval("window.__aimonConv && window.__aimonConv()") })
	}
}

func onConv(raw string) {
	var d struct {
		OK     bool         `json:"ok"`
		Status int          `json:"status"`
		Now    string       `json:"now"` // 伺服器的 Date 標頭（電腦的時鐘可能差好幾分鐘，實測快 101 秒）
		Convs  []serverConv `json:"convs"`
	}
	if json.Unmarshal([]byte(raw), &d) != nil {
		return
	}
	changed, healthy := claudeChats.ApplyServer(d.OK, d.Status, d.Now, d.Convs)
	if changed {
		// 只記狀態碼，不記回應內容（裡面有對話標題、ID）
		if healthy {
			logf("claude chats: server sync ok")
		} else {
			logf("claude chats: server sync failed (status %d), using screen detection only", claudeChats.Status()["status"])
		}
	}
	rescan()
}
