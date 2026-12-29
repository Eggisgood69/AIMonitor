package main

// ChatGPT / Gemini：各用一個隱藏的內建瀏覽器視窗保持登入，定時讀取用量。
//
// 省記憶體：完整的網頁一個就吃 300-500 MB，平常停在 idle 頁——
//   - ChatGPT：同網站的極小頁面（robots.txt），一樣能帶登入 cookie 打 API。讀不到時開一次完整頁面（過 Cloudflare 驗證、刷新登入）
//   - Gemini：用量只能從 /usage 頁面上讀，所以讀的時候才開，讀完換成空白頁

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	webview2 "github.com/jchv/go-webview2"
)

//go:embed providers.js
var providersJS string

type provView struct {
	ai, name, url string
	idle          string // 平常停的頁面（見檔案開頭）
	w             webview2.WebView
	hwnd          uintptr
	// 以下由 provMu 保護
	full      bool      // 目前開著完整頁面
	fullAt    time.Time // 開完整頁面的時間（太久沒讀到就回 idle 頁）
	fullTried time.Time // ChatGPT：上次因為讀不到而開完整頁面的時間
	idleAt    time.Time // 回 idle 頁的時間
	replyAt   time.Time // 上次收到 providers.js 回報的時間
}

const (
	fullTimeout  = 90 * time.Second // 完整頁面開著這麼久還沒讀到用量：回 idle 頁
	fullRetryGap = 30 * time.Minute // ChatGPT 小頁面讀不到時，最多這麼久開一次完整頁面
)

// 切換頁面（呼叫時要持有 provMu；實際的 Navigate 排到主視窗的執行緒）
func (p *provView) goFull(why string) {
	p.full, p.fullAt = true, time.Now()
	if why != "" {
		logf("%s: open full page (%s)", p.ai, why)
	}
	wv.Dispatch(func() { p.w.Navigate(p.url) })
}

func (p *provView) goIdle() {
	p.full, p.idleAt = false, time.Now()
	wv.Dispatch(func() { p.w.Navigate(p.idle) })
}

type provStatus struct {
	Login     string `json:"login"` // unknown / in / out
	Err       string `json:"err"`
	Diag      string `json:"diag"`
	Note      string `json:"note"`
	WLabel    string `json:"wlabel"`
	SLabel    string `json:"slabel"`
	LoginMode bool   `json:"loginMode"`
}

var (
	provs   = map[string]*provView{}
	provMu  sync.Mutex
	provSt  = map[string]*provStatus{"chatgpt": {Login: "unknown"}, "gemini": {Login: "unknown"}}
	oldProc = map[uintptr]uintptr{}
	hideCB  uintptr
)

// 讓任何視窗按「關閉」時只是隱藏
func subclassHide(h uintptr) {
	if hideCB == 0 {
		hideCB = syscall.NewCallback(func(hw, msg, wp, lp uintptr) uintptr {
			if msg == wmClose {
				procShowWindow.Call(hw, swHide)
				providerClosed(hw)
				return 0
			}
			r, _, _ := procCallWindowPrc.Call(oldProc[hw], hw, msg, wp, lp)
			return r
		})
	}
	old, _, _ := procSetWindowLong.Call(h, ^uintptr(3), hideCB)
	oldProc[h] = old
}

// 使用者自己關掉登入視窗：當作登入結束，馬上讀一次用量
// （以前還留在登入模式：頁面不自動找用量頁、也不回 idle 頁，Gemini 一直沒有額度）
func providerClosed(hw uintptr) {
	provMu.Lock()
	ai := ""
	for k, p := range provs {
		if p.hwnd == hw && provSt[k] != nil && provSt[k].LoginMode {
			provSt[k].LoginMode = false
			ai = k
		}
	}
	provMu.Unlock()
	if ai != "" {
		logf("%s: login window closed by user", ai)
		go pollProviders(ai)
	}
}

