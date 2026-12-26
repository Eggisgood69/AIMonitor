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
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	orcaPollLit  = 3 * time.Second  // 有完成 / 錯誤 / 需審核亮著（切過去看了要快點熄）時多久問一次（一次約 0.5 秒）
	orcaPollBusy = 6 * time.Second  // 只有生成中的時候
	orcaPollIdle = 15 * time.Second // 都待命的時候
	orcaFresh    = 9 * time.Second  // 問到的結果多久內算數
	// Orca 裡的 Google CLI（Antigravity / Gemini CLI，見 orcaAgent）：電腦上有裝才問
	orcaPollGoogle  = 6 * time.Second  // 有在跑的，或 Orca 在前景
	orcaPollBack    = 15 * time.Second // Orca 在背景、沒有在跑的
	orcaGoogleFresh = 45 * time.Second // 這麼久沒問到新的：不知道狀態，不亮
	orcaAgentStale  = 30 * time.Minute // Orca 自己也是超過這麼久沒更新就不當成在跑
)

type orcaTree struct {
	path   string // 已經 orcaPath 過
	active bool
}

// Orca 裡的一個 Google CLI。Claude Code / Codex 有自己的來源（hooks、對話紀錄），Google 的 CLI 沒有，
// 但 Orca 自己掛了它們的 hooks，`worktree ps` 每個工作區的 agents 就有狀態，不用另外改使用者的設定。
// 欄位照 Orca 原始碼（stablyai/orca 的 runtime-worktree-contracts.ts）；Antigravity 2026-12-26 實機對過（Orca 1.4.318、agy 1.6.4）
type orcaAgent struct {
	pane, path, label string
	quota             string // 額度看哪一份（Item.quota）
	state             string // working / blocked / waiting / done
	since             int64  // 這個狀態從什麼時候開始（ms）
	ended             bool   // done 而且是正常做完（不是你中斷、不是不明原因結束）
	failed            bool
}

type orcaRun struct {
	orcaAgent
	gen, review                       bool
	genSince, reviewSince, finishedAt int64
	bad                               bool  // 上一輪是出錯結束
	usedAt                            int64 // 最近一次狀態改變的時間（第一次看到時就換成本機時鐘，之後不變）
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

	runs     map[string]*orcaRun // Google CLI，pane → 狀態
	runsAt   time.Time           // 上次問到的時間
	googleAt time.Time           // 上次為了 Google CLI 問的時間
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

// 沒有燈亮著時要不要也問一次：剛切過來馬上問，之後隔一陣子問一次（在 Orca 裡換工作區、上次問失敗）。
// 不問的話大家都待命時，主畫面會停在你剛才在別處看的那家（例如 ChatGPT 網頁）
// others = 別家的燈亮著（例如背景的 Gemini 網頁）：要在上次問到的過期（orcaFresh）之前再問，不然主畫面會跳過去又跳回來
func (o *OrcaView) IdleDue(others bool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	every := orcaPollIdle
	if others {
		every = orcaPollBusy
	}
	return o.cli != "" && o.now().Sub(o.asked) >= every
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
	o.asked, o.googleAt, o.busy = now, now, true
	return o.cli
}

// 要不要為了 Google CLI 問一次（電腦上有裝才呼叫）。Orca 在背景也要問，不然在背景做完不會亮。
// true 之後一定要呼叫 Apply 或 Gone
func (o *OrcaView) PollGoogle() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	every := orcaPollBack
	if o.cli != "" {
		every = orcaPollGoogle
	}
	for _, r := range o.runs {
		if r.gen {
			every = orcaPollGoogle
		}
	}
	now := o.now()
	if o.busy || now.Sub(o.googleAt) < every {
		return false
	}
	o.googleAt, o.busy = now, true
	return true
}

// Orca 沒在執行：它裡面的 CLI 也都關了。回傳有沒有拿掉東西
func (o *OrcaView) Gone() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.busy = false
	had := len(o.runs) > 0
	o.runs = nil
	return had
}

