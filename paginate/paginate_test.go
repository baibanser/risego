package paginate_test

import (
	"testing"

	"github.com/baibanser/risego/paginate"
)

// TestLastPage 总页数取整边界（orm 层不触碰 LastPage，由调用方调用）。
func TestLastPage(t *testing.T) {
	cases := []struct {
		name    string
		total   int64
		perPage int
		want    int
	}{
		{"空集", 0, 10, 1},
		{"整除", 100, 10, 10},
		{"向上取整", 101, 10, 11},
		{"单条进位", 1, 10, 1},
		{"差一条进位", 99, 10, 10},
		{"PerPage=0 兜底", 50, 0, 1},
		{"PerPage 负数兜底", 50, -5, 1},
		{"负 Total 兜底", -3, 10, 1},
	}
	for _, tc := range cases {
		r := &paginate.Result[int]{Total: tc.total, PerPage: tc.perPage}
		if got := r.LastPage(); got != tc.want {
			t.Fatalf("%s: LastPage=%d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestCursorResultZeroValue 组装方（orm cursor.go）依赖的零值语义：
// NextCursor="" 表示无更多数据，HasMore 由 limit+1 探测填充。
func TestCursorResultZeroValue(t *testing.T) {
	var r paginate.CursorResult[string]
	if r.NextCursor != "" {
		t.Fatalf("零值 NextCursor=%q, want 空串", r.NextCursor)
	}
	if r.HasMore {
		t.Fatal("零值 HasMore=true")
	}
	if r.Items != nil && len(r.Items) != 0 {
		t.Fatal("零值 Items 非空")
	}
	// limit+1 探测裁剪后的典型形态：无更多 → cursor 空、HasMore false
	noMore := paginate.CursorResult[string]{Items: []string{"a", "b"}}
	if noMore.NextCursor != "" || noMore.HasMore {
		t.Fatal("无更多形态不符")
	}
	// 有更多 → cursor 非空、HasMore true
	more := paginate.CursorResult[string]{Items: []string{"a"}, NextCursor: "Yg==", HasMore: true}
	if !more.HasMore || more.NextCursor == "" {
		t.Fatal("有更多形态不符")
	}
}
