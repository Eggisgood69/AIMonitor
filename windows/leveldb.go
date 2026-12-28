package main

// 只讀的 LevelDB 讀取器：從正在使用中的資料庫找「某一個 key 最新的值」（appask.go 讀 Claude App 的 localStorage 用）。
// 不能用一般的 LevelDB 套件：它們開資料庫時要拿鎖、會改檔案，而 App 正開著它。這裡只開檔來讀，不建立、不修改任何東西。
// 格式：https://github.com/google/leveldb/blob/main/doc/log_format.md 、 table_format.md

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var errLDB = errors.New("leveldb: bad format")

const (
	ldbLogBlock = 32 << 10
	ldbMagic    = 0xdb4775248b80fb57
	ldbMaxFile  = 64 << 20 // 正常的檔案只有幾 MB，超過的不讀
)

var ldbCRC = crc32.MakeTable(crc32.Castagnoli)

// 一個檔案裡這個 key 最新的一筆
type ldbHit struct {
	found, deleted bool
	seq            uint64
	val            []byte
}

func (h *ldbHit) add(o ldbHit) {
	if o.found && (!h.found || o.seq >= h.seq) {
		*h = o
	}
}

// 讀過的檔案：大小、時間沒變就不重讀
type ldbFile struct {
	size int64
	mod  time.Time
	hit  ldbHit
}

type ldbReader struct {
	key   []byte
	files map[string]ldbFile
}

func newLDBReader(key string) *ldbReader {
	return &ldbReader{key: []byte(key), files: map[string]ldbFile{}}
}

// 資料夾裡這個 key 最新的值。db = 真的是 LevelDB 資料夾；err = 有檔案讀不懂（其他檔案照樣算）
func (r *ldbReader) Get(dir string) (val []byte, found, db bool, err error) {
	ents, e := os.ReadDir(dir)
	if e != nil {
		return nil, false, false, nil
	}
	var best ldbHit
	seen := map[string]bool{}
	for _, ent := range ents {
		ext := strings.ToLower(filepath.Ext(ent.Name()))
		if ext != ".log" && ext != ".ldb" && ext != ".sst" {
			continue
		}
		db = true
		p := filepath.Join(dir, ent.Name())
		hit, e := r.file(p, ext == ".log")
		if os.IsNotExist(e) {
			continue // 剛好被 App 整理掉了
		}
		if e != nil {
			err = e
			continue
		}
		seen[p] = true
		best.add(hit)
	}
	for p := range r.files {
		if filepath.Dir(p) == filepath.Clean(dir) && !seen[p] {
			delete(r.files, p)
		}
	}
	return best.val, best.found && !best.deleted, db, err
}

func (r *ldbReader) file(p string, isLog bool) (ldbHit, error) {
	f, err := openShared(p)
	if err != nil {
		return ldbHit{}, err
	}
	defer f.Close()
	st, err := f.Stat() // 用開著的檔案問大小：Windows 資料夾列表裡的大小，對正在寫的檔案不會馬上更新
	if err != nil {
		return ldbHit{}, err
	}
	if c, ok := r.files[p]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.hit, nil
	}
	if st.Size() > ldbMaxFile {
		return ldbHit{}, errLDB
	}
	var hit ldbHit
	if isLog {
		b, e := io.ReadAll(io.LimitReader(f, st.Size()))
		if e != nil {
			return ldbHit{}, e
		}
		hit = ldbLogFind(b, r.key)
	} else if hit, err = ldbTableFind(f, st.Size(), r.key); err != nil {
		return ldbHit{}, err
	}
	r.files[p] = ldbFile{st.Size(), st.ModTime(), hit}
	return hit, nil
}

// ---------- 寫入紀錄（.log）：剛寫的資料都在這裡，沒有壓縮 ----------

