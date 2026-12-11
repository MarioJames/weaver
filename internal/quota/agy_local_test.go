package quota

import (
	"testing"
	"time"
)

func TestParseAgyUsage(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	body := []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
		{"name":"Gemini Models","buckets":[
			{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.58,"reset_time":"2026-11-20T12:00:00Z"},
			{"id":"missing","window":"5h","remaining_amount":25},
			{"id":"disabled","window":"5h","remaining_fraction":0,"disabled":true}
		]},
		{"name":"Claude and GPT models","buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":0}]}
	]}}}`)
	snap, err := ParseAgyUsage(body, now)
	if err != nil || len(snap.Windows) != 2 {
		t.Fatalf("usage windows = %+v, err = %v", snap, err)
	}
	gemini, other := snap.Windows[0], snap.Windows[1]
	if gemini.UsedPercent != 42 || gemini.Model != "gemini" || gemini.ResetsAt != now.Add(5*24*time.Hour).UnixMilli() ||
		other.UsedPercent != 100 || other.Model != "claude/gpt" {
		t.Fatalf("usage groups = %+v / %+v", gemini, other)
	}
	if _, err := ParseAgyUsage([]byte(`{"status":"ERROR","response":"private details"}`), now); err == nil || err.Error() != "Antigravity 未返回有效额度，请在原工具中查看用量" {
		t.Fatalf("invalid usage error = %v", err)
	}
}
