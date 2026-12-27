package main

// Antigravity CLI 額度（agy.go）的 Windows 端：執行 `agy usage`

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

var (
	agyMu     sync.Mutex  // 一次只讀一個
	agyWait   atomic.Bool // 已經有一個在排隊：它會讀到最新的，後來的不用再排
	agyTried  time.Time
	agyFailed bool // 上次讀失敗（只在變化時記紀錄）
)

// agy 指令的位置。AIMonitor 執行之後才裝的，行程裡的 PATH 是舊的 → 再看登錄檔裡現在的使用者 PATH
func agyPath() string {
	if p, err := exec.LookPath("agy"); err == nil {
		return p
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue("Path")
	if err != nil {
		return ""
	}
	if x, err := registry.ExpandString(v); err == nil {
		v = x
	}
	for _, d := range filepath.SplitList(v) {
		if p := filepath.Join(d, "agy.exe"); filepath.IsAbs(p) && fileExists(p) {
			return p
		}
	}
	return ""
}

func readAgyQuota() {
	if !agyWait.CompareAndSwap(false, true) {
		return
	}
	agyMu.Lock()
	defer agyMu.Unlock()
	agyWait.Store(false)
	agyTried = time.Now()
	q, err := runAgyUsage()
	if (err != nil) != agyFailed {
		agyFailed = err != nil
		if err != nil {
			logf("agy quota: cannot read: %v", err)
		} else {
			logf("agy quota: reading again")
		}
	}
	if err != nil {
		return // 上一次的數字過 quotaFresh 就不顯示
	}
	logQuotaChange(quotaAgy, q, "")
	state.SetQuota(quotaAgy, q)
	quotaUpdated(quotaAgy, q)
	pushFrame(false)
}

func runAgyUsage() (Quota, error) {
	p := agyPath()
	if p == "" {
		return Quota{}, errors.New("agy not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// 不指定紀錄檔的話，每讀一次就在使用者的 ~/.gemini 多一個檔案
	cmd := exec.CommandContext(ctx, p, "--log-file", "NUL", "usage", "--json")
	cmd.Dir = appDir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return Quota{}, err // 只有結束碼，不含輸出內容
	}
	return parseAgyUsage(out)
}

// 裝了、而且用過（有對話紀錄）。只裝沒用過的可能還沒登入，不去執行它
func agyUsed() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli", "conversations"))
	return err == nil && st.IsDir() && agyPath() != ""
}

// 主畫面是 Antigravity CLI、或設定視窗開著（要顯示它的額度）時定時重讀；沒在用它的人完全不會跑。做完一輪另外會重讀（afterScan）
func agyLoop() {
	for range time.Tick(5 * time.Second) {
		shown := state.QuotaShown() == quotaAgy
		if !shown && !windowVisible() {
			continue
		}
		agyMu.Lock()
		due := time.Since(agyTried) >= agyEvery
		agyMu.Unlock()
		if due && (shown || agyUsed()) {
			readAgyQuota()
		}
	}
}

// 設定視窗用：沒讀到過、或讀不到又太舊了就是 nil（那一行不顯示）
func agyStatus() interface{} {
	q := state.GetQuota(quotaAgy)
	if q == nil {
		return nil
	}
	if time.Since(q.T) >= quotaFresh { // 視窗剛打開：幾秒內 agyLoop 會重讀
		return nil
	}
	return map[string]interface{}{"p5": q.P5, "pw": q.PW, "r5": q.R5, "rw": q.RW}
}
