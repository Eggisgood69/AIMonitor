package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestScanWinsHandover(t *testing.T) {
	m := map[string][]windows.HWND{"claude": {11, 22}, "chatgpt": {33}, "gemini": nil}
	s := formatWins(m)
	if s != "wchatgpt=33;claude=11,22" {
		t.Error(s)
	}
	delete(m, "gemini")
	if got := parseWins(s); !reflect.DeepEqual(got, m) {
		t.Error(got)
	}
	for _, bad := range []string{"", "w", "w;", "wclaude=", "wclaude=x,0"} {
		if got := parseWins(bad); len(got) != 0 {
			t.Errorf("%q → %v", bad, got)
		}
	}
}

func TestProcPrivateMB(t *testing.T) {
	if mb := procPrivateMB(os.Getpid()); mb < 1 || mb > 4000 {
		t.Errorf("自己用了 %.1f MB", mb)
	}
	if mb := procPrivateMB(0); mb != 0 {
		t.Errorf("讀不到要是 0：%.1f", mb)
	}
}

// 主程式被強制結束時，偵測程式要跟著關（不然會占住 exe，更新換不掉檔案）
func TestKillWithParent(t *testing.T) {
	c := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := c.Start(); err != nil {
		t.Skip(err)
	}
	if err := killWithParent(c.Process.Pid); err != nil || scanJob == 0 {
		c.Process.Kill()
		t.Fatal("沒有建立：", err)
	}
	windows.CloseHandle(scanJob) // 主程式結束時 Windows 會關掉它
	scanJob = 0
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		c.Process.Kill()
		t.Error("沒有跟著結束")
	}
}

// 更新換檔：成功就換掉；檔案被占住換不了，原本那份要還在
func TestCopyFileKeepsOld(t *testing.T) {
	defer func(n int) { copyRetries = n }(copyRetries)
	copyRetries = 1
	d := t.TempDir()
	src, dst := filepath.Join(d, "new.exe"), filepath.Join(d, "app.exe")
	os.WriteFile(src, []byte("new"), 0o644)
	read := func() string { b, _ := os.ReadFile(dst); return string(b) }
	if err := copyFile(src, dst); err != nil || read() != "new" {
		t.Fatal("第一次安裝：", err)
	}
	os.WriteFile(dst, []byte("old"), 0o644)
	name, _ := windows.UTF16PtrFromString(dst)
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFile(src, dst); err == nil || read() != "old" {
		t.Errorf("被占住：err=%v 內容 %q（要留著舊的）", err, read())
	}
	windows.CloseHandle(h)
	if _, err := os.Stat(dst + ".new"); err == nil {
		t.Error("暫存檔要清掉")
	}
	if err := copyFile(src, dst); err != nil || read() != "new" {
		t.Error("放開後換得掉：", err)
	}
}

// 用完要全部放掉：合併條件、讀屬性都不能多留參考
func TestUIAReleases(t *testing.T) {
	done := make(chan string, 1)
	go func() {
		runtime.LockOSThread()
		u, err := newUIA()
		if err != nil {
			done <- "" // 沒有桌面的環境
			return
		}
		refs := func(o *comObj) uintptr {
			syscall.SyscallN(o.vt[1], uintptr(unsafe.Pointer(o)))
			n, _, _ := syscall.SyscallN(o.vt[vtRelease], uintptr(unsafe.Pointer(o)))
			return n
		}
		for name, o := range map[string]*comObj{"claude": u.claude, "side": u.side, "gpt": u.gpt, "btn": u.btn} {
			if n := refs(o); n != 1 {
				done <- fmt.Sprintf("%s 有 %d 個參考", name, n)
				return
			}
		}
		done <- ""
	}()
	if msg := <-done; msg != "" {
		t.Error(msg)
	}
}
