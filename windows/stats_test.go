package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestStatsFromScans(t *testing.T) {
	s, now := newTestState()
	step := func(it Item) { *now = now.Add(time.Second); s.ApplyScan([]Item{it}) }
	step(Item{Key: "app:claude", AI: "claude"})
	for i := 0; i < 10; i++ { // 生成 10 秒
		step(Item{Key: "app:claude", AI: "claude", Gen: true})
	}
	for i := 0; i < 5; i++ { // 等你按允許 5 秒（不算）
		step(Item{Key: "app:claude", AI: "claude", Gen: true, Review: true})
	}
	for i := 0; i < 3; i++ {
		step(Item{Key: "app:claude", AI: "claude", Gen: true})
	}
	done := Item{Key: "app:claude", AI: "claude", FinishedAt: ms(*now)}
	step(done)
	if fin := s.TakeFinished(); len(fin) != 0 {
		t.Fatalf("Claude App finish waits %v for a matching Claude Code: %+v", ccSeenWindow, fin)
	}
	for i := 0; i < 5; i++ {
		step(done)
	}
	fin := s.TakeFinished()
	if len(fin) != 1 || fin[0].AI != "claude" || fin[0].Dur != 13*time.Second {
		t.Fatalf("finish: %+v", fin)
	}
	// Claude App 裡的 Claude Code 對話：畫面偵測 + hooks 同時完成 → 只算一次（Claude Code 那次）
	step(Item{Key: "app:claude", AI: "claude", Gen: true})
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Gen: true}, {Key: "cc:aaaa1111", AI: "claude", Gen: true}})
	*now = now.Add(time.Second)
	cc := Item{Key: "cc:aaaa1111", AI: "claude", FinishedAt: ms(*now)}
	s.ApplyScan([]Item{{Key: "app:claude", AI: "claude", Gen: true}, cc})
	*now = now.Add(2 * time.Second)
	app := Item{Key: "app:claude", AI: "claude", FinishedAt: ms(*now)}
	for i := 0; i < 6; i++ {
		s.ApplyScan([]Item{app, cc})
		*now = now.Add(time.Second)
	}
	if fin := s.TakeFinished(); len(fin) != 1 {
		t.Fatalf("same conversation counted twice: %+v", fin)
	}

	path := filepath.Join(t.TempDir(), "stats.json")
	st := NewStats(path)
	day := time.Date(2026, 10, 17, 23, 0, 0, 0, time.Local)
	st.now = func() time.Time { return day }
	st.Add("claude", 13*time.Second)
	st.Add("claude", 60*time.Second)
	st.Add("gemini", 90*time.Second)
	td := st.Today()
	if len(td) != 2 || td[0][0] != "gemini" || td[1][1] != 2 || td[1][2] != int64(73) {
		t.Fatalf("today: %v", td)
	}
	// 重新載入
	st2 := NewStats(path)
	st2.now = st.now
	if len(st2.Today()) != 2 {
		t.Fatalf("reload: %v", st2.Today())
	}
	// 隔天歸零，舊資料保留 7 天
	day = day.Add(2 * time.Hour)
	st2.now = func() time.Time { return day }
	if len(st2.Today()) != 0 {
		t.Fatalf("new day: %v", st2.Today())
	}
	for i := 0; i < 9; i++ {
		day = day.AddDate(0, 0, 1)
		st2.Add("chatgpt", time.Second)
	}
	if len(st2.Days) != 7 {
		t.Fatalf("keep 7: %d", len(st2.Days))
	}
	if w := st2.Week(); len(w) != 7 || w[6]["count"] == nil {
		t.Fatalf("week: %v", w)
	}
}

// Week() 回傳的是快照：之後的 Add 不能改到它（設定視窗解鎖後才編 JSON，共用 map 會並行讀寫當掉）
func TestStatsWeekIsSnapshot(t *testing.T) {
	st := NewStats("")
	st.Add("claude", time.Second)
	old := st.Week()
	st.Add("claude", time.Second)
	if c := old[6]["count"].(map[string]int)["claude"]; c != 1 {
		t.Fatalf("舊快照被改了：%d", c)
	}
	if c := st.Week()[6]["count"].(map[string]int)["claude"]; c != 2 {
		t.Fatalf("新快照應該是 2：%d", c)
	}
	// 並行：一邊完成、一邊編 JSON（用 go test -race 才看得出來）
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			st.Add("chatgpt", time.Second)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			json.Marshal(st.Week())
		}
	}()
	wg.Wait()
}

// 寫到一半的暫存檔不影響原本的統計；存完不留暫存檔
func TestStatsAtomicSave(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.json")
	st := NewStats(p)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); st.Add("claude", time.Second) }()
	}
	wg.Wait()
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("留下暫存檔")
	}
	os.WriteFile(p+".tmp", []byte("{"), 0o644)
	if d := NewStats(p).Today(); len(d) != 1 || d[0][1].(int) != 20 {
		t.Fatal(d)
	}
}

// 沒做完就停了、之後又開始：Claude Code / Codex / Orca 的來源有明確的開始事件，是新的一輪，秒數重算；
// 畫面偵測（Claude App 的聊天、背景聊天）中間斷一下多半是同一輪（側邊欄的「執行中」暫時不見、切去別的對話再回來），秒數要接著算
func TestStatsAfterPause(t *testing.T) {
	for key, want := range map[string]time.Duration{
		"cc:a": 3 * time.Second, "cx:a": 3 * time.Second, "or:a": 3 * time.Second,
		"app:claude:bg:x": 8 * time.Second, "app:claude": 8 * time.Second, "ext:claude:1": 8 * time.Second,
	} {
		s, now := newTestState()
		step := func(n int, it Item) {
			it.Key, it.AI = key, "claude"
			for i := 0; i < n; i++ {
				*now = now.Add(time.Second)
				s.ApplyScan([]Item{it})
			}
		}
		step(1, Item{})
		step(5, Item{Gen: true, GenSince: ms(*now)})
		step(4, Item{})
		step(3, Item{Gen: true, GenSince: ms(*now)})
		step(6, Item{FinishedAt: ms(*now)})
		if d := s.TakeFinished(); len(d) != 1 || d[0].Dur != want {
			t.Errorf("%s：%+v，應該是 %v", key, d, want)
		}
	}
}

// Codex 停掉馬上重送，兩件事在同一次讀到（中間沒看到停）：秒數只算新的一輪。
// 同時讀到「做完 + 又開始」時，做完的那一輪秒數要留著
func TestStatsCodexRestartInOneScan(t *testing.T) {
	s, now := newTestState()
	step := func(n int, it Item) {
		it.Key, it.AI = "cx:a", "chatgpt"
		for i := 0; i < n; i++ {
			*now = now.Add(time.Second)
			s.ApplyScan([]Item{it})
		}
	}
	step(1, Item{})
	step(6, Item{Gen: true, GenSince: ms(*now)})
	b := ms(*now)
	step(4, Item{Gen: true, GenSince: b})
	fin := ms(*now)
	c := fin + 500
	step(3, Item{Gen: true, GenSince: c, FinishedAt: fin})
	step(1, Item{GenSince: c, FinishedAt: ms(*now)})
	d := s.TakeFinished()
	if len(d) != 2 || d[0].Dur != 4*time.Second || d[1].Dur != 3*time.Second {
		t.Fatal(d)
	}
}
