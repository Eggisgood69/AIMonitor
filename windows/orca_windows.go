package main

// Orca（orca.go）的 Windows 端：定時執行 orca 指令

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

var orcaView = NewOrcaView()

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func orcaLoop() {
	for range time.Tick(time.Second) {
		lit, busy := false, false
		for _, l := range strings.Split(state.Lights(), " ") {
			if strings.HasPrefix(l, "cc:") || strings.HasPrefix(l, "cx:") {
				if strings.Contains(l, "=working") {
					busy = true
				} else {
					lit = true
				}
			}
		}
		cli := orcaView.Poll(lit, busy)
		if cli == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, cli, "worktree", "ps", "--json")
		cmd.Dir = appDir
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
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
