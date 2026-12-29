package main

import (
	"testing"
	"time"
)

func TestMonMemRestart(t *testing.T) {
	for _, c := range []struct {
		mb          float64
		quiet, want bool
	}{{0, true, false}, {monMemSoft - 1, true, false}, {monMemSoft, true, true}, {monMemSoft, false, false}, {monMemHard - 1, false, false}, {monMemHard, false, true}} {
		if got := monMemRestart(c.mb, c.quiet); got != c.want {
			t.Errorf("%v MB quiet=%v：%v", c.mb, c.quiet, got)
		}
	}
}

func TestMonitorQuiet(t *testing.T) {
	now := time.Now()
	s := NewState()
	s.now = func() time.Time { return now }
	at := now.UnixMilli()
	check := func(what string, want bool, list ...Item) {
		t.Helper()
		s.ApplyScan(list)
		if got := s.MonitorQuiet(); got != want {
			t.Errorf("%s：%v", what, got)
		}
	}
	idle := Item{Key: "app:chatgpt", AI: "chatgpt"}
	check("什麼都沒有", true)
	check("待命", true, idle)
	check("Claude Code 在跑不影響（不是畫面偵測的）", true, idle, Item{Key: "cc:1", AI: "claude", Gen: true, GenSince: at})
	check("生成中", false, Item{Key: "app:chatgpt", AI: "chatgpt", Gen: true, GenSince: at})
	check("背景完成、還沒看", false, Item{Key: "app:chatgpt", AI: "chatgpt", FinishedAt: at})
	now = now.Add(time.Hour)
	check("放很久還是沒看", false, Item{Key: "app:chatgpt", AI: "chatgpt", FinishedAt: at})
	check("切回去看，還亮著 8 秒", false, Item{Key: "app:chatgpt", AI: "chatgpt", FinishedAt: at, Focused: true})
	now = now.Add(time.Minute)
	check("看過了", true, Item{Key: "app:chatgpt", AI: "chatgpt", FinishedAt: at})
	check("在等你允許", false, Item{Key: "web:claude:sheets", AI: "claude", Review: true, ReviewSince: at})
	check("記著的背景對話（不亮）", false, Item{Key: "app:claude:bg:範例對話", AI: "claude"})
	check("都沒事了", true, idle)
}

func TestMonRestartWait(t *testing.T) {
	var w time.Duration
	for i, want := range []time.Duration{3, 6, 12, 24, 48, 60, 60} {
		if w = monRestartWait(w, time.Second); w != want*time.Second {
			t.Errorf("第 %d 次等 %v（要 %d 秒）", i+1, w, want)
		}
	}
	if w = monRestartWait(w, time.Hour); w != 3*time.Second {
		t.Errorf("跑很久才結束：%v", w)
	}
}
