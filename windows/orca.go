package main

// Orca（在同一個視窗裡跑很多個 Claude Code / Codex 的程式）：只看「Orca 在前景」分不出你正在看哪個對話，
// 別的工作區剛完成的綠燈會跟著一起熄。改問 Orca 自己的指令 `orca worktree ps --json`：每個工作區有資料夾 path 和 isActive（畫面上打開的那個），
// 對話的資料夾在打開的工作區裡 = 你正在看。只在 Orca 在前景、而且有 Claude Code / Codex 的燈亮著時才問，沒裝 Orca 的電腦完全不會跑。
// 問不到就當作沒在看（燈留著，長按螢幕標為已讀），不猜。
// 那個指令的輸出也有對話內容：只取 path / isActive，其他不看、不留、不寫進紀錄。
// 這個檔案不依賴 Windows，執行指令的部分在 orca_windows.go

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	orcaPollLit  = 3 * time.Second // 有完成 / 錯誤 / 需審核亮著（切過去看了要快點熄）時多久問一次（一次約 0.5 秒）
	orcaPollBusy = 6 * time.Second // 只有生成中的時候
	orcaFresh    = 9 * time.Second // 問到的結果多久內算數
)

type orcaTree struct {
	path   string // 已經 orcaPath 過
	active bool
}

type OrcaView struct {
	mu     sync.Mutex
	now    func() time.Time
	cli    string // orca 指令的位置；空的 = Orca 不在前景（或不是這個 Orca）
	trees  []orcaTree
	at     time.Time // trees 是什麼時候問到的
	asked  time.Time
	busy   bool // 正在問
	failed bool // 上次問失敗（只在變化時記紀錄）
}

func NewOrcaView() *OrcaView { return &OrcaView{now: time.Now} }

// 前景程式的位置 → orca 指令的位置。微軟的 MSI 編輯器也叫 Orca.exe，所以要真的有這個檔案才算（exists）
func orcaCLI(exe string, exists func(string) bool) string {
	if exe == "" {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), "resources", "bin", "orca.exe")
	if !exists(p) {
		return ""
	}
	return p
}

// 每次畫面偵測回報：cli 空的 = 你沒在看 Orca
func (o *OrcaView) SetForeground(cli string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if cli != o.cli {
		o.trees, o.asked = nil, time.Time{} // 剛切過來：之前問到的可能已經不是現在打開的那個，馬上再問
	}
	o.cli = cli
}

// 現在要不要問一次，要的話回傳指令位置（問完一定要呼叫 Apply）。lit = 有完成 / 需審核等著你看，busy = 有在生成的
func (o *OrcaView) Poll(lit, busy bool) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	every := orcaPollBusy
	if lit {
		every = orcaPollLit
	}
	now := o.now()
	if o.cli == "" || o.busy || !(lit || busy) || now.Sub(o.asked) < every {
		return ""
	}
	o.asked, o.busy = now, true
	return o.cli
}

// 問到的結果。cli = 當時問的指令（問的時候你切走了就不用）。changed = 打開的工作區變了；health = 讀得到 / 讀不到變了（要記紀錄）
func (o *OrcaView) Apply(cli string, out []byte, err error) (changed, health bool, e error) {
	var trees []orcaTree
	if err == nil {
		trees, err = orcaParse(out)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.busy = false
	health = (err != nil) != o.failed
	o.failed = err != nil
	if cli != o.cli {
		return false, health, err
	}
	was := orcaActive(o.trees)
	o.trees, o.at = trees, o.now()
	return was != orcaActive(trees), health, err
}

func orcaActive(trees []orcaTree) string {
	var a []string
	for _, t := range trees {
		if t.active {
			a = append(a, t.path)
		}
	}
	return strings.Join(a, "|")
}

// 你正在 Orca 裡看這個資料夾的對話嗎。工作區可能一個包著一個，算在最裡面那個
func (o *OrcaView) Viewing(cwd string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cli == "" || cwd == "" || o.now().Sub(o.at) > orcaFresh {
		return false
	}
	p := orcaPath(cwd)
	best, active := -1, false
	for _, t := range o.trees {
		if p != t.path && !strings.HasPrefix(p, t.path+"/") {
			continue
		}
		if len(t.path) > best {
			best, active = len(t.path), t.active
		} else if len(t.path) == best {
			active = active || t.active // 同一個資料夾可以有兩個工作區
		}
	}
	return active
}

func orcaPath(p string) string {
	return strings.ToLower(strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/"))
}

func orcaParse(b []byte) ([]orcaTree, error) {
	var d struct {
		OK     bool `json:"ok"`
		Result struct {
			Worktrees []struct {
				Path   string `json:"path"`
				Active *bool  `json:"isActive"`
			} `json:"worktrees"`
		} `json:"result"`
	}
	if json.Unmarshal(b, &d) != nil {
		return nil, errors.New("unexpected output") // 不寫出內容（裡面有對話）
	}
	if !d.OK {
		return nil, errors.New("not ok")
	}
	var out []orcaTree
	for _, w := range d.Result.Worktrees {
		if w.Active == nil {
			return nil, errors.New("no isActive field")
		}
		if p := orcaPath(w.Path); p != "" {
			out = append(out, orcaTree{p, *w.Active})
		}
	}
	return out, nil
}
