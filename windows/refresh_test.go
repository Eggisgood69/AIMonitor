package main

import (
	"testing"
	"time"
)

func TestRefresher(t *testing.T) {
	now := time.Date(2026, 12, 27, 22, 0, 0, 0, time.UTC)
	read := map[string]time.Time{"claude": now.Add(-time.Minute)} // 按之前讀到的不算
	at := func(k string) time.Time { return read[k] }
	var r refresher
	if v := r.view(now, at); v != (refreshView{}) {
		t.Fatal("還沒按過：", v)
	}
	if !r.begin(now, []string{"claude", "gemini"}) || r.begin(now, []string{"claude"}) {
		t.Fatal("第一次要開始，讀取中再按不重來")
	}
	read["claude"] = now.Add(time.Second)
	now = now.Add(2 * time.Second)
	if v := r.view(now, at); !v.Running {
		t.Fatal("Gemini 還沒讀到：", v)
	}
	read["gemini"] = now
	if v := r.view(now, at); v != (refreshView{OK: true}) {
		t.Fatal("都讀到了：", v)
	}
	if r.begin(now.Add(time.Second), []string{"claude"}) {
		t.Fatal("剛讀完不用再讀")
	}
	now = now.Add(refreshOKFor)
	if v := r.view(now, at); v != (refreshView{}) {
		t.Fatal("提示要自己消失：", v)
	}

	// 有一家一直讀不到
	if !r.begin(now, []string{"claude", "chatgpt", quotaAgy}) {
		t.Fatal("過一會兒可以再按")
	}
	read["claude"] = now
	now = now.Add(refreshTimeout)
	if v := r.view(now, at); v != (refreshView{Err: "ChatGPT、Antigravity 沒讀到"}) {
		t.Fatal(v)
	}
	if !r.begin(now, []string{"chatgpt"}) {
		t.Fatal("沒讀到可以馬上再按")
	}
	read["chatgpt"] = now
	if v := r.view(now, at); !v.OK {
		t.Fatal("上次的失敗要清掉：", v)
	}
	now = now.Add(time.Minute)
	if !r.begin(now, nil) || r.view(now, at) != (refreshView{}) {
		t.Fatal("每家都沒登入：不能寫已更新")
	}
}

// 每一份額度都要有名字，不然「沒讀到」前面是空的
func TestQuotaNames(t *testing.T) {
	for _, k := range []string{"claude", "chatgpt", "gemini", quotaAgy} {
		if quotaNames[k] == "" {
			t.Error(k)
		}
	}
}
