package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestScanButtonRules(t *testing.T) {
	for n, want := range map[string]string{
		"停止": "stop", "停止回覆": "stop", "停止產生回覆": "stop", "Stop": "stop", "stop generating": "stop", "Stop response": "stop", "中止": "stop",
		"停止此任務": "", "停止此伺服器": "", "停止分享": "", "停止錄音": "", "Stop sharing": "", "停止這個很長很長的按鈕名稱": "", "Stopwatch": "",
		"允許": "review", "允許一次": "review", "Allow once": "review", "Allow for this chat": "review", "Always allow": "review", "核准": "review",
		"允許的工具清單設定在這裡": "", "Disallow": "", "傳送": "", "": "",
	} {
		got := ""
		if isStop(n) {
			got = "stop"
		} else if reviewRE.MatchString(n) {
			got = "review"
		}
		if got != want {
			t.Errorf("%q = %q（要 %q）", n, got, want)
		}
	}
	for n, want := range map[string][3]bool{ // 執行中、等待輸入、未讀
		"執行中": {true, false, false}, "Claude，執行中": {true, false, false}, "Claude,\u00a0running": {true, false, false},
		"等待輸入": {false, true, false}, "Claude，正在等待您的輸入": {false, true, false}, "Needs your input": {false, true, false},
		"未讀回應": {false, false, true}, "Unread": {false, false, true}, "執行中的工作": {}, "Claude": {},
	} {
		if got := [3]bool{busyRE.MatchString(n), waitRE.MatchString(n), unreadRE.MatchString(n)}; got != want {
			t.Errorf("狀態 %q = %v（要 %v）", n, got, want)
		}
	}
}

func TestScanButtonNames(t *testing.T) {
	b := func(name, class string, off bool) uiNode {
		return uiNode{typ: uiButton, name: name, class: class, off: off}
	}
	got := buttonNames([]uiNode{b(" 傳送\u00a0", "", false), b("", "", false), b("設定", "", true), b("再試一次", "", true), b("再試一次", "", false),
		b("Try again", "x button-icon y", false), {typ: uiStatusBar, name: "執行中"}, b("停止", "", true)})
	if want := []string{"傳送", "~再試一次", "再試一次"}; !reflect.DeepEqual(got, want) {
		t.Errorf("按鈕 %q（要 %q）", got, want)
	}
	for in, want := range map[string]string{"範例對話，重新命名工作階段": "範例對話", "範例, 對話，對話載入後即可重新命名": "範例, 對話，對話載入後即可重新命名", "Demo chat, rename session": "Demo chat"} {
		if got := viewTitle([]string{"傳送", in}); got != want {
			t.Errorf("標題 %q = %q（要 %q）", in, got, want)
		}
	}
	for in, want := range map[string]string{"範例對話 執行中": "範例對話", "範例對話 執行中 包含成品": "範例對話", "執行中 的對話 執行中": "執行中 的對話", "範例對話": "範例對話", "": ""} {
		if got := cutRowStatus(in, "執行中"); got != want {
			t.Errorf("列標題 %q = %q（要 %q）", in, got, want)
		}
	}
}

func TestScanSheets(t *testing.T) {
	if got := sheetsButtons([]string{"粗體", "停止", "允許一次"}); got != nil {
		t.Errorf("沒有 Claude 側欄（可能是 Gemini 的）不算：%q", got)
	}
	if got := sheetsButtons([]string{"粗體", "Chat History", "Stop", "Allow once"}); !reflect.DeepEqual(got, []string{"Stop", "Allow once"}) {
		t.Errorf("只留判斷用的：%q", got)
	}
}

// 一秒一步的假 App
type scanRig struct {
	t   *testing.T
	s   *scanner
	now int64
}

func newScanRig(t *testing.T) *scanRig {
	return &scanRig{t: t, s: newScanner(), now: 1_800_000_000_000}
}