func ldbLogFind(b, key []byte) (best ldbHit) {
	var rec []byte
	in := false
	for len(b) > 0 {
		blk := b[:min(len(b), ldbLogBlock)]
		b = b[len(blk):]
		for len(blk) >= 7 {
			n, typ := int(binary.LittleEndian.Uint16(blk[4:])), blk[6]
			if typ == 0 && n == 0 || 7+n > len(blk) {
				break // 補零，或最後一筆還沒寫完
			}
			sum := binary.LittleEndian.Uint32(blk) - 0xa282ead8
			if crc32.Checksum(blk[6:7+n], ldbCRC) != sum>>17|sum<<15 {
				in = false
				break
			}
			data := blk[7 : 7+n]
			blk = blk[7+n:]
			switch typ {
			case 1: // 完整一筆
				in = false
				best.add(ldbBatchFind(data, key))
			case 2: // 開頭
				rec, in = append([]byte(nil), data...), true
			case 3, 4: // 中間、結尾
				if !in {
					continue
				}
				rec = append(rec, data...)
				if typ == 4 {
					in = false
					best.add(ldbBatchFind(rec, key))
				}
			}
		}
	}
	return best
}

func ldbBatchFind(b, key []byte) (best ldbHit) {
	if len(b) < 12 {
		return
	}
	seq := binary.LittleEndian.Uint64(b)
	for b = b[12:]; len(b) > 0; seq++ {
		put := b[0] == 1
		if b[0] > 1 {
			return
		}
		k, rest, ok := ldbSlice(b[1:])
		if !ok {
			return
		}
		var v []byte
		if put {
			if v, rest, ok = ldbSlice(rest); !ok {
				return
			}
		}
		b = rest
		if bytes.Equal(k, key) {
			best.add(ldbHit{true, !put, seq, append([]byte(nil), v...)})
		}
	}
	return
}

func ldbSlice(b []byte) (s, rest []byte, ok bool) {
	n, w := binary.Uvarint(b)
	if w <= 0 || n > uint64(len(b)-w) {
		return nil, nil, false
	}
	return b[w : w+int(n)], b[w+int(n):], true
}

// ---------- 資料表（.ldb）：key 照順序排，同一個 key 新的在前 ----------

func ldbTableFind(f io.ReaderAt, size int64, key []byte) (ldbHit, error) {
	var foot [48]byte
	if size < 48 {
		return ldbHit{}, errLDB
	}
	if _, err := f.ReadAt(foot[:], size-48); err != nil {
		return ldbHit{}, err
	}
	if binary.LittleEndian.Uint64(foot[40:]) != ldbMagic {
		return ldbHit{}, errLDB
	}
	_, rest, ok := ldbHandle(foot[:40]) // metaindex 用不到
	if !ok {
		return ldbHit{}, errLDB
	}
	h, _, ok := ldbHandle(rest)
	if !ok {
		return ldbHit{}, errLDB
	}
	index, err := ldbBlock(f, size, h)
	if err != nil {
		return ldbHit{}, err
	}
	var hit ldbHit
	var inner error
	err = ldbEach(index, func(k, v []byte) bool {
		if bytes.Compare(k[:len(k)-8], key) < 0 {
			return true // 這一塊最大的 key 還比要找的小
		}
		h, _, ok := ldbHandle(v)
		if !ok {
			inner = errLDB
			return false
		}
		data, e := ldbBlock(f, size, h)
		if e != nil {
			inner = e
			return false
		}
		past := false
		inner = ldbEach(data, func(k, v []byte) bool {
			c := bytes.Compare(k[:len(k)-8], key)
			if c == 0 {
				tag := binary.LittleEndian.Uint64(k[len(k)-8:])
				hit = ldbHit{true, tag&0xff == 0, tag >> 8, append([]byte(nil), v...)}
			}
			past = c >= 0
			return !past
		})
		return inner == nil && !past
	})
	if err == nil {
		err = inner
	}
	return hit, err
}

type ldbPos struct{ off, n uint64 }

func ldbHandle(b []byte) (ldbPos, []byte, bool) {
	off, w := binary.Uvarint(b)
	if w <= 0 {
		return ldbPos{}, nil, false
	}
	n, w2 := binary.Uvarint(b[w:])
	if w2 <= 0 {
		return ldbPos{}, nil, false
	}
	return ldbPos{off, n}, b[w+w2:], true
}

