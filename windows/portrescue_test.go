package main

import (
	"testing"
	"time"
)

// 一連上就寫入失敗 n 次（每次隔 4 秒），回傳重置與跳過的次數
func failTimes(r *portRescue, now *time.Time, n int) (resets, skips int) {
	for i := 0; i < n; i++ {
		*now = now.Add(4 * time.Second)
		reset, skip := r.closed(*now, false, true, false)
		if reset {
			resets++
		}
		if skip {
			skips++
			*now = now.Add(quietSkip)
		}
	}
	return
}

// 2026-12-23 實測：別的 ESP32 沒在讀序列埠，被一直重置。只救一次，之後只是偶爾再連連看
func TestUnknownBoardResetOnce(t *testing.T) {
	r, now := &portRescue{}, time.Unix(1800000000, 0)
	if resets, skips := failTimes(r, &now, 2); resets != 0 || skips != 0 {
		t.Fatalf("還沒連續三次就動作：%d %d", resets, skips)
	}
	if resets, _ := failTimes(r, &now, 1); resets != 1 {
		t.Fatal("第三次應該救一次（可能是卡住的螢幕）")
	}
	if resets, skips := failTimes(r, &now, 300); resets != 0 || skips != 100 {
		t.Fatalf("救不回來就不能再重置：重置 %d 次、跳過 %d 次", resets, skips)
	}
	// 沒回過 hello 的一般斷線也不能讓它重新算
	r.closed(now, false, false, false)
	if resets, _ := failTimes(r, &now, 30); resets != 0 {
		t.Fatal("一般斷線後又重置了")
	}
}

// 真的螢幕：救回來（回過 hello）之後再卡住，還是會救；最多每 2 分鐘一次
func TestRealScreenRescuedAgain(t *testing.T) {
	r, now := &portRescue{}, time.Unix(1800000000, 0)
	if resets, _ := failTimes(r, &now, 3); resets != 1 {
		t.Fatal("第一次卡住沒有救")
	}
	r.closed(now, true, false, false) // 救回來，用了一陣子後斷線
	if resets, skips := failTimes(r, &now, 3); resets != 0 || skips != 1 {
		t.Fatalf("2 分鐘內不能再重置：%d %d", resets, skips)
	}
	if resets, _ := failTimes(r, &now, 3); resets != 1 {
		t.Fatal("過了 2 分鐘應該再救一次")
	}
}

// 收得到資料但 40 秒沒回應（畫面 Disconnected）：跟以前一樣重置，最多每 2 分鐘一次
func TestNotAnsweringStillReset(t *testing.T) {
	r, now := &portRescue{}, time.Unix(1800000000, 0)
	for _, c := range []struct {
		after time.Duration
		want  bool
	}{{0, true}, {time.Minute, false}, {2 * time.Minute, true}} {
		now = now.Add(c.after)
		if reset, _ := r.closed(now, true, false, true); reset != c.want {
			t.Fatalf("過 %s：重置=%v，應該 %v", c.after, reset, c.want)
		}
	}
}

func TestKnownOtherDevices(t *testing.T) {
	for id, want := range map[string]bool{
		"VID_1A86&PID_5722": true, "vid_1a86&pid_5722": true,
		"VID_1A86&PID_7523": false, "VID_303A&PID_1001&MI_00": false, "VID_303A&PID_81A1&MI_00": false, "VID_10C4&PID_EA60": false,
	} {
		if isKnownOther(id) != want {
			t.Errorf("%s 應該是 %v", id, want)
		}
	}
}
