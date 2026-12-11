package quota

import (
	"encoding/json"
	"time"
)

// ParseAgyUsage adapts the native usage command to the same quota windows
// that are read from the Antigravity provider for managed accounts.
func ParseAgyUsage(output []byte, now time.Time) (*Snapshot, error) {
	var reply struct {
		Status  string `json:"status"`
		Command struct {
			Name string `json:"name"`
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						ID                string   `json:"id"`
						Window            string   `json:"window"`
						RemainingFraction *float64 `json:"remaining_fraction"`
						ResetTime         string   `json:"reset_time"`
						Disabled          bool     `json:"disabled"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if len(output) > maxResponseBytes || json.Unmarshal(output, &reply) != nil ||
		reply.Status != "SUCCESS" || reply.Command.Name != "usage" {
		return nil, unsupported("Antigravity 未返回有效额度，请在原工具中查看用量")
	}

	groups := []any{}
	for _, group := range reply.Command.Data.Groups {
		buckets := []any{}
		for _, b := range group.Buckets {
			if b.Disabled || b.RemainingFraction == nil || *b.RemainingFraction < 0 || *b.RemainingFraction > 1 {
				continue
			}
			buckets = append(buckets, map[string]any{
				"bucketId": b.ID, "window": b.Window, "remainingFraction": *b.RemainingFraction, "resetTime": b.ResetTime,
			})
		}
		groups = append(groups, map[string]any{"displayName": group.Name, "buckets": buckets})
	}
	snapshot := normalizeAgy(map[string]any{"groups": groups}, now)
	redactSnapshot(snapshot, "agy")
	return snapshot, nil
}
