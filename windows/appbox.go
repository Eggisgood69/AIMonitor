package main

// Claude App 的 Code 對話做完後在不在等你回答（輸入框上方的「下一步」方塊）。
// 新版 App（20.5529，2026-12-26 起）自己判斷，不再叫 Claude 用 wrap_up 工具，hooks 看不出來；
// 結果寫在 App 的對話檔 %LOCALAPPDATA%\Claude-Data\claude_*\claude-code-sessions\<…>\<…>\local_*.json：
//
//	cliSessionId                 Claude Code 的 session_id
//	postTurnSummary.asks_user    true = 在等你（只有在等你時才有這一欄）
//	postTurnSummary.summarizes_uuid、lastAssistantUuid   一樣才是最後那則回答的判斷
//	lastTurnEdgeAt               最近一輪開始 / 結束的時間（ms）
//
// 同一個檔的 answerBox（方塊的文字和按鈕）不看：你送出下一則之後它還留著，要到那一輪做完才清掉。
// 檔案裡有對話內容，只解析上面這幾欄；路徑裡有帳號的 ID，不要寫進紀錄。

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	abMaxFile  = 32 << 20
	abDirEvery = time.Minute      // 多久重找一次資料夾（登入別的帳號才會多出來）
	abFullScan = 5 * time.Second  // 多久把所有檔案看一次；中間只看要查的對話和新出現的檔案
	abBadKeep  = 3 * time.Second  // 讀不出來（剛好寫到一半）時，上次的結果留多久
	abBadRetry = 30 * time.Second // 一直讀不出來時多久再試一次（檔案有變會馬上讀）
)

type abChat struct {
	mod      time.Time
	size     int64
	badAt    time.Time // 從什麼時候開始讀不出來（零 = 正常）
	triedAt  time.Time
	cli      string
	last     string // 最後那則回答的 ID
	asks     bool
	edge     int64
	archived bool
}

type AppBox struct {
	mu    sync.Mutex
	globs []string // 放對話檔的資料夾（可以有 *）
	dirs  []string
	dirAt time.Time
	allAt time.Time          // 上次看過所有檔案的時間
	chats map[string]*abChat // 檔案路徑 → 上次讀到的
	now   func() time.Time
}

func NewAppBox(globs ...string) *AppBox {
	return &AppBox{globs: globs, chats: map[string]*abChat{}, now: time.Now}
}

// 有對話剛做完：下次 Poll 重找資料夾、看過所有檔案
func (a *AppBox) Refresh() {
	a.mu.Lock()
	a.dirAt, a.allAt = time.Time{}, time.Time{}
	a.mu.Unlock()
}

// 只讀有變的檔案；ids = 要查的 session_id。讀不出來時上次的結果先留幾秒（App 寫檔的那一瞬間燈不要閃）
func (a *AppBox) Poll(ids []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if len(a.dirs) == 0 || now.Sub(a.dirAt) >= abDirEvery {
		a.dirs, a.dirAt = nil, now
		for _, g := range a.globs {
			m, _ := filepath.Glob(g)
			a.dirs = append(a.dirs, m...)
		}
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	all := now.Sub(a.allAt) >= abFullScan
	if all {
		a.allAt = now
	}
	found := map[string]bool{}
	for _, d := range a.dirs {
		list, err := os.ReadDir(d)
		if err != nil && !os.IsNotExist(err) {
			for p := range a.chats { // 暫時讀不到資料夾：不是檔案被刪了
				if filepath.Dir(p) == d {
					found[p] = true
				}
			}
			continue
		}
		for _, e := range list {
			n := e.Name()
			if e.IsDir() || !strings.HasPrefix(n, "local_") || !strings.HasSuffix(n, ".json") {
				continue
			}
			p := filepath.Join(d, n)
			found[p] = true
			c := a.chats[p]
			if c != nil && !all && !want[c.cli] && c.badAt.IsZero() {
				continue
			}
			st, err := os.Stat(p)
			if err != nil {
				continue
			}
			if c == nil {
				c = &abChat{}
				a.chats[p] = c
			}
			same := c.size == st.Size() && c.mod.Equal(st.ModTime())
			bad := !c.badAt.IsZero()
			if bad && now.Sub(c.badAt) >= abBadKeep {
				c.asks = false // 不是剛好寫到一半：格式變了或壞了，不能一直用舊的結果
			}
			if same && (!bad || now.Sub(c.badAt) >= abBadKeep && now.Sub(c.triedAt) < abBadRetry) {
				continue
			}
			c.mod, c.size, c.triedAt = st.ModTime(), st.Size(), now
			if st.Size() <= abMaxFile && c.read(p) {
				c.badAt = time.Time{}
				continue
			}
			if !bad {
				c.badAt = now
			}
		}
	}
	for p := range a.chats {
		if !found[p] {
			delete(a.chats, p)
		}
	}
}

func (c *abChat) read(p string) bool {
	f, err := openShared(p)
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, abMaxFile))
	if err != nil {
		return false
	}
	var j struct {
		CLI     string `json:"cliSessionId"`
		Last    string `json:"lastAssistantUuid"`
		Edge    int64  `json:"lastTurnEdgeAt"`
		Arch    bool   `json:"isArchived"`
		Summary *struct {
			Asks bool   `json:"asks_user"`
			For  string `json:"summarizes_uuid"`
		} `json:"postTurnSummary"`
	}
	if json.Unmarshal(b, &j) != nil {
		return false
	}
	c.cli, c.last, c.edge, c.archived = j.CLI, j.Last, j.Edge, j.Arch
	c.asks = j.Summary != nil && j.Summary.Asks && j.Summary.For != "" && j.Summary.For == j.Last
	return true
}

// App 說這個 Claude Code 對話在等你回答嗎。since = 這一輪開始的時間（ms），對話檔還停在更早的一輪就不算
func (a *AppBox) Asking(cliID string, since int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	var edge int64
	ask := false
	for _, c := range a.chats {
		if cliID == "" || c.cli != cliID || c.edge < since || c.edge < edge {
			continue
		}
		asks := c.asks && !c.archived
		if c.edge == edge {
			asks = asks && ask // 兩個檔一樣新、說法不同：不能確定，不亮
		}
		edge, ask = c.edge, asks
	}
	return ask
}

// 在等你的是哪一則回答（最新的那個對話檔；沒在等 = 空的）：按叉叉收掉方塊時用來比對（appask.go）
func (a *AppBox) AskUUID(cliID string) (uuid string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	edge := int64(-1)
	for _, c := range a.chats {
		if cliID != "" && c.cli == cliID && c.edge > edge {
			edge, uuid = c.edge, ""
			if c.asks && !c.archived {
				uuid = c.last
			}
		}
	}
	return uuid
}
