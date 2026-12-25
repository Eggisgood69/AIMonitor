package main

import "testing"

// 燒錄中不能更新、也不能結束程式；寫完就可以
func TestNoUpdateOrQuitWhileFlashing(t *testing.T) {
	g := &workGate{}
	if !g.begin(workFirmware) {
		t.Fatal("沒事在做，應該可以開始燒錄")
	}
	if g.begin(workApp) || g.begin(workFirmware) || g.tryQuit() {
		t.Fatal("燒錄中不能更新程式、再開一次燒錄或結束")
	}
	g.end(workApp) // 別件事的收尾不能解除燒錄的鎖
	if !g.is(workFirmware) || g.tryQuit() {
		t.Fatal("燒錄的鎖被別人解除了")
	}
	g.end(workFirmware)
	if !g.tryQuit() {
		t.Fatal("燒錄完應該可以結束")
	}
	if g.begin(workFirmware) {
		t.Fatal("正在結束，不能再開始燒錄")
	}
}

// 程式更新中不能開始燒錄（新版會結束這個程式），但要能讓新版結束它；更新失敗後恢復
func TestNoFlashWhileAppUpdating(t *testing.T) {
	g := &workGate{}
	if !g.begin(workApp) || g.begin(workFirmware) {
		t.Fatal("程式更新中不能開始燒錄")
	}
	g.end(workApp)
	if !g.begin(workFirmware) {
		t.Fatal("程式更新失敗後應該可以燒錄")
	}
	g.end(workFirmware)
	if !g.begin(workApp) || !g.tryQuit() {
		t.Fatal("程式更新中要能結束舊版")
	}
}

// 第一塊更新完的 3 秒收尾，不能清掉已經開始更新的下一塊（或同一塊）的保留
func TestPortHoldsOverlap(t *testing.T) {
	h := &portHolds{}
	h.hold("COM5")
	h.hold("COM8")
	h.release("COM5")
	if h.held("COM5") || !h.held("COM8") || !h.any() {
		t.Fatal("第一塊收尾影響到第二塊")
	}
	h.hold("COM8")
	h.release("COM8")
	if !h.held("COM8") {
		t.Fatal("同一塊再更新一次，保留被上一次的收尾清掉")
	}
	h.release("COM8")
	if h.held("COM8") || h.any() {
		t.Fatal("沒有放掉")
	}
}
