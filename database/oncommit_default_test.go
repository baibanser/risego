package database

import "testing"

// V2.0（ADR-083）：OnCommit 溢出 goroutine 默认有界（64）；n<=0 回退默认上限，不再无界。
func TestDefaultOnCommitOverflowLimitBounded(t *testing.T) {
	if defaultOnCommitOverflowLimit <= 0 {
		t.Fatalf("defaultOnCommitOverflowLimit 必须为正数: %d", defaultOnCommitOverflowLimit)
	}
	cases := []struct {
		name string
		opts []DBOption
		want int
	}{
		{"default", nil, defaultOnCommitOverflowLimit},
		{"zero resets default", []DBOption{WithOnCommitOverflowLimit(0)}, defaultOnCommitOverflowLimit},
		{"negative resets default", []DBOption{WithOnCommitOverflowLimit(-3)}, defaultOnCommitOverflowLimit},
		{"explicit positive", []DBOption{WithOnCommitOverflowLimit(3)}, 3},
	}
	for _, tc := range cases {
		db := New(nil, tc.opts...)
		if db.onCommitExec == nil {
			t.Fatalf("%s: onCommitExec 未初始化", tc.name)
		}
		if got := db.onCommitExec.overflowLimit; got != tc.want {
			t.Fatalf("%s: overflowLimit=%d，期望 %d", tc.name, got, tc.want)
		}
	}
	// 直接构造执行器时 configure 也会补齐默认上限。
	e := newOnCommitExecutor(OnCommitConfig{Workers: 1, Queue: 1})
	e.configure(OnCommitOverflowGoroutine, nil, nil, 0)
	if e.overflowLimit != defaultOnCommitOverflowLimit {
		t.Fatalf("configure(overflowLimit=0) 应回退默认上限: %d", e.overflowLimit)
	}
}
