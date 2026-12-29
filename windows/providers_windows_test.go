package main

import "testing"

// ChatGPT 的額度原文只留額度欄位：帳號、email 不管被截斷還是多包一層引號都不能寫進紀錄
func TestQuotaFields(t *testing.T) {
	in := `wham/usage 200 {"user_id":"user-abc123","account_id":12345678,"email":"someone@example.com","plan_type":"plus","rate_limit":{"allowed":true,"primary_window":{"used_percent":3.5,"limit_window_seconds":18000,"reset_at":1792240000},"secondary_window":null}}`
	want := "wham/usage 200 plan_type:plus allowed:true primary_window:{ used_percent:3.5 limit_window_seconds:18000 reset_at:1792240000 secondary_window:null"
	if got := quotaFields(in + "\nconversation_limit 404 {\"detail\":\"Demo Person\"}"); got != want+" conversation_limit 404" {
		t.Errorf("%q", got)
	}
	for _, in := range []string{`{"user_id":"user-abc1`, `{\"account_id\":\"acct-0000\",\"name\":\"Demo Person\"}`, `"plan_type":"Demo Person"`, ""} {
		if got := quotaFields(in); got != "" {
			t.Errorf("%q → %q", in, got)
		}
	}
}

// Gemini 的用量文字可能連側邊欄一起讀到：對話標題、帳號不能寫進紀錄，看得出解析錯在哪的字要留著
func TestUsageWords(t *testing.T) {
	for in, want := range map[string]string{
		"目前用量 info\n已使用 12%\n重設時間：下午6:55\n每週上限\n已使用 3.5%\n重設時間：12月30日下午8:55": "目前用量 … 已使用 12% 重設時間 … 下午 6:55 每週 上限 已使用 3.5% 重設時間 … 12月 30日 下午 8:55",
		"Current usage\n12% used\nResets at 8:55 PM\nWeekly limit":           "Current usage 12% used Resets … 8:55 PM Weekly limit",
		"範例對話標題\n寫一篇範例 0912345678 demo@example.com\n目前用量\n0% 已使用":            "… 目前用量 0% 已使用",
		"Demo Person\nPlan the usagepage": "…",
		"JanuaryDemo 12\nMarathon 5":      "…",
		"Resets January 12, 8:55 PM":      "Resets January 12 … 8:55 PM",
		"":                                "",
	} {
		if got := usageWords(in); got != want {
			t.Errorf("%q\n得到 %q\n要　 %q", in, got, want)
		}
	}
}
