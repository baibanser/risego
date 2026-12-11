package queue

import (
	"testing"
	"time"
)

// backoff 表驱动（5s 起步 ×2 封顶 10min）。
func TestBackoff(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 5 * time.Second},
		{2, 10 * time.Second},
		{3, 20 * time.Second},
		{9, 10 * time.Minute}, // 封顶
		{100, 10 * time.Minute},
	}
	for _, tc := range cases {
		if got := backoff(tc.attempt); got != tc.want {
			t.Errorf("backoff(%d) = %v, want %v", tc.attempt, got, tc.want)
		}
	}
}
