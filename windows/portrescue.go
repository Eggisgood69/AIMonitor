package main

// 要不要自動重置某個序列埠上的板子（可跨平台測試，main_windows.go recoverSerial 用）。
//
// 螢幕卡在燒錄模式 / 當機時沒有程式在讀，一連上就寫入逾時，重置才救得回來。但別的 ESP32 板子（USB ID 跟螢幕一樣）
// 沒在讀序列埠時也長這樣：2026-12-23 使用者的另一塊板子被每 12 秒重置一次、重置了 134 次。
// → 沒回過 hello 的埠只救一次，救不回來就不再重置（之後每 quietSkip 再連連看）；回過 hello 才重新算。

import (
	"strings"
	"time"
)

// 接在這些 USB ID 上的一定不是 AIMonitor 的螢幕，完全不去開它
var notScreens = []string{
	"VID_1A86&PID_5722", // 3.5 吋電腦監控螢幕（USB35INCHIPS，UsbMonitor）：連它會干擾它自己的程式
}

func isKnownOther(usbID string) bool {
	id := strings.ToUpper(usbID)
	for _, n := range notScreens {
		if strings.HasPrefix(id, n) {
			return true
		}
	}
	return false
}

const (
	recoverGap = 2 * time.Minute // 自動重開螢幕最多每 2 分鐘一次，避免一直重開
	quietSkip  = 2 * time.Minute // 不回應的埠多久後再試
)

type portRescue struct {
	fails int       // 連續幾次「一連上就寫入失敗」
	used  bool      // 上次重置之後還沒回過 hello
	last  time.Time // 上次重置
}

// 一次連線結束。verified = 這次有回過 hello；quickFail = 一連上就寫入失敗；notAnswering = 收得到資料但很久沒回應。
// reset = 重置它，skip = 先別再連它（過 quietSkip 再試）
func (r *portRescue) closed(now time.Time, verified, quickFail, notAnswering bool) (reset, skip bool) {
	if verified {
		r.used = false
	}
	if quickFail {
		r.fails++
	} else {
		r.fails = 0
	}
	recent := !r.last.IsZero() && now.Sub(r.last) < recoverGap
	if notAnswering {
		reset = !recent
	} else if r.fails >= 3 {
		r.fails = 0
		reset = !r.used && !recent
		skip = !reset
	}
	if reset {
		r.used, r.last = true, now
	}
	return reset, skip
}
