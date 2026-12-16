package schedule

import "testing"

// P3-7：parseAt 使用 strconv 严格解析，拒绝尾随杂质。
func TestParseAtStrict(t *testing.T) {
	hh, mm, err := parseAt("09:05")
	if err != nil || hh != 9 || mm != 5 {
		t.Fatalf("合法 HH:MM 解析失败: %d:%d %v", hh, mm, err)
	}
	for _, bad := range []string{"12abc:00", "12:00xyz", "12:abc", "12:60", "24:00", "12", "12:00:00"} {
		if _, _, err := parseAt(bad); err == nil {
			t.Fatalf("非法时间 %q 应报错", bad)
		}
	}
}
