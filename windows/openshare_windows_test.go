package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// 我們開著讀的時候，對方照樣可以寫入、改名、刪除
func TestOpenShared(t *testing.T) {
	p := filepath.Join(t.TempDir(), "demo.json")
	if _, err := openShared(p); !os.IsNotExist(err) {
		t.Fatal("檔案不存在要認得出來：", err)
	}
	if err := os.WriteFile(p, []byte("demo"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openShared(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.WriteFile(p, []byte("demo2"), 0o644); err != nil {
		t.Error("寫入：", err)
	}
	if err := os.Rename(p, p+".old"); err != nil {
		t.Error("改名：", err)
	}
	if err := os.Remove(p + ".old"); err != nil {
		t.Error("刪除：", err)
	}
	if b, err := io.ReadAll(f); err != nil || string(b) != "demo2" {
		t.Errorf("已經開著的照樣讀得完：%q %v", b, err)
	}
}