func ldbBlock(f io.ReaderAt, size int64, h ldbPos) ([]byte, error) {
	if h.off > uint64(size) || h.n > uint64(size) || h.off+h.n+5 > uint64(size) {
		return nil, errLDB
	}
	b := make([]byte, h.n+5) // 後面 1 byte 壓縮方式 + 4 bytes 檢查碼
	if _, err := f.ReadAt(b, int64(h.off)); err != nil {
		return nil, err
	}
	sum := binary.LittleEndian.Uint32(b[h.n+1:]) - 0xa282ead8
	if crc32.Checksum(b[:h.n+1], ldbCRC) != sum>>17|sum<<15 {
		return nil, errLDB
	}
	switch b[h.n] {
	case 0:
		return b[:h.n], nil
	case 1:
		return snappyDecode(b[:h.n])
	}
	return nil, errLDB
}

// 依序走過一塊裡的每一筆（k 是內部 key：後 8 bytes 是序號與種類）；fn 回傳 false 就停
func ldbEach(b []byte, fn func(k, v []byte) bool) error {
	if len(b) < 4 {
		return errLDB
	}
	tail := 4 + 4*uint64(binary.LittleEndian.Uint32(b[len(b)-4:]))
	if tail > uint64(len(b)) {
		return errLDB
	}
	b = b[:uint64(len(b))-tail]
	var k []byte
	for len(b) > 0 {
		var x [3]uint64 // 跟上一個 key 共用幾 bytes、不同的幾 bytes、值幾 bytes
		for i := range x {
			n, w := binary.Uvarint(b)
			if w <= 0 {
				return errLDB
			}
			x[i], b = n, b[w:]
		}
		if x[0] > uint64(len(k)) || x[1] > uint64(len(b)) || x[2] > uint64(len(b))-x[1] || x[0]+x[1] < 8 {
			return errLDB
		}
		k = append(k[:x[0]], b[:x[1]]...)
		if !fn(k, b[x[1]:x[1]+x[2]]) {
			return nil
		}
		b = b[x[1]+x[2]:]
	}
	return nil
}

// Snappy 解壓縮（https://github.com/google/snappy/blob/main/format_description.txt）
func snappyDecode(b []byte) ([]byte, error) {
	n, w := binary.Uvarint(b)
	if w <= 0 || n > ldbMaxFile {
		return nil, errLDB
	}
	b = b[w:]
	out := make([]byte, 0, n)
	for len(b) > 0 {
		tag := b[0]
		b = b[1:]
		if tag&3 == 0 { // 原文
			l := int(tag >> 2)
			if l >= 60 {
				c := l - 59
				if len(b) < c {
					return nil, errLDB
				}
				l = 0
				for i := c - 1; i >= 0; i-- {
					l = l<<8 | int(b[i])
				}
				b = b[c:]
			}
			if l++; l > len(b) || uint64(len(out)+l) > n {
				return nil, errLDB
			}
			out = append(out, b[:l]...)
			b = b[l:]
			continue
		}
		var l, off int // 複製前面 off bytes 處的 l bytes（可以重疊，要一個一個來）
		c := [4]int{0, 1, 2, 4}[tag&3]
		if len(b) < c {
			return nil, errLDB
		}
		switch tag & 3 {
		case 1:
			l, off = int(tag>>2&7)+4, int(tag>>5)<<8|int(b[0])
		case 2:
			l, off = int(tag>>2)+1, int(binary.LittleEndian.Uint16(b))
		case 3:
			l, off = int(tag>>2)+1, int(binary.LittleEndian.Uint32(b))
		}
		b = b[c:]
		if off <= 0 || off > len(out) || uint64(len(out)+l) > n {
			return nil, errLDB
		}
		for i := 0; i < l; i++ {
			out = append(out, out[len(out)-off])
		}
	}
	if uint64(len(out)) != n {
		return nil, errLDB
	}
	return out, nil
}