func (r *scanRig) state(key string) string {
	it := r.s.items[key]
	switch {
	case it == nil:
		return "沒有"
	case it.Review:
		return "黃"
	case it.Gen:
		return "跑"
	case it.Failed:
		return "紅"
	case it.FinishedAt != 0:
		return "完"
	}
	return "待"
}
func (r *scanRig) want(what, key, want string) {
	r.t.Helper()
	if got := r.state(key); got != want {
		r.t.Errorf("%s：%s = %s（要 %s）", what, key, got, want)
	}
}

func TestScanUpdate(t *testing.T) {
	r := newScanRig(t)
	const k = "app:chatgpt"
	step := func(ms int64, view string, names ...string) {
		r.now += ms
		r.s.update(k, "chatgpt", false, names, r.now, view, false, false)
	}
	step(0, "甲", "傳送")
	r.want("一開始", k, "待")
	step(1000, "甲", "停止")
	r.want("停止鈕", k, "跑")
	since := r.s.items[k].GenSince
	step(1000, "甲", "傳送")
	step(1000, "甲", "停止")
	if r.want("短暫消失", k, "跑"); r.s.items[k].GenSince != since {
		t.Error("還是同一輪")
	}
	step(1000, "甲", "允許一次")
	r.want("等你允許", k, "黃")
	step(1000, "甲", "停止")
	step(1000, "甲")
	step(1500, "甲")
	r.want("剛好 1.5 秒還不算", k, "跑")
	step(1, "甲")
	r.want("完成", k, "完")
	fin := r.s.items[k].FinishedAt

	step(1000, "甲", "停止")
	step(1000, "乙", "傳送")
	step(2000, "乙", "傳送")
	if r.want("切到別的對話", k, "完"); r.s.items[k].FinishedAt != fin {
		t.Error("切走不算完成")
	}

	step(1000, "乙", "停止", "~再試一次")
	step(1000, "乙", "~再試一次")
	step(2000, "乙", "~再試一次")
	r.want("舊的「再試一次」不算出錯", k, "完")
	step(1000, "乙", "停止", "~再試一次")
	step(1000, "乙", "再試一次", "~再試一次")
	step(2000, "乙", "再試一次", "~再試一次")
	r.want("多一個 = 出錯", k, "紅")
	step(1000, "乙", "停止", "再試一次", "~再試一次")
	r.want("重試", k, "跑")
	step(1000, "乙", "再試一次", "~再試一次")
	step(2000, "乙", "再試一次", "~再試一次")
	r.want("重試成功", k, "完")

	// Gemini 沒有標題；出過一次錯之後，下一輪成功不能又算出錯
	g := func(ms int64, names ...string) {
		r.now += ms
		r.s.update("app:gemini", "gemini", false, names, r.now, "", false, false)
	}
	g(1000, "停止回覆")
	g(1000, "Try again")
	g(2000, "Try again")
	r.want("Gemini 出錯", "app:gemini", "紅")
	g(1000, "停止回覆", "Try again")
	g(1000, "Try again")
	g(2000, "Try again")
	r.want("Gemini 下一輪成功", "app:gemini", "完")

	// Claude 每則回答下面本來就有「重試」
	c := func(ms int64, names ...string) {
		r.now += ms
		r.s.update("app:claude", "claude", false, names, r.now, "甲", false, false)
	}
	c(1000, "停止")
	c(1000, "重試")
	c(2000, "重試")
	r.want("Claude 的重試不是出錯", "app:claude", "完")

	many := []string{"停止"}
	for i := 0; i < 50; i++ {
		many = append([]string{strings.Repeat("鈕", i+1)}, many...)
	}
	step(1000, "乙", many...)
	if b := r.s.items[k].Buttons; len(b) != 30 || b[0] != "停止" {
		t.Errorf("除錯清單 30 個、停止排最前面：%d 個，第一個 %q", len(b), b[0])
	}
	r.s.sweep(r.now)
	r.want("沒看到的移除", "app:claude", "沒有")
	r.want("看到的留著", k, "跑")
}

