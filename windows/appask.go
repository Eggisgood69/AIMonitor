package main

// Claude App「下一步」方塊按右上角叉叉：Claude Code 不會送任何 hook，但 App 會把收掉的方塊記在自己的 localStorage
// （key `epitaxy.dismissedTurnReceipts`，內容有那次 wrap_up 的 tool_use_id）。等你回覆的黃燈亮著時看那裡，有了就熄。
// 這是 App 內部的格式、沒有公開文件：讀不到、格式變了就當作沒收掉，黃燈照舊亮到你回覆或標為已讀，不會誤熄。

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf16"
)

// Chromium localStorage 在 LevelDB 裡的 key：_<網站>\x00\x01<名稱>（\x01 = 名稱是 Latin-1）
const askDismissedKey = "_https://claude.ai\x00\x01epitaxy.dismissedTurnReceipts"

type AppAsks struct {
	mu   sync.Mutex
	dirs func() []string // 可能的 leveldb 資料夾
	ldb  *ldbReader
	note func(string) // 狀態變了記一行紀錄（只寫有沒有讀到，不寫內容）
	last string
}

func NewAppAsks(dirs func() []string, note func(string)) *AppAsks {
	return &AppAsks{dirs: dirs, ldb: newLDBReader(askDismissedKey), note: note}
}

// Claude App 的資料夾：新版在 %LOCALAPPDATA%\Claude-Data\<套件名稱>，舊版在 %APPDATA%\Claude，
// 從 MSIX 安裝的可能被 Windows 轉到 Packages 底下。都看，有的才讀
func claudeAppStorageDirs(local, roaming string) []string {
	var out []string
	add := func(base string, parts ...string) {
		if base == "" {
			return
		}
		m, _ := filepath.Glob(filepath.Join(append(append([]string{base}, parts...), "Local Storage", "leveldb")...))
		out = append(out, m...)
	}
	add(local, "Claude-Data", "*")
	add(local, "Claude")
	add(roaming, "Claude")
	add(local, "Packages", "Claude_*", "LocalCache", "Roaming", "Claude")
	add(local, "Packages", "Claude_*", "LocalCache", "Local", "Claude")
	return out
}

// localStorage 的值：第一個 byte 0 = UTF-16LE、1 = Latin-1
func localStorageText(b []byte) (string, bool) {
	if len(b) == 0 {
		return "", false
	}
	switch b, enc := b[1:], b[0]; {
	case enc == 1:
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r), true
	case enc == 0 && len(b)%2 == 0:
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return string(utf16.Decode(u)), true
	}
	return "", false
}

var askIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{8,}$`)

// 這些方塊（wrap_up 的 tool_use_id）裡，哪些已經被你按叉叉收掉了
func (a *AppAsks) Dismissed(ids []string) map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]bool{}
	stores, texts, bad := 0, 0, 0
	for _, dir := range a.dirs() {
		v, found, db, err := a.ldb.Get(dir)
		if db {
			stores++
		}
		if err != nil {
			bad++
		}
		if !found {
			continue
		}
		s, ok := localStorageText(v)
		if !ok {
			bad++
			continue
		}
		texts++
		for _, id := range ids {
			if askIDRE.MatchString(id) && strings.Contains(s, `"`+id+`"`) { // 只找 id，不管外面包成什麼樣子
				out[id] = true
			}
		}
	}
	if st := fmt.Sprintf("stores=%d receipts=%d unreadable=%d", stores, texts, bad); st != a.last {
		a.last = st
		if a.note != nil {
			a.note(st)
		}
	}
	return out
}
