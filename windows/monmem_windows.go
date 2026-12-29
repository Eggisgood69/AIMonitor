package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procMemInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// 這個程式的私有記憶體（MB），讀不到是 0
func procPrivateMB(pid int) float64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var m struct { // PROCESS_MEMORY_COUNTERS_EX
		cb, faults uint32
		v          [9]uintptr // 最後一個是 PrivateUsage
	}
	m.cb = uint32(unsafe.Sizeof(m))
	if r, _, _ := procMemInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)); r == 0 {
		return 0
	}
	return float64(m.v[8]) / (1 << 20)
}