// Claude App 聊天：chat = 模式；view = 畫面上的對話；stop = 畫面上有停止鈕；rows = 「標題:狀態」
func (r *scanRig) claude(ms int64, mode, view string, stop bool, rows ...string) (busy, wait bool) {
	r.now += ms
	side := []sideRow{{typ: uiRadioButton, name: "Claude", sel: mode == "chat"}, {typ: uiRadioButton, name: "Code", sel: mode == "code"}}
	for _, x := range rows {
		title, st, _ := strings.Cut(x, ":")
		if title == "模式" {
			side[0].name = "Claude，" + st
			continue
		}
		side = append(side, sideRow{typ: uiStatusBar, name: st, title: title})
	}
	busy, wait = r.s.claudeSide(side, true, view, r.now, stop)
	r.s.sweep(r.now)
	return busy, wait
}

func TestScanClaudeBackground(t *testing.T) {
	const a, b = claudeBgKey + "甲", claudeBgKey + "乙"
	t.Run("背景跑完", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "甲", true, "甲:執行中")
		r.want("畫面上的不另外列", a, "沒有")
		r.claude(1000, "chat", "乙", false, "甲:執行中")
		r.want("切走後變背景", a, "跑")
		r.claude(1000, "chat", "乙", false, "甲:等待輸入")
		r.want("等你允許", a, "黃")
		r.claude(1000, "chat", "乙", false, "甲:執行中")
		r.want("允許了", a, "跑")
		r.claude(1000, "chat", "乙", false, "甲:未讀回應")
		r.claude(2000, "chat", "乙", false, "甲:未讀回應")
		r.want("回答完", a, "完")
		r.claude(1000, "chat", "甲", false)
		r.want("點開看", a, "完")
		r.claude(9000, "chat", "甲", false)
		r.want("還沒 10 秒", a, "完")
		r.claude(1001, "chat", "甲", false)
		r.want("看過就移除", a, "沒有")
	})
	t.Run("用工具時沒標執行中", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "甲", true)
		r.claude(1000, "chat", "乙", false)
		r.want("不知道：記著、不亮，但要照常送出", a, "待")
		r.claude(5000, "chat", "乙", false, "甲:執行中")
		r.want("又看到執行中", a, "跑")
		r.claude(1000, "chat", "乙", false)
		r.claude(2000, "chat", "乙", false)
		r.want("執行中不見了不算完成", a, "待")
		r.claude(5000, "chat", "乙", false, "甲:未讀回應")
		r.want("未讀回應才算", a, "完")
	})
	t.Run("切到 Code 模式", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "甲", true, "乙:執行中")
		r.claude(1000, "code", "", false)
		r.want("畫面上的轉成背景、不亮", a, "待")
		r.want("背景的也不亮", b, "待")
		r.claude(60000, "code", "", false)
		r.claude(1000, "chat", "丙", false)
		r.want("剛切回來，側邊欄還沒畫好", a, "待")
		r.claude(500, "chat", "丙", false, "甲:未讀回應", "乙:執行中")
		r.want("你不在的時候回答完了", a, "完")
		r.want("還在跑", b, "跑")
		r.claude(6*3600000, "code", "", false)
		r.claude(1000, "code", "", false)
		r.claude(6*3600000+1, "chat", "丙", false)
		r.claude(3001, "chat", "丙", false)
		r.want("記太久就不要了", b, "沒有")
	})
	t.Run("模式按鈕又會寫執行中", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "甲", true, "甲:執行中")
		r.claude(1000, "code", "", false, "模式:執行中")
		r.want("照舊相信它", a, "跑")
		r.claude(1000, "code", "", false, "模式:正在等待您的輸入")
		r.want("在等你", a, "黃")
		r.claude(1000, "code", "", false)
		r.claude(2000, "code", "", false)
		r.want("跑完", a, "完")
	})
	t.Run("還沒有標題就切走", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "丙", false, "丁:未讀回應")
		r.claude(4000, "chat", "New chat", true, "丁:未讀回應", "未命名:執行中")
		r.want("New chat = 未命名，不多算一個", claudeBgKey+"未命名", "沒有")
		r.claude(1000, "chat", "丙", false, "丁:未讀回應", "未命名:執行中")
		r.want("切走", claudeBgKey+"未命名", "跑")
		r.claude(1000, "chat", "丙", false, "丁:未讀回應")
		r.claude(2000, "chat", "丙", false, "丁:未讀回應")
		r.claude(1000, "chat", "丙", false, "丁:未讀回應", "甲:未讀回應")
		r.want("改名後的完成，key 沿用原本的", claudeBgKey+"未命名", "完")
		r.want("不會多一個", a, "沒有")
		r.want("本來就未讀的不算", claudeBgKey+"丁", "沒有")
	})
	t.Run("同名的對話", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "甲", false, "甲:執行中")
		r.want("畫面上沒有停止鈕 = 另一個同名的在跑", a, "跑")
		busy, _ := r.claude(1000, "chat", "甲", true, "甲:執行中")
		if r.want("有停止鈕 = 就是它", a, "沒有"); !busy {
			t.Error("側邊欄說畫面上這個在跑")
		}
		if _, wait := r.claude(1000, "chat", "甲", true, "甲:等待輸入"); !wait {
			t.Error("畫面上這個在等你允許")
		}
	})
	t.Run("App 關掉", func(t *testing.T) {
		r := newScanRig(t)
		r.claude(0, "chat", "乙", false, "甲:執行中")
		clear(r.s.bg)
		r.s.sweep(r.now + 1)
		r.want("都沒了", a, "沒有")
	})
}

