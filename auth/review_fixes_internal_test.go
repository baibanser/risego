package auth

import (
	"encoding/json"
	"testing"
	"time"
)

// 回归 B-28：字符串 Unix 秒必须整串严格解析，拒绝 "123abc"/"123 456" 等尾随字符。
func TestParseDateClaimStringSecondsStrict(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    time.Time
		wantErr bool
	}{
		{"seconds", `"123"`, time.Unix(123, 0).UTC(), false},
		{"zero", `"0"`, time.Time{}, false},
		{"negative", `"-5"`, time.Time{}, false},
		{"rfc3339", `"2026-12-18T12:00:00Z"`, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), false},
		{"trailing-alpha", `"123abc"`, time.Time{}, true},
		{"trailing-space", `"123 456"`, time.Time{}, true},
		{"leading-space", `" 123"`, time.Time{}, true},
		{"overflow", `"9223372036854775808"`, time.Time{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDateClaim(json.RawMessage(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望解析错误，得到 %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("不应报错: %v", err)
			}
			if !got.Equal(tc.want) {
				t.Fatalf("got=%v want=%v", got, tc.want)
			}
		})
	}
}