// 在主執行緒（wv.Run 之前）呼叫
func createProviders() {
	for _, p := range []*provView{
		{ai: "chatgpt", name: "ChatGPT", url: "https://chatgpt.com/", idle: "https://chatgpt.com/robots.txt"},
		{ai: "gemini", name: "Gemini", url: "https://gemini.google.com/usage", idle: "about:blank", full: true},
	} {
		w := newWebView(webview2.WebViewOptions{
			DataPath:      filepath.Join(appDir, "WebView2"),
			AutoFocus:     true,
			WindowOptions: webview2.WindowOptions{Title: p.name + " 登入 — " + appTitle, Width: 520, Height: 760, Center: true},
		})
		if w == nil {
			logf("provider %s: webview failed", p.ai)
			continue
		}
		p.w = w
		p.hwnd = uintptr(w.Window())
		procShowWindow.Call(p.hwnd, swHide)
		subclassHide(p.hwnd)
		ai := p.ai
		w.Bind("aimonUsage", func(raw string) string { onProviderUsage(ai, raw); return "ok" })
		w.Init(providersJS)
		if p.full {
			p.fullAt = time.Now()
			w.Navigate(p.url) // Gemini：開機先讀一次
		} else {
			p.idleAt = time.Now()
			w.Navigate(p.idle)
		}
		provMu.Lock() // 這時別的 goroutine 可能已經在讀（登入視窗、額度重置後重讀）
		provs[p.ai] = p
		provMu.Unlock()
	}
}

// 所有 WebView 操作都排到主視窗的執行緒
func pollProviders(only string) {
	if wv == nil {
		return
	}
	provMu.Lock()
	defer provMu.Unlock()
	for ai, p := range provs {
		if only != "" && only != ai {
			continue
		}
		if !p.full && p.idle == "about:blank" {
			p.goFull("") // Gemini：開用量頁，載入後 providers.js 會自己讀
			continue
		}
		// 順便告訴頁面是不是在登入視窗裡（是的話 providers.js 不自己點選單、換頁，只看登入了沒）。
		// 不能讓頁面呼叫 Go 函式來問：背景視窗沒有自己的訊息迴圈，綁定函式的回覆永遠送不到，await 會一直卡住
		login := provSt[ai] != nil && provSt[ai].LoginMode
		js := fmt.Sprintf("window.__aimonLogin = %v; window.__aimonPoll && window.__aimonPoll()", login)
		wv.Dispatch(func() { p.w.Eval(js) })
	}
}

// 開著完整頁面的重新整理（idle 頁不用）
func reloadProviders() {
	provMu.Lock()
	defer provMu.Unlock()
	for _, p := range provs {
		if p.full {
			wv.Dispatch(func() { p.w.Navigate(p.url) })
		}
	}
}

// 讀完一次之後：result = ok（讀到用量）/ out（沒登入）/ fail（其他）
//   - 完整頁面：讀到用量或確定沒登入就回 idle 頁；失敗先留著（例如 Cloudflare 驗證還在跑），fullTimeout 後再回去
//   - ChatGPT 小頁面讀不到：開一次完整頁面（fullRetryGap 內最多一次，沒帳號的人才不會一直開）
//
// 登入視窗開著時不動（登入完成時 onProviderUsage 會隱藏視窗並回 idle 頁）
func afterProviderRead(ai, result string) {
	provMu.Lock()
	defer provMu.Unlock()
	p, st := provs[ai], provSt[ai]
	if p == nil || st == nil || st.LoginMode {
		return
	}
	switch {
	case p.full && result != "fail":
		p.goIdle()
	case !p.full && result != "ok" && time.Since(p.fullTried) > fullRetryGap:
		p.fullTried = time.Now()
		p.goFull("idle page: " + result)
	}
}

func showProvider(ai string) {
	provMu.Lock()
	p := provs[ai]
	if p == nil {
		provMu.Unlock()
		return
	}
	provSt[ai].LoginMode = true
	p.full, p.fullAt = true, time.Now()
	provMu.Unlock()
	wv.Dispatch(func() {
		p.w.Navigate(p.url)
		procShowWindow.Call(p.hwnd, swRestore)
		procShowWindow.Call(p.hwnd, swShow)
		procSetForeground.Call(p.hwnd)
	})
	// 頁面載入後 6 秒會自己讀一次：在那之前先告訴它在登入視窗裡（之後每 10 秒 providerLoop 會再說一次）
	go func() {
		for _, d := range []time.Duration{2 * time.Second, 2 * time.Second} {
			time.Sleep(d)
			pollProviders(ai)
		}
	}()
}

// providers.js 回報的用量（Gemini 在頁面上解析好；ChatGPT 改傳原始回應，在 Go 端解析）
type providerQuota struct {
	P5     float64 `json:"p5"`
	PW     float64 `json:"pw"`
	R5     float64 `json:"r5"`
	RW     float64 `json:"rw"`
	Plan   string  `json:"plan"`
	Len5   float64 `json:"len5"`
	LenW   float64 `json:"lenw"`
	SLabel string  `json:"slabel"`
}

