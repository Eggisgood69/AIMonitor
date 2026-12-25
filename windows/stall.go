package main

// 偵測程式（monitor.ps1）有沒有卡住：正常每秒輸出一行，太久沒有就結束它重開。
// 算「定時器響了幾次」而不是看時間：電腦睡眠醒來時時間一下跳很多，但定時器只響一次，不會誤判

import (
	"sync/atomic"
	"time"
)

const (
	stallTick  = 5 * time.Second
	stallLimit = 12 // 連續這麼多次（1 分鐘）沒有輸出。剛開機時 PowerShell 載入 UI Automation 可能要十幾秒
)

type stallWatch struct{ missed atomic.Int32 }

// 收到一行輸出
func (s *stallWatch) Beat() { s.missed.Store(0) }

// 每 stallTick 呼叫一次；true = 卡住了
func (s *stallWatch) Tick() bool { return s.missed.Add(1) >= stallLimit }
