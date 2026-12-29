package main

// 偵測程式（scan_windows.go）的記憶體保險：正常約 55～60 MB。以前 PowerShell 版讀畫面會漏記憶體，2026-12-29 發現時開 20 小時吃掉 4.8 GB，
// 沒有任何地方看得出來。原因修掉了（uia_windows.go），這裡再擋一次：超過上限就寫紀錄，挑沒事的時候重開它

import (
	"strings"
	"time"
)

const (
	monMemSoft = 200 // MB：超過就等沒事的時候重開
	monMemHard = 600 // MB：一直等不到也重開（可能漏掉一次完成，總比拖慢整台電腦好）
)

// mb = 現在用多少；quiet = 畫面偵測那邊沒有事情要記
func monMemRestart(mb float64, quiet bool) bool {
	return mb >= monMemHard || mb >= monMemSoft && quiet
}

// 畫面偵測的項目（app: / web:）都沒事：沒有在跑、沒在等你、沒有還沒看的燈，也沒有追蹤中的背景對話。
// 這些只記在偵測程式的記憶體裡，重開就忘了
func (s *State) MonitorQuiet() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UnixMilli()
	for k, it := range s.items {
		if !strings.HasPrefix(k, "app:") && !strings.HasPrefix(k, "web:") {
			continue
		}
		if it.Gen || it.Review || it.doneUntil > now || strings.Contains(k, ":bg:") {
			return false
		}
	}
	return len(s.pending) == 0
}

// 偵測程式結束後等多久再開。開了很快又結束（一直失敗、或記憶體一直超過）就越等越久，最多 1 分鐘
func monRestartWait(last, lived time.Duration) time.Duration {
	const first, longest = 3 * time.Second, time.Minute
	if last == 0 || lived > 5*time.Minute {
		return first
	}
	return min(last*2, longest)
}
