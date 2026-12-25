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

// 擦到一半失敗的螢幕不會再回 hello：重試仍要選得到它，而且只選它
func TestRetryHalfFlashedScreen(t *testing.T) {
	const id, other = "aabbccddeeff", "112233445566"
	half := fwAttempt{target: serialStatus{Connected: true, Verified: true, Port: "COM5", FW: "1.0.0", HW: "s3a175", ID: id}, erased: true, mac: id, vid: "VID_303A"}
	esp := func(n string) portInfo { return portInfo{Name: n, VID: "VID_303A"} }
	ch340 := portInfo{Name: "COM3", VID: "VID_1A86"}
	quiet := serialStatus{Connected: true, Port: "COM5"} // 連得上、沒回 hello
	good := serialStatus{Connected: true, Verified: true, Port: "COM8", FW: "1.0.0", ID: other}
	goodOn5 := good
	goodOn5.Port = "COM5"
	back := half.target
	back.Port = "COM9"

	// 以前的做法（指定埠重選）一定被拒絕
	if _, err := pickFirmwareTarget("COM5", []serialStatus{quiet, good}); err == nil {
		t.Fatal("沒回 hello 的埠不能走一般更新")
	}
	for _, c := range []struct {
		name     string
		scs      []serialStatus
		ports    []portInfo
		port     string // 空白 = 應該拒絕
		verified bool
	}{
		{"原本的埠，沒回 hello", []serialStatus{quiet, good}, []portInfo{ch340, esp("COM5"), esp("COM8")}, "COM5", false},
		{"原本的埠，目前沒有連線", nil, []portInfo{esp("COM5")}, "COM5", false},
		{"原本的埠還在就不猜別的埠", nil, []portInfo{esp("COM4"), esp("COM5")}, "COM5", false},
		{"重插後埠變了", []serialStatus{good}, []portInfo{ch340, esp("COM7"), esp("COM8")}, "COM7", false},
		{"原本的埠變成別塊螢幕", []serialStatus{goodOn5}, []portInfo{esp("COM5"), esp("COM7")}, "COM7", false},
		{"螢幕還會回 hello（換了埠）", []serialStatus{back, good}, []portInfo{esp("COM8"), esp("COM9")}, "COM9", true},
		{"拔掉了，只剩別塊螢幕和別種裝置", []serialStatus{good}, []portInfo{ch340, esp("COM8")}, "", false},
		{"好幾個分不出來", nil, []portInfo{esp("COM6"), esp("COM7")}, "", false},
	} {
		got, err := fwRetryTarget(half, c.scs, c.ports)
		if (err == nil) != (c.port != "") || got.Port != c.port || got.Verified != c.verified {
			t.Errorf("%s：%q verified=%v err=%v，應該是 %q", c.name, got.Port, got.Verified, err, c.port)
		}
		if err == nil && got.Board() != "s3a175" {
			t.Errorf("%s：板子變成 %s，會選錯韌體", c.name, got.Board())
		}
	}
	// 沒有任何可以核對的晶片 ID：不燒
	noID := half
	noID.mac, noID.target.ID = "", ""
	if _, err := fwRetryTarget(noID, nil, []portInfo{esp("COM5")}); err == nil {
		t.Fatal("無法核對晶片時不能重試")
	}
}

// 還沒擦除就失敗：跟以前一樣要回過 hello，也不能改燒接到同一個埠的另一塊
func TestRetryBeforeErase(t *testing.T) {
	last := fwAttempt{target: serialStatus{Verified: true, Port: "COM5", ID: "aabbccddeeff"}}
	ports := []portInfo{{Name: "COM5", VID: "VID_303A"}}
	if _, err := fwRetryTarget(last, []serialStatus{{Connected: true, Port: "COM5"}}, ports); err == nil {
		t.Fatal("沒擦除過的螢幕還會回 hello，不用放寬")
	}
	swapped := []serialStatus{{Verified: true, Port: "COM5", ID: "112233445566"}}
	if _, err := fwRetryTarget(last, swapped, ports); err == nil || !last.replaced(swapped) {
		t.Fatal("不能燒到另一塊螢幕")
	}
	same := []serialStatus{{Verified: true, Port: "COM5", ID: "aabbccddeeff"}}
	if got, err := fwRetryTarget(last, same, ports); err != nil || got.Port != "COM5" || last.replaced(same) {
		t.Fatalf("同一塊應該可以重試：%v %v", got.Port, err)
	}
	// 當時是自動選、還沒選到：照樣自動選
	if got, err := fwRetryTarget(fwAttempt{}, same, ports); err != nil || got.Port != "COM5" {
		t.Fatalf("自動選：%v %v", got.Port, err)
	}
}
