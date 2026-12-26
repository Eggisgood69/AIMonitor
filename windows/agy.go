package main

// Antigravity CLI（agy，Orca 裡的 Google CLI）的額度。它亮 Gemini 的燈，但額度跟 Gemini 網頁（gemini.google.com/usage）是兩份：
// 2026-12-26 實測網頁本週 0%、agy 4.5%，重置時間也不同。問它自己的指令 `agy usage --json`（官方文件有寫，約 1.5 秒，不用掉額度）。
// 沒讀到過、或超過 quotaFresh 沒讀到新的（其他家也一樣）就顯示「--」，不拿網頁那份代替。這個檔案不依賴 Windows，執行指令的部分在 agy_windows.go

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	quotaAgy = "agy"           // SetQuota 的 key
	agyEvery = 5 * time.Minute // 主畫面是它時多久讀一次（要比 quotaFresh 短，不然待命久了數字會不見）
)

// `agy usage --json` → 額度。同一組模型共用上限，只看 Gemini 那組（付費方案另外有 Claude / GPT 一組）。
// 免費方案只有每週，沒有 5 小時：P5 = -1，螢幕改用每週的當主要數字（韌體 1.13.1 起，ui.h longQuotaOnly）
func parseAgyUsage(b []byte) (Quota, error) {
	var d struct {
		Status  string `json:"status"`
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						ID     string   `json:"id"`
						Window string   `json:"window"`
						Left   *float64 `json:"remaining_fraction"` // 還剩多少（0-1）
						Reset  string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal(b, &d) != nil {
		return Quota{}, errors.New("unexpected output")
	}
	if d.Status != "SUCCESS" {
		return Quota{}, errors.New("not ok")
	}
	q := Quota{P5: -1, PW: -1}
	for _, g := range d.Command.Data.Groups {
		gemini := strings.Contains(strings.ToLower(g.Name), "gemini")
		for _, x := range g.Buckets {
			id := strings.ToLower(x.ID)
			if !gemini && !strings.HasPrefix(id, "gemini") || x.Left == nil || *x.Left < 0 || *x.Left > 1 {
				continue
			}
			used := (1 - *x.Left) * 100
			switch w := strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(x.Window)); {
			case strings.HasPrefix(w, "week"):
				if used > q.PW {
					q.PW, q.RW = used, parseTime(x.Reset)
				}
			case strings.HasPrefix(w, "5h") || strings.HasPrefix(w, "fiveh"): // 付費方案才有，還沒看過實機輸出：認不得的週期不顯示
				if used > q.P5 {
					q.P5, q.R5 = used, parseTime(x.Reset)
				}
			}
		}
	}
	if q.P5 < 0 && q.PW < 0 {
		return Quota{}, errors.New("no Gemini quota")
	}
	return q, nil
}
