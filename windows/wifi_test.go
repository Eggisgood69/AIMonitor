package main

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"testing"
)

func TestCleanSSID(t *testing.T) {
	cases := map[string]string{
		"MyHome":                       "MyHome",
		"a\x00b\nc\x7f":                "abc",
		"<img src=x onerror=alert(1)>": "<img src=x onerror=alert(1)>", // 跳脫交給 ui.js 的 H()
		"bad\xffutf8":                  "badutf8",
		strings.Repeat("家", 12):        strings.Repeat("家", 10), // 32 位元組內、不切斷一個字
	}
	for in, want := range cases {
		if got := cleanSSID(in); got != want {
			t.Errorf("cleanSSID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseWifi(t *testing.T) {
	var m map[string]interface{}
	json.Unmarshal([]byte(`{"wst":{"st":2,"ssid":"Home\u0007","ip":"192.168.1.23","rssi":-52,"r":0}}`), &m)
	ws, ok := parseWifiState(m["wst"])
	if !ok || ws.St != 2 || ws.SSID != "Home" || ws.IP != "192.168.1.23" || ws.RSSI != -52 {
		t.Fatalf("parseWifiState = %+v %v", ws, ok)
	}
	json.Unmarshal([]byte(`{"wst":{"st":9,"ip":"::1"}}`), &m)
	if ws, _ := parseWifiState(m["wst"]); ws.St != 1 || ws.IP != "" {
		t.Fatalf("bad state not sanitized: %+v", ws)
	}
	json.Unmarshal([]byte(`{"wscan":[["A",-40,1],["",-50,0],["B",-70,0],["C",5,7],"x"]}`), &m)
	sc := parseWifiScan(m["wscan"], false, 100)
	if len(sc.APs) != 3 || sc.APs[0] != (wifiAP{"A", -40, 1}) || sc.APs[1] != (wifiAP{"B", -70, 0}) || sc.APs[2] != (wifiAP{"C", -100, 1}) {
		t.Fatalf("parseWifiScan = %+v", sc.APs)
	}
}

func TestValidWifiCreds(t *testing.T) {
	ok := [][2]string{{"Home", "12345678"}, {"Open", ""}, {"家裡的網路", "p@ss w0rd!"}, {"Hex", strings.Repeat("ab", 32)}}
	for _, c := range ok {
		if err := validWifiCreds(c[0], c[1]); err != nil {
			t.Errorf("validWifiCreds(%q, %q) = %v", c[0], c[1], err)
		}
	}
	bad := [][2]string{{"", "12345678"}, {strings.Repeat("x", 33), ""}, {"Home", "short"}, {"Home", strings.Repeat("x", 64)}, {"Home", "密碼密碼密碼"}, {"a\nb", "12345678"}}
	for _, c := range bad {
		if validWifiCreds(c[0], c[1]) == nil {
			t.Errorf("validWifiCreds(%q, %q) should fail", c[0], c[1])
		}
	}
}

func TestWifiHelpers(t *testing.T) {
	if h := wifiHost("a1b2c3d4e5f6"); h != "aimon-d4e5f6" {
		t.Fatalf("wifiHost = %q", h)
	}
	if wifiHost("COM5") != "" {
		t.Fatal("wifiHost should reject non-id keys")
	}
	if k := newWifiKey(); len(k) != 32 || k == newWifiKey() {
		t.Fatalf("newWifiKey = %q", k)
	}
	l := string(wsetLine("A&B<", `p"w`, "k"))
	if l != `{"wset":{"k":"k","p":"p\"w","s":"A&B<"}}`+"\n" {
		t.Fatalf("wsetLine = %q", l)
	}
}

// 2026-11-11 依實機回應的格式（名稱、位址是範例：aimon-d4e5f6.local → 192.168.1.23），前面補上標頭：一個問題、一個回答
func TestMdnsParseA(t *testing.T) {
	name := "aimon-d4e5f6.local"
	q := mdnsQuery(name)
	if len(q) != 12+len(name)+2+4 || q[len(q)-2] != 0x80 {
		t.Fatalf("mdnsQuery = %x", q)
	}
	body := "\x0caimon-d4e5f6\x05local\x00\x00\x01\x80\x01" + // 問題
		"\xc0\x0c\x00\x01\x00\x01\x00\x00\x00\x78\x00\x04\xc0\xa8\x01\x17" // 回答（名稱壓縮指標指回問題）
	p := append([]byte{0, 0, 0x84, 0, 0, 1, 0, 1, 0, 0, 0, 0}, body...)
	if ip := mdnsParseA(p, name); ip != "192.168.1.23" {
		t.Fatalf("mdnsParseA = %q", ip)
	}
	if ip := mdnsParseA(p, "aimon-000000.local"); ip != "" {
		t.Fatalf("other name should not match: %q", ip)
	}
	for i := range p { // 截斷的封包不能當掉
		mdnsParseA(p[:i], name)
	}
	loop := append([]byte{0, 0, 0x84, 0, 0, 0, 0, 1, 0, 0, 0, 0}, 0xc0, 12) // 指標指向自己
	if mdnsParseA(loop, name) != "" {
		t.Fatal("pointer loop")
	}
}

// 假的螢幕：跟韌體的 wifiGate 一樣，第一行金鑰不對就斷線，對了才回 hello
func fakeScreen(t *testing.T, id, wkey string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadString('\n')
			var m map[string]string
			if json.Unmarshal([]byte(line), &m) == nil && m["auth"] == wkey {
				c.Write([]byte(`{"auth":1}` + "\n" + `{"aimon":2,"id":"` + id + `"}` + "\n"))
			}
			c.Close()
		}
	}()
	return l.Addr().String()
}

// 舊 IP 被另一塊螢幕（或別的裝置）拿走時要繼續用名稱找，不能停在「連得上」的那個位址
func TestWifiTry(t *testing.T) {
	const id, key = "a1b2c3d4e5f6", "key-a"
	const oldIP, newIP, dnsIP = "192.0.2.10", "192.0.2.20", "192.0.2.30"
	mine := fakeScreen(t, id, key)
	other := fakeScreen(t, "0a0b0c0d0e0f", "key-b")

	cases := []struct {
		name    string
		saved   string
		net     map[string]string // IP → 那個位址上的螢幕
		mdns    string
		dns     []string
		want    wifiResult
		tried   string
		lookups int
	}{
		{"IP 沒變，不用找", oldIP, map[string]string{oldIP: mine}, oldIP, nil, wifiOK, oldIP, 0},
		{"舊 IP 沒人用", oldIP, map[string]string{newIP: mine}, newIP, nil, wifiOK, oldIP + " " + newIP, 1},
		{"舊 IP 被另一塊螢幕拿走", oldIP, map[string]string{oldIP: other, newIP: mine}, newIP, nil, wifiOK, oldIP + " " + newIP, 1},
		{"舊 IP 被拿走，只有路由器的 DNS 找得到", oldIP, map[string]string{oldIP: other, newIP: mine}, "", []string{oldIP, newIP}, wifiOK, oldIP + " " + newIP, 1},
		{"路由器的 DNS 也是別的螢幕", oldIP, map[string]string{dnsIP: other}, "", []string{dnsIP}, wifiWrongIP, oldIP + " " + dnsIP, 1},
		{"舊 IP 被拿走，螢幕沒開", oldIP, map[string]string{oldIP: other}, "", nil, wifiWrongIP, oldIP, 1},
		{"舊 IP 被拿走，新 IP 連不上", oldIP, map[string]string{oldIP: other}, newIP, nil, wifiWrongIP, oldIP + " " + newIP, 1},
		{"就是這塊螢幕，金鑰不對", oldIP, map[string]string{oldIP: other}, oldIP, nil, wifiRejected, oldIP, 1},
		{"換了 IP，金鑰也不對", oldIP, map[string]string{newIP: other}, newIP, nil, wifiRejected, oldIP + " " + newIP, 1},
		{"沒記過 IP", "", map[string]string{newIP: mine}, newIP, nil, wifiOK, newIP, 1},
		{"都找不到", oldIP, nil, "", nil, wifiNotFound, oldIP, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var tried []string
			lookups := 0
			got := wifiTry(c.saved, func() (string, []string) {
				lookups++
				return c.mdns, c.dns
			}, func(addr string) (bool, wifiResult) {
				tried = append(tried, addr)
				real, ok := c.net[addr]
				if !ok {
					return false, wifiNotFound
				}
				conn, err := net.Dial("tcp", real)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				conn.Write([]byte(`{"auth":"` + key + `"}` + "\n"))
				for sc := bufio.NewScanner(conn); sc.Scan(); {
					var m map[string]interface{}
					if json.Unmarshal(sc.Bytes(), &m) == nil && m["id"] == id {
						return true, wifiOK
					}
				}
				return true, wifiRejected
			})
			if got != c.want || strings.Join(tried, " ") != c.tried || lookups != c.lookups {
				t.Fatalf("result %v, tried %v, lookups %d; want %v, %q, %d", got, tried, lookups, c.want, c.tried, c.lookups)
			}
		})
	}

	// 試到一半插上 USB：不再試其他位址
	n := 0
	got := wifiTry(oldIP, func() (string, []string) { return newIP, []string{dnsIP} }, func(addr string) (bool, wifiResult) {
		n++
		if addr == newIP {
			return true, wifiStopped
		}
		return true, wifiRejected
	})
	if got != wifiStopped || n != 2 {
		t.Fatalf("stopped: result %v after %d tries", got, n)
	}
}
