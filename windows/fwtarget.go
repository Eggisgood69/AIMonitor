package main

// 韌體更新要燒哪一塊螢幕（可跨平台測試，fwupdate_windows.go 用）：第一次更新、失敗後「再試一次」。
//
// 開始擦除之後失敗（例如 USB 被拔掉）的螢幕沒有完整的韌體，不會再回 hello；以前重試只接受回過 hello 的螢幕，
// 所以一定被拒絕、那塊螢幕救不回來。→ 記下它的晶片 MAC（ROM 讀的），重試時允許沒回 hello 的埠，
// 但擦除前一定要讀 MAC 核對是同一塊（flasher.go FlashGuard）：COM 埠會變，不能當成螢幕的身分。

import (
	_ "embed"
	"errors"
	"strings"
)

//go:embed fw/version.txt
var fwVersionRaw string

func fwVersion() string { return strings.TrimSpace(fwVersionRaw) }

// 一塊連線中的螢幕
type serialStatus struct {
	Connected bool   `json:"connected"`
	Port      string `json:"port"`
	Verified  bool   `json:"verified"`
	FW        string `json:"fw"`   // 螢幕回報的韌體版本（舊版不會回報）
	HW        string `json:"hw"`   // 板子型號（韌體 1.9.0 起回報；沒有 = c3）
	ID        string `json:"id"`   // 晶片 MAC（韌體 1.10.6 起回報），每塊螢幕的設定用它當 key
	Mic       bool   `json:"mic"`  // AMOLED 正在當 USB 麥克風（這時的埠是麥克風模式的 COM 埠，跟平常不同）
	MicX      bool   `json:"micx"` // 上次在麥克風模式下當機重開：這次開機螢幕不肯再進麥克風模式
	AV        uint32 `json:"av"`   // AMOLED 上存的自訂動畫（CRC32，0 = 沒有）
	Anim      bool   `json:"anim"` // 韌體支援自訂動畫（hello 有 av 欄位，1.13.0 起）：舊韌體沒有 av 也是 AV = 0，要分開記
	RX        int    `json:"rx"`   // 從螢幕收到的位元組數（除錯用）
	// WiFi（只有 AMOLED，wifi.go）
	Net  bool       `json:"net"`            // 這條連線走 WiFi（不是 USB）；Port 是「WiFi <IP>」
	IP   string     `json:"ip,omitempty"`   // WiFi 連線的對方 IP
	WF   bool       `json:"wf"`             // 韌體支援 WiFi（hello 的 wf，1.11.0 起）
	OTA  bool       `json:"ota"`            // 韌體可以經 WiFi 更新（hello 的 ota，1.12.0 起，ota.go）
	WiFi *wifiState `json:"wifi,omitempty"` // 螢幕回報的 WiFi 狀態
	Scan *wifiScan  `json:"scan,omitempty"` // 最近一次掃描
}

// 板子型號：舊韌體不回報，當作原本的 C3 螢幕
func (s serialStatus) Board() string {
	if s.HW == "" {
		return "c3"
	}
	return s.HW
}

// 每塊螢幕設定的 key：有 id 用 id（換 USB 孔也認得），舊韌體用埠名稱
func (s serialStatus) Key() string {
	if s.ID != "" {
		return s.ID
	}
	return s.Port
}

type portInfo struct {
	Name string
	VID  string // VID_303A = ESP32-C3 內建 USB
}

// 選要更新的螢幕：電腦上可能有好幾個序列埠（其他 USB 裝置、好幾個螢幕），只用已經和螢幕連線、而且有回應的
func pickFirmwareTarget(port string, scs []serialStatus) (serialStatus, error) {
	var cand []serialStatus
	for _, s := range scs {
		// WiFi 連線要韌體 1.12.0 起（ota.go）；更舊的要插 USB 更新一次
		if s.Verified && (!s.Net || s.OTA) && (port == "" || s.Port == port) {
			cand = append(cand, s)
		}
	}
	if len(cand) == 0 {
		for _, s := range scs {
			if s.Verified && s.Net && !s.OTA && (port == "" || s.Port == port) {
				return serialStatus{}, errors.New("這塊螢幕的韌體還不能經 WiFi 更新，請插 USB 更新一次")
			}
		}
		if port != "" {
			return serialStatus{}, errors.New(port + " 的螢幕目前沒有連線，請確認螢幕已連線後再試")
		}
		return serialStatus{}, errors.New("螢幕目前沒有連線，請確認 USB 已插上、螢幕已連線後再試")
	}
	for _, s := range cand {
		if versionLess(s.FW, fwVersion()) {
			return s, nil
		}
	}
	if port == "" && len(cand) > 1 {
		return serialStatus{}, errors.New("所有螢幕都已是最新版")
	}
	return cand[0], nil // 指定的螢幕：已是最新也重新寫入
}