func onProviderUsage(ai, raw string) {
	var d struct {
		Login *bool          `json:"login"`
		Error string         `json:"error"`
		Diag  string         `json:"diag"`
		Quota *providerQuota `json:"quota"`
		Wham  string         `json:"wham"` // ChatGPT：wham/usage 的原始回應，在 Go 端解析（chatgpt.go）
	}
	if json.Unmarshal([]byte(raw), &d) != nil {
		return
	}
	if d.Wham != "" {
		d.Quota = nil
		if u, ok := parseChatGPTUsage([]byte(d.Wham), time.Now()); ok {
			d.Quota = &providerQuota{P5: u.P5, PW: u.PW, R5: float64(u.R5), RW: float64(u.RW), Plan: u.Plan, Len5: float64(u.Len5), LenW: float64(u.LenW)}
		}
	}
	provMu.Lock()
	st := provSt[ai]
	if st == nil {
		provMu.Unlock()
		return
	}
	if p := provs[ai]; p != nil {
		p.replyAt = time.Now()
	}
	if d.Diag != "" {
		st.Diag = d.Diag
		if len(st.Diag) > 1500 {
			st.Diag = st.Diag[:1500]
		}
	}
	if d.Error != "" {
		st.Err = d.Error
		provMu.Unlock()
		logf("%s usage error: %s", ai, d.Error)
		afterProviderRead(ai, "fail")
		return
	}
	hideNow := false
	result := "fail"
	if d.Login != nil && !*d.Login {
		result = "out"
	}
	if d.Login != nil {
		if *d.Login {
			st.Login = "in"
			if st.LoginMode {
				st.LoginMode = false
				hideNow = true
			}
		} else {
			st.Login = "out"
		}
	}
	if d.Quota != nil && (d.Quota.P5 >= 0 || d.Quota.PW >= 0) {
		result = "ok"
		st.Err = ""
		st.Note = d.Quota.Plan
		st.WLabel = "本週"
		st.SLabel = d.Quota.SLabel
		if d.Quota.LenW >= 20*86400 {
			st.WLabel = "本月（30 天）"
		}
		sl, wl := st.SLabel, st.WLabel
		provMu.Unlock()
		nq := Quota{P5: d.Quota.P5, PW: d.Quota.PW, R5: int64(d.Quota.R5), RW: int64(d.Quota.RW), SLabel: sl, WLabel: wl}
		diag := d.Diag
		if ai == "chatgpt" {
			diag = quotaFields(diag)
		} else {
			diag = usageWords(diag) // Gemini 的 diag 是畫面上的文字：可能連側邊欄的對話標題一起讀到
		}
		logQuotaChange(ai, nq, diag)
		state.SetQuota(ai, nq)
		quotaUpdated(ai, nq)
		pushFrame(false)
	} else {
		if d.Login != nil && *d.Login {
			st.Err = "已登入，但讀不到用量"
		}
		provMu.Unlock()
	}
	if hideNow {
		provMu.Lock()
		p := provs[ai]
		provMu.Unlock()
		if p != nil {
			go func() {
				time.Sleep(1500 * time.Millisecond)
				wv.Dispatch(func() { procShowWindow.Call(p.hwnd, swHide) })
				provMu.Lock()
				p.goIdle() // 登入完成：視窗藏起來後回 idle 頁
				provMu.Unlock()
			}()
		}
		return
	}
	afterProviderRead(ai, result)
}

func providersStatus() map[string]interface{} {
	provMu.Lock()
	defer provMu.Unlock()
	out := map[string]interface{}{}
	for ai, st := range provSt {
		m := map[string]interface{}{"login": st.Login, "err": st.Err, "diag": st.Diag, "note": st.Note, "wlabel": st.WLabel, "slabel": st.SLabel, "available": provs[ai] != nil}
		if q := state.GetQuota(ai); q != nil {
			m["quota"] = map[string]interface{}{"p5": q.P5, "pw": q.PW, "r5": q.R5, "rw": q.RW, "age": int(time.Since(q.T).Seconds())}
			if st.WLabel == "" { // 重開後還沒讀到：用快取存的標籤；舊版快取沒有標籤 → 設定視窗寫「上次用量」
				m["slabel"], m["wlabel"] = q.SLabel, q.WLabel
				m["cached"] = q.WLabel == ""
			}
		}
		out[ai] = m
	}
	return out
}

