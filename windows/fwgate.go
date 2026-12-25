package main

// 韌體更新期間的互斥（可跨平台測試）：
//   workGate  燒錄中不能更新或結束程式（螢幕會停在寫到一半），程式更新中也不開始燒錄（新版會把這個程式結束掉）
//   portHolds 更新中、剛更新完還在重開機的埠，一般連線先不要碰

import "sync"

const (
	workFirmware = "firmware"
	workApp      = "app"
)

type workGate struct {
	mu       sync.Mutex
	running  string // 正在做的事（workFirmware / workApp），空白 = 沒有
	quitting bool   // 要結束了：不再開始任何更新
}

// 開始一件事；有別的在做、或程式要結束了就回傳 false
func (g *workGate) begin(what string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running != "" || g.quitting {
		return false
	}
	g.running = what
	return true
}

func (g *workGate) end(what string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running == what {
		g.running = ""
	}
}

func (g *workGate) is(what string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.running == what
}

// 要結束程式：燒錄中回傳 false；可以結束就記下來，之後不會再開始燒錄
func (g *workGate) tryQuit() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running == workFirmware {
		return false
	}
	g.quitting = true
	return true
}

// 保留中的埠，用計數：更新完還要留 3 秒等螢幕重開，這時可能已經開始更新下一塊（或同一塊）。
// 以前只記一個埠，前一塊的收尾會把下一塊的保留清掉，一般連線就去搶正在燒錄的埠
type portHolds struct {
	mu sync.Mutex
	n  map[string]int
}

func (h *portHolds) hold(port string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n == nil {
		h.n = map[string]int{}
	}
	h.n[port]++
}

func (h *portHolds) release(port string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n[port]--; h.n[port] <= 0 {
		delete(h.n, port)
	}
}

func (h *portHolds) held(port string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n[port] > 0
}

func (h *portHolds) any() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.n) > 0
}
