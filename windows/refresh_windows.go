package main

import "time"

var refresh refresher

func quotaReadAt(key string) time.Time {
	if q := state.GetQuota(key); q != nil {
		return q.T
	}
	return time.Time{}
}

// 馬上重讀所有額度，並重送畫面給螢幕。沒登入的那家照樣試，但不等它、也不算沒讀到（那一格本來就寫著尚未登入）
func refreshAll() {
	var keys []string
	loginMu.Lock()
	if loginState != "out" {
		keys = append(keys, "claude")
	}
	loginMu.Unlock()
	provMu.Lock()
	for _, ai := range []string{"chatgpt", "gemini"} {
		if provs[ai] != nil && provSt[ai].Login != "out" {
			keys = append(keys, ai)
		}
	}
	provMu.Unlock()
	agy := agyUsed()
	if agy {
		keys = append(keys, quotaAgy)
	}
	refresh.view(time.Now(), quotaReadAt) // 視窗沒開時沒有人在看進度：先把上一次的結算掉
	if !refresh.begin(time.Now(), keys) {
		return
	}
	logf("refresh: %v", keys)
	provMu.Lock()
	if p := provs["chatgpt"]; p != nil {
		p.fullTried = time.Time{} // 小頁面讀不到時馬上改開完整頁面，不等 fullRetryGap
	}
	provMu.Unlock()
	pollUsage()
	pollProviders("")
	if agy {
		go readAgyQuota()
	}
	rescan()
}