// 問到的結果。cli = 當時問的指令（問的時候你切走了就不用）。changed = 打開的工作區變了；health = 讀得到 / 讀不到變了（要記紀錄）
func (o *OrcaView) Apply(cli string, out []byte, err error) (changed, health bool, e error) {
	var trees []orcaTree
	var agents []orcaAgent
	noAnswer := err != nil
	if err == nil {
		trees, agents, err = orcaParse(out, o.now())
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.busy = false
	if err == nil {
		changed = o.runsLocked(agents)
	}
	health = (err != nil) != o.failed
	o.failed = err != nil
	if cli != o.cli {
		return changed, health, err
	}
	if noAnswer {
		// 指令這一次沒回答（逾時、Orca 正忙）：上一次的結果在 orcaFresh 內還算數，過了自然作廢。
		// 以前一次沒回答就當作沒在看，主燈會跳到另一家、下一次又跳回來
		if now := o.now(); now.Sub(o.at) <= orcaFresh {
			o.asked = now.Add(-2 * time.Second) // 趁還算數時早一點再問
		}
		return changed, health, err
	}
	was := orcaActive(o.trees)
	o.trees, o.at = trees, o.now()
	return changed || was != orcaActive(trees), health, err
}

// 更新 Google CLI 的狀態（呼叫時要持有 o.mu）。只有看到它從在跑變成做完才算完成；
// 第一次看到就已經做完的是舊的，兩次之間開始又做完的分不出來，都不亮（不猜）
func (o *OrcaView) runsLocked(agents []orcaAgent) (changed bool) {
	ms := o.now().UnixMilli()
	next := map[string]*orcaRun{}
	for _, a := range agents {
		r := o.runs[a.pane]
		first := r == nil
		if first {
			r = &orcaRun{}
			changed = true
		}
		// 狀態開始的時間；遠端主機的時鐘可能不同，超出範圍就用現在
		at := a.since
		if at > ms || at <= 0 {
			at = ms
		}
		if first && a.since <= 0 && a.state == "done" {
			// 早就做完、沒說什麼時候：不知道多久以前，不能當成剛用過
		} else if first || a.since != r.since || a.state != r.state {
			r.usedAt = at
		}
		wasGen, wasReview := r.gen, r.review
		r.orcaAgent = a
		r.review = a.state == "blocked" || a.state == "waiting"
		r.gen = r.review || a.state == "working"
		if r.gen && !wasGen {
			r.genSince, r.bad = at, false
		}
		if r.review && !wasReview {
			r.reviewSince = at
		}
		if wasGen && a.state == "done" && a.ended {
			if at <= r.genSince {
				at = ms
			}
			r.finishedAt, r.bad = at, a.failed
		}
		changed = changed || wasGen != r.gen || wasReview != r.review
		next[a.pane] = r
	}
	changed = changed || len(next) != len(o.runs)
	o.runs, o.runsAt = next, o.now()
	return changed
}

// Google CLI → 偵測項目（Key = "or:<pane 後 8 碼>"）
func (o *OrcaView) Items() []Item {
	o.mu.Lock()
	defer o.mu.Unlock()
	// 太久沒問到：不知道還在不在跑，不亮生成中 / 需審核。項目照樣送出（待命），
	// 不送的話 state.go 會忘掉它，恢復時把看過的錯誤當成新的又亮一次
	known := o.now().Sub(o.runsAt) <= orcaGoogleFresh
	var out []Item
	for _, r := range o.runs {
		label := r.label
		if r.path != "" {
			label += " · " + r.path[strings.LastIndexByte(r.path, '/')+1:]
		}
		it := Item{
			Key: "or:" + cxShort(r.pane), AI: "gemini", Focused: o.viewingLocked(r.path),
			Gen: known && r.gen, GenSince: r.genSince, Review: known && r.review, ReviewSince: r.reviewSince, FinishedAt: r.finishedAt,
			Failed: r.bad, Buttons: []string{label}, quota: r.quota, usedAt: r.usedAt,
		}
		if r.bad {
			it.Msg = "FAILED"
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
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
	return o.viewingLocked(cwd)
}

func (o *OrcaView) viewingLocked(cwd string) bool {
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

// Orca 裡 agentType → 顯示名稱。Google 2026-06 起個人帳號的 Gemini CLI 改成 Antigravity CLI（agy），兩個都算 Gemini 那盞燈
var orcaGoogle = map[string]string{"antigravity": "Antigravity", "gemini": "Gemini CLI"}

func orcaParse(b []byte, now time.Time) ([]orcaTree, []orcaAgent, error) {
	var d struct {
		OK     bool `json:"ok"`
		Result struct {
			Worktrees []struct {
				Path   string          `json:"path"`
				Active *bool           `json:"isActive"`
				Agents json.RawMessage `json:"agents"` // 另外解析：格式變了也不影響「正在看哪個工作區」
			} `json:"worktrees"`
		} `json:"result"`
	}
	if json.Unmarshal(b, &d) != nil {
		return nil, nil, errors.New("unexpected output") // 不寫出內容（裡面有對話）
	}
	if !d.OK {
		return nil, nil, errors.New("not ok")
	}
	var out []orcaTree
	var agents []orcaAgent
	for _, w := range d.Result.Worktrees {
		if w.Active == nil {
			return nil, nil, errors.New("no isActive field")
		}
		p := orcaPath(w.Path)
		if p != "" {
			out = append(out, orcaTree{p, *w.Active})
		}
		agents = append(agents, orcaAgents(w.Agents, p, now)...)
	}
	return out, agents, nil
}

// 一個工作區裡的 Google CLI。只取狀態與時間：prompt、訊息、工具內容不看
func orcaAgents(raw json.RawMessage, path string, now time.Time) []orcaAgent {
	var rows []struct {
		Pane        string  `json:"paneKey"`
		Type        string  `json:"agentType"`
		State       string  `json:"state"`
		Mode        string  `json:"workingMode"`
		Since       float64 `json:"stateStartedAt"`
		Updated     float64 `json:"updatedAt"`
		Interrupted bool    `json:"interrupted"`
		Unconfirmed bool    `json:"restoredUnconfirmed"` // Orca 重開後從存檔讀回來的，不知道還在不在跑
		Owned       bool    `json:"structuredHostOwned"` // Orca 自己還握著那個行程，久沒更新也還活著
		Main        *struct {
			Outcome string  `json:"outcome"`
			Since   float64 `json:"stateStartedAt"`
		} `json:"mainAgent"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &rows) != nil {
		return nil
	}
	var out []orcaAgent
	for _, r := range rows {
		label := orcaGoogle[r.Type]
		if label == "" || r.Pane == "" {
			continue
		}
		a := orcaAgent{pane: r.Pane, path: path, label: label, state: r.State, since: int64(r.Since)}
		if r.Type == "antigravity" {
			a.quota = quotaAgy // Gemini CLI 用的不是 agy 那份，照舊
		}
		if r.Mode == "monitoring" {
			a.state = "done" // 回答完了，只剩它開的背景指令（例如開發伺服器）還在跑：不是在生成
		}
		if a.state == "done" {
			outcome := ""
			if r.Main != nil {
				outcome = r.Main.Outcome
				if r.Main.Since > 0 {
					a.since = int64(r.Main.Since) // 主代理自己什麼時候做完（整列的時間會含背景指令）
				}
			}
			a.failed = outcome == "failure"
			a.ended = !r.Interrupted && (outcome == "" || outcome == "success" || a.failed)
		} else if r.Unconfirmed || !r.Owned && now.UnixMilli()-int64(r.Updated) > orcaAgentStale.Milliseconds() {
			a.state = "" // 不知道還在不在跑：不亮
		}
		out = append(out, a)
	}
	return out
}