// 等待登入時每 10 秒檢查；平常每 3 分鐘；每 30 分鐘重新整理頁面
func providerLoop() {
	t := 0
	for range time.Tick(10 * time.Second) {
		t += 10
		provMu.Lock()
		var waiting []string
		for ai, st := range provSt {
			if st.LoginMode || st.Login == "unknown" {
				waiting = append(waiting, ai)
			}
		}
		provMu.Unlock()
		for _, ai := range waiting {
			pollProviders(ai)
		}
		// 完整頁面開太久還沒讀到（例如網路斷了、頁面改版）：回 idle 頁，下次讀的時候再開
		provMu.Lock()
		for ai, p := range provs {
			if p.full && !provSt[ai].LoginMode && time.Since(p.fullAt) > fullTimeout {
				logf("%s: no usage from full page in %v, back to idle page", ai, fullTimeout)
				p.goIdle()
			}
			// ChatGPT 小頁面載入後完全沒回報（providers.js 載入後 4 秒會自己讀一次）：當作讀不到
			if !p.full && p.idle != "about:blank" && time.Since(p.idleAt) > time.Minute && p.replyAt.Before(p.idleAt) &&
				time.Since(p.fullTried) > fullRetryGap {
				p.fullTried = time.Now()
				p.goFull("idle page: no reply")
			}
		}
		provMu.Unlock()
		if t%1800 == 0 {
			reloadProviders()
		} else if t%180 == 0 {
			pollProviders("")
		}
	}
}

// ChatGPT 的額度原文是 API 的回應，裡面有 email、帳號 ID：只留查問題用得到的狀態碼和額度欄位，其他都不寫進紀錄。
// （以前是把看起來像帳號的遮掉，回應被截斷、多包一層引號時會漏）
var reQuotaField = regexp.MustCompile(`(wham/usage|conversation_limit) \d{3}\b|\b(plan_type|allowed|limit_reached|used_percent|limit_window_seconds|reset_after_seconds|reset_at)"\s*:\s*(true|false|null|-?\d+(\.\d+)?|"(free|go|plus|pro|team|business|enterprise|edu)")|\b(primary_window|secondary_window)"\s*:\s*(null|\{)`)

func quotaFields(s string) string {
	return strings.ReplaceAll(strings.Join(reQuotaField.FindAllString(s, -1), " "), `"`, "")
}

// 用量畫面會有的字：百分比、時間、日期、「目前用量」這類說明
var reUsageWords = regexp.MustCompile(`(?i)\d{1,3}(\.\d+)?\s*%|\b\d{1,2}[:：]\d{2}\b(\s*(am|pm)\b)?|\d{1,2}\s*(月|日|小時|分鐘|天)|(上|下|中)午|凌晨|晚上|明天|` +
	`目前用量|目前|已使用|已用|剩餘|每[週周日天]|週?上限|用量限制|(重設|重置)(時間)?|` +
	`\b(5-hour|current|usage|limits?|used|left|remaining|weekly|daily|per (week|day)|resets?|tomorrow|(jan(uary)?|feb(ruary)?|mar(ch)?|apr(il)?|may|june?|july?|aug(ust)?|sept?(ember)?|oct(ober)?|nov(ember)?|dec(ember)?) \d{1,2})\b`)

// 只留用量畫面會有的字，其他一律換成「…」，才不會把對話標題、帳號名稱寫進紀錄
func usageWords(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range reUsageWords.FindAllStringIndex(s, -1) {
		if strings.TrimSpace(s[last:m[0]]) != "" {
			b.WriteString("… ")
		}
		b.WriteString(s[m[0]:m[1]] + " ")
		last = m[1]
	}
	if strings.TrimSpace(s[last:]) != "" {
		b.WriteString("…")
	}
	return strings.TrimSpace(b.String())
}

// 額度數字有變才記（追查用；diag 是頁面原文開頭，看得出是哪裡解析錯）。要在 SetQuota 之前呼叫
func logQuotaChange(ai string, nq Quota, diag string) {
	// 重置時間差 1 分鐘內當作沒變：ChatGPT 的重置時間是「還剩幾秒」+ 電腦時間（chatgpt.go），每次讀都會差一兩秒
	near := func(a, b int64) bool { return abs64(a-b) < 60 }
	if old := state.GetQuota(ai); old != nil && old.P5 == nq.P5 && old.PW == nq.PW && near(old.R5, nq.R5) && near(old.RW, nq.RW) {
		return
	}
	ts := func(u int64) string {
		if u == 0 {
			return "-"
		}
		return time.Unix(u, 0).Format("01-02 15:04")
	}
	diag = strings.Join(strings.Fields(diag), " ")
	if r := []rune(diag); len(r) > 700 {
		diag = string(r[:700])
	}
	logf("%s quota: now %.0f%% reset %s, week %.0f%% reset %s | %s", ai, nq.P5, ts(nq.R5), nq.PW, ts(nq.RW), diag)
}