// 最近一次韌體更新：失敗後按「再試一次」要對同一塊（好幾塊時以前會自動挑，可能換成別塊）
type fwAttempt struct {
	target serialStatus // 選定的螢幕；還沒選到時只有 Port（空白 = 自動選）
	erased bool         // 開始擦除了、還沒寫完：螢幕可能已經開不了機
	mac    string       // 擦除前從 ROM 讀到的晶片 MAC（格式同 hello 的 id），讀不到 = 空白
	vid    string       // 那個埠的 USB 廠商 ID
}

// 重試時擦除前要核對的晶片 MAC；空白 = 沒得核對
func (a fwAttempt) wantMAC() string {
	if a.mac != "" {
		return a.mac
	}
	return a.target.ID
}

// 還沒擦除就失敗，而且原本的埠現在是另一塊螢幕：沒有東西要救，不用再顯示「再試一次」
func (a fwAttempt) replaced(scs []serialStatus) bool {
	if a.erased || a.target.ID == "" || fwRetryPort(a.target, scs) != a.target.Port {
		return false
	}
	for _, s := range scs {
		if s.Verified && s.Port == a.target.Port {
			return s.ID != a.target.ID
		}
	}
	return false
}

// 「再試一次」要燒哪一塊。回傳 Verified = false 的是擦到一半、不會回 hello 的螢幕，擦除前要核對 wantMAC
func fwRetryTarget(a fwAttempt, scs []serialStatus, ports []portInfo) (serialStatus, error) {
	last := a.target
	for _, s := range scs { // 同一塊螢幕還會回 hello（埠可能換了）
		if s.Verified && last.ID != "" && s.ID == last.ID {
			return pickFirmwareTarget(s.Port, scs)
		}
	}
	if !a.erased {
		if a.replaced(scs) {
			return serialStatus{}, errors.New(last.Port + " 現在是另一塊螢幕，請接回剛才那塊再試")
		}
		return pickFirmwareTarget(last.Port, scs)
	}
	if a.wantMAC() == "" {
		return serialStatus{}, errors.New("沒有剛才那塊螢幕的晶片 ID，無法確認是不是同一塊，請用完整韌體重新燒錄")
	}
	answered := map[string]bool{} // 回過 hello 的埠是別塊螢幕（同一塊的話上面就找到了）
	for _, s := range scs {
		if s.Verified {
			answered[s.Port] = true
		}
	}
	var cand []portInfo
	for _, p := range ports {
		if answered[p.Name] {
			continue
		}
		if p.Name == last.Port {
			cand = []portInfo{p}
			break
		}
		if p.VID == a.vid {
			cand = append(cand, p)
		}
	}
	switch len(cand) {
	case 0:
		return serialStatus{}, errors.New("找不到剛才更新失敗的螢幕，請把它的 USB 插回去再試")
	case 1:
		t := last
		t.Port = cand[0].Name
		t.Connected, t.Verified, t.Mic, t.Net = false, false, false, false
		return t, nil
	}
	return serialStatus{}, errors.New("有好幾個沒有回應的 USB 裝置，分不出哪個是剛才的螢幕，請只留剛才那塊再試")
}

// 「再試一次」要對哪個埠：同一塊螢幕現在的埠（重開後埠可能換了），沒連線就用原本的；空白 = 當時就是自動選、還沒選到
func fwRetryPort(last serialStatus, scs []serialStatus) string {
	for _, s := range scs {
		if last.ID != "" && s.ID == last.ID && s.Verified {
			return s.Port
		}
	}
	return last.Port
}