// 標題只差大小寫 = 同一個對話
func TestScanTitleCase(t *testing.T) {
	r := newScanRig(t)
	up := func(ms int64, view string, names ...string) {
		r.now += ms
		r.s.update("app:chatgpt", "chatgpt", false, names, r.now, view, false, false)
	}
	up(0, "Demo Chat", "停止")
	up(1000, "demo chat", "傳送")
	up(2000, "demo chat", "傳送")
	r.want("畫面上的標題換了大小寫", "app:chatgpt", "完")
	if v := r.s.items["app:chatgpt"].View; v != "demo chat" {
		t.Errorf("回報的標題照畫面上的：%q", v)
	}
	r = newScanRig(t)
	r.claude(0, "chat", "乙", false, "Demo Chat:執行中")
	r.claude(1000, "chat", "乙", false, "demo chat:執行中")
	r.claude(1000, "chat", "乙", false, "demo chat:未讀回應")
	r.claude(2000, "chat", "乙", false, "demo chat:未讀回應")
	r.want("背景對話換了大小寫，key 不變", claudeBgKey+"Demo Chat", "完")
	if len(r.s.items) != 1 {
		t.Errorf("不會多一個：%d", len(r.s.items))
	}
}

func TestScanSpaces(t *testing.T) {
	for _, sp := range []string{" ", "\u00a0", "\u0085", "\v", "\u3000"} {
		if !busyRE.MatchString("Claude，" + sp + "執行中") {
			t.Errorf("空白 %q 要認得", sp)
		}
		if addrRE.MatchString("example" + sp + ".com") {
			t.Errorf("有空白 %q 的不是網址", sp)
		}
	}
	for class, want := range map[string]bool{"button-icon": true, "a button-icon b": true, "x-button-icon": true, "圖button-icon": false, "my_button-icon": false, "button-icons": false} {
		if got := iconRE.MatchString(class); got != want {
			t.Errorf("class %q = %v", class, got)
		}
	}
}

// 生成中標題暫時讀不到、畫面上本來就有「再試一次」：不是出錯
func TestScanRetryBaseline(t *testing.T) {
	r := newScanRig(t)
	up := func(ms int64, view string, names ...string) {
		r.now += ms
		r.s.update("app:gemini", "gemini", true, names, r.now, view, false, false)
	}
	up(0, "甲", "停止")
	up(1000, "", "停止", "再試一次")
	up(1000, "", "再試一次")
	up(2000, "", "再試一次")
	r.want("正常完成", "app:gemini", "完")
}
