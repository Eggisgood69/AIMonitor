package main

// 「重新整理」（設定視窗、系統匣選單）：馬上重讀每一份額度，並告訴使用者讀到了沒。
// 有沒有讀到看額度的更新時間（SetQuota 蓋的 Quota.T），不另外接每一家的回報。
// 這個檔案不依賴 Windows，真的去讀的部分在 refresh_windows.go

import (
	"strings"
	"sync"
	"time"
)

const (
	refreshTimeout = 40 * time.Second // Gemini 要開網頁（約 10 秒）；ChatGPT 小頁面讀不到時還會再開一次完整頁面
	refreshOKFor   = 4 * time.Second  // 「已更新」顯示多久；這段時間按了不會再讀一次
	refreshFailFor = 20 * time.Second // 「沒讀到」顯示多久
)

var quotaNames = map[string]string{"claude": "Claude", "chatgpt": "ChatGPT", "gemini": "Gemini", quotaAgy: "Antigravity"}

type refresher struct {
	mu      sync.Mutex
	running bool
	start   time.Time
	want    []string // 還沒讀到的
	end     time.Time
	failed  []string
}

// 開始一次。正在讀、或剛剛才讀完：回 false，不用再讀（連按不會一直打網站）
func (r *refresher) begin(now time.Time, keys []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running || len(r.failed) == 0 && !r.end.IsZero() && now.Sub(r.end) < refreshOKFor {
		return false
	}
	r.running, r.start, r.want, r.failed = len(keys) > 0, now, append([]string{}, keys...), nil
	r.end = time.Time{} // 每家都沒登入（keys 是空的）：照樣試，但不寫「已更新」
	return true
}

type refreshView struct {
	Running bool   `json:"running"`
	OK      bool   `json:"ok"`  // 剛讀完，全部讀到
	Err     string `json:"err"` // 剛讀完，這幾家沒讀到
}

// 現在的進度。readAt = 那份額度最後一次讀到的時間
func (r *refresher) view(now time.Time, readAt func(key string) time.Time) refreshView {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		var left []string
		for _, k := range r.want {
			if readAt(k).Before(r.start) {
				left = append(left, k)
			}
		}
		r.want = left
		if len(left) > 0 && now.Sub(r.start) < refreshTimeout {
			return refreshView{Running: true}
		}
		r.running, r.end = false, now
		for _, k := range left {
			r.failed = append(r.failed, quotaNames[k])
		}
	}
	since := now.Sub(r.end)
	switch {
	case r.end.IsZero():
	case len(r.failed) > 0 && since < refreshFailFor:
		return refreshView{Err: strings.Join(r.failed, "、") + " 沒讀到"}
	case len(r.failed) == 0 && since < refreshOKFor:
		return refreshView{OK: true}
	}
	return refreshView{}
}
