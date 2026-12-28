package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ldbSum(b []byte) uint32 {
	c := crc32.Checksum(b, ldbCRC)
	return (c>>15 | c<<17) + 0xa282ead8
}

type ldbKV struct {
	k, v string
	del  bool
}

// 一次寫入 → 寫入紀錄的格式（超過 32 KB 一塊的會切開）
func ldbTestLog(b []byte, seq uint64, kvs ...ldbKV) []byte {
	rec := binary.LittleEndian.AppendUint64(nil, seq)
	rec = binary.LittleEndian.AppendUint32(rec, uint32(len(kvs)))
	for _, e := range kvs {
		if e.del {
			rec = append(rec, 0)
		} else {
			rec = append(rec, 1)
		}
		rec = append(binary.AppendUvarint(rec, uint64(len(e.k))), e.k...)
		if !e.del {
			rec = append(binary.AppendUvarint(rec, uint64(len(e.v))), e.v...)
		}
	}
	for first := true; ; first = false {
		left := ldbLogBlock - len(b)%ldbLogBlock
		if left < 7 {
			b = append(b, make([]byte, left)...)
			left = ldbLogBlock
		}
		n := min(len(rec), left-7)
		typ := byte(3)
		switch last := n == len(rec); {
		case first && last:
			typ = 1
		case first:
			typ = 2
		case last:
			typ = 4
		}
		body := append([]byte{typ}, rec[:n]...)
		b = binary.LittleEndian.AppendUint32(b, ldbSum(body))
		b = binary.LittleEndian.AppendUint16(b, uint16(n))
		b = append(b, body...)
		if rec = rec[n:]; len(rec) == 0 {
			return b
		}
	}
}

type ldbTestRow struct {
	k    string
	seq  uint64
	del  bool
	v    string
	snap bool // 這一塊用 Snappy（全部當原文）
}

// 每一筆自己一塊的資料表
func ldbTestTable(rows ...ldbTestRow) []byte {
	var out, index []byte
	entry := func(b []byte, k, v []byte) []byte {
		b = append(b, 0)
		b = binary.AppendUvarint(b, uint64(len(k)))
		b = binary.AppendUvarint(b, uint64(len(v)))
		return append(append(b, k...), v...)
	}
	block := func(b []byte, snap bool) []byte {
		b = binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(b, 0), 1)
		if snap {
			s := binary.AppendUvarint(nil, uint64(len(b)))
			b = append(append(s, 61<<2, byte(len(b)-1), byte((len(b)-1)>>8)), b...)
			b = append(b, 1)
		} else {
			b = append(b, 0)
		}
		h := binary.AppendUvarint(nil, uint64(len(out)))
		h = binary.AppendUvarint(h, uint64(len(b)-1))
		out = append(append(out, b...), binary.LittleEndian.AppendUint32(nil, ldbSum(b))...)
		return h
	}
	for _, r := range rows {
		tag := r.seq << 8
		if !r.del {
			tag |= 1
		}
		k := binary.LittleEndian.AppendUint64([]byte(r.k), tag)
		index = entry(index, k, block(entry(nil, k, []byte(r.v)), r.snap))
	}
	meta := block(nil, false)
	foot := append(meta, block(index, false)...)
	foot = append(foot, make([]byte, 40-len(foot))...)
	return append(out, binary.LittleEndian.AppendUint64(foot, ldbMagic)...)
}

func TestLevelDBReader(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := newLDBReader("key")
	want := func(v string, found bool) {
		t.Helper()
		got, ok, db, err := r.Get(dir)
		if err != nil || !db || ok != found || found && string(got) != v {
			t.Fatalf("got %.40q found=%v db=%v err=%v, want %.40q %v", got, ok, db, err, v, found)
		}
	}
	if _, ok, db, err := r.Get(filepath.Join(dir, "none")); ok || db || err != nil {
		t.Fatal("missing folder should be quiet")
	}

	// 資料表：前後都有別的 key，同一個 key 有新舊兩筆，分在不同塊、有壓縮
	big := strings.Repeat("x", 300)
	write("000005.ldb", ldbTestTable(ldbTestRow{k: "abc", seq: 1, v: "no"}, ldbTestRow{k: "key", seq: 9, v: "new" + big, snap: true},
		ldbTestRow{k: "key", seq: 3, v: "old"}, ldbTestRow{k: "zzz", seq: 2, v: "no"}))
	want("new"+big, true)

	// 寫入紀錄比較新，而且一筆跨好幾塊
	huge := strings.Repeat("y", 90000)
	log := ldbTestLog(nil, 20, ldbKV{k: "other", v: "no"}, ldbKV{k: "key", v: huge})
	write("000007.log", log)
	want(huge, true)

	// 接著寫：檔案變大就重讀；最後一筆只寫到一半時用上一筆
	log = ldbTestLog(log, 30, ldbKV{k: "key", v: "latest"})
	half := ldbTestLog(log, 31, ldbKV{k: "key", v: "half"})
	write("000007.log", half[:len(half)-3])
	want("latest", true)

	// 整理過的舊檔還沒刪掉：不能蓋過新的
	write("000004.log", ldbTestLog(nil, 4, ldbKV{k: "key", v: "stale"}))
	want("latest", true)

	// 刪除
	write("000007.log", ldbTestLog(log, 40, ldbKV{k: "key", del: true}))
	want("", false)

	// 壞掉的檔案：回報讀不懂，不會當掉，其他檔案照樣算
	write("000009.ldb", bytes.Repeat([]byte{0xff}, 200))
	if _, _, db, err := r.Get(dir); err == nil || !db {
		t.Fatal("bad table should report an error")
	}
}

func TestSnappyDecode(t *testing.T) {
	// 原文 "abcd"、往回 4 複製 8（重疊）、往回 12 複製 5（2 bytes 位移）
	in := []byte{17, 3 << 2, 'a', 'b', 'c', 'd', 4<<2 | 1, 4, 4<<2 | 2, 12, 0}
	if got, err := snappyDecode(in); err != nil || string(got) != "abcdabcdabcdabcda" {
		t.Fatalf("%q %v", got, err)
	}
	for i := range in { // 切斷、亂改都不能當掉
		snappyDecode(in[:i])
		bad := append([]byte(nil), in...)
		bad[i] = 0xff
		snappyDecode(bad)
	}
}

func FuzzLevelDBTable(f *testing.F) {
	f.Add(ldbTestTable(ldbTestRow{k: "key", seq: 9, v: "v", snap: true}))
	f.Fuzz(func(t *testing.T, b []byte) {
		ldbTableFind(bytes.NewReader(b), int64(len(b)), []byte("key"))
		ldbLogFind(b, []byte("key"))
		snappyDecode(b)
		if len(b) > 0 {
			ldbEach(b, func(k, v []byte) bool { return true })
		}
	})
}
