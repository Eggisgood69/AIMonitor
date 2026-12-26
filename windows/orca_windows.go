package main

// Orca（orca.go）的 Windows 端：定時執行 orca 指令

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var orcaView = NewOrcaView()

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// 有沒有裝 Google 的 CLI（Antigravity CLI / Gemini CLI 的設定都在 ~/.gemini）。沒有的話完全不用為了它問 Orca
func googleCLIInstalled() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	for _, p := range []string{"antigravity-cli", "settings.json"} {
		if _, err := os.Stat(filepath.Join(home, ".gemini", p)); err == nil {
			return true
		}
	}
	return false
}

// 執行中的 Orca（前景、背景都算）的 orca 指令位置；沒在執行 = 空的
func orcaRunningCLI() string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "orca.exe") {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		n := uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
		windows.CloseHandle(h)
		if err != nil {
			continue
		}
		// orca 指令自己也叫 orca.exe（resources\bin 底下），它旁邊沒有那個檔，不會被當成主程式
		if cli := orcaCLI(windows.UTF16ToString(buf[:n]), fileExists); cli != "" {
			return cli
		}
	}
	return ""
}

func orcaLoop() {
	google, checked := false, time.Time{}
	for range time.Tick(time.Second) {
		lit, busy := false, false
		lights := state.Lights()
		for _, l := range strings.Split(lights, " ") {
			if strings.HasPrefix(l, "cc:") || strings.HasPrefix(l, "cx:") || strings.HasPrefix(l, "or:") {
				if strings.Contains(l, "=working") {
					busy = true
				} else {
					lit = true
				}
			}
		}
		if !lit && !busy && orcaView.IdleDue(lights != "") {
			lit = state.HasCLI() // 大家都待命：偶爾問一次
		}
		cli := orcaView.Poll(lit, busy)
		if cli == "" {
			if time.Since(checked) > time.Minute {
				google, checked = googleCLIInstalled(), time.Now()
			}
			if !google || !orcaView.PollGoogle() {
				continue
			}
			if cli = orcaRunningCLI(); cli == "" {
				if orcaView.Gone() {
					rescan()
				}
				continue
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, cli, "worktree", "ps", "--json")
		cmd.Dir = appDir
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
		cmd.WaitDelay = time.Second                                                         // 逾時後它開的子行程還握著輸出的話，不要一直等
		out, err := cmd.Output()
		cancel()
		changed, health, err := orcaView.Apply(cli, out, err)
		if health {
			if err != nil {
				logf("orca: cannot read active workspace: %v", err)
			} else {
				logf("orca: reading active workspace again")
			}
		}
		if changed {
			rescan()
		}
	}
}
