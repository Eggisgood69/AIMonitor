package main

import (
	"strings"
	"testing"
)

func TestPickFirmwareTarget(t *testing.T) {
	cur := fwVersion()
	c3 := serialStatus{Connected: true, Verified: true, Port: "COM5", FW: cur}
	s3 := serialStatus{Connected: true, Verified: true, Port: "COM8", FW: "1.0.0", HW: "s3a175"}
	other := serialStatus{Connected: true, Port: "COM3"} // 不回應的其他 USB 裝置

	// 沒指定：選需要更新的那個，不會選到不回應的埠
	if got, err := pickFirmwareTarget("", []serialStatus{other, c3, s3}); err != nil || got.Port != "COM8" {
		t.Fatalf("auto pick = %v, %v", got.Port, err)
	}
	// 指定的螢幕已是最新也可以重新寫入
	if got, err := pickFirmwareTarget("COM5", []serialStatus{c3, s3}); err != nil || got.Port != "COM5" {
		t.Fatalf("explicit pick = %v, %v", got.Port, err)
	}
	// 好幾個螢幕都是最新：不知道要寫哪個
	if _, err := pickFirmwareTarget("", []serialStatus{c3, {Verified: true, Port: "COM9", FW: cur, HW: "s3a175"}}); err == nil {
		t.Fatal("all up to date should be an error")
	}
	// 只有一個最新的螢幕：重新寫入它
	if got, err := pickFirmwareTarget("", []serialStatus{c3}); err != nil || got.Port != "COM5" {
		t.Fatalf("single screen = %v, %v", got.Port, err)
	}
	if _, err := pickFirmwareTarget("COM3", []serialStatus{other}); err == nil {
		t.Fatal("unverified port must not be flashed")
	}
	// WiFi 連線：韌體 1.12.0 起（hello 有 ota）才能選，更舊的要說清楚要插 USB
	wOld := serialStatus{Verified: true, Net: true, Port: "WiFi 10.0.0.5", FW: "1.11.0", HW: "s3a175"}
	if _, err := pickFirmwareTarget("WiFi 10.0.0.5", []serialStatus{wOld}); err == nil || !strings.Contains(err.Error(), "USB") {
		t.Fatalf("old wifi firmware: err = %v", err)
	}
	wNew := wOld
	wNew.OTA = true
	if got, err := pickFirmwareTarget("", []serialStatus{wNew}); err != nil || !got.Net {
		t.Fatalf("wifi ota pick = %v, %v", got.Port, err)
	}
	// 舊韌體不回報型號 = C3
	if (serialStatus{}).Board() != "c3" || s3.Board() != "s3a175" {
		t.Fatal("Board()")
	}
	for hw, img := range fwImages {
		want := map[string]int{"c3": chipC3, "s3a175": chipS3}[hw]
		if imageChip(img) != want {
			t.Fatalf("bundled firmware for %s is for chip %d", hw, imageChip(img))
		}
	}
}

// 更新失敗後「再試一次」：同一塊螢幕（重開後埠可能換了），不是自動挑
func TestFwRetryPort(t *testing.T) {
	scs := []serialStatus{{Port: "COM5", ID: "aaa", Verified: true}, {Port: "COM9", ID: "bbb", Verified: true}}
	for _, c := range []struct {
		last serialStatus
		want string
	}{{serialStatus{Port: "COM8", ID: "bbb"}, "COM9"}, {serialStatus{Port: "COM8", ID: "ccc"}, "COM8"}, {serialStatus{Port: "COM8"}, "COM8"}, {serialStatus{}, ""}} {
		if got := fwRetryPort(c.last, scs); got != c.want {
			t.Errorf("%+v → %q，應該是 %q", c.last, got, c.want)
		}
	}
}
