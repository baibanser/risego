package database

import "testing"

func TestToInt64Branches(t *testing.T) {
	cases := []struct {
		in   any
		want int64
		ok   bool
	}{
		{int64(5), 5, true},
		{int32(6), 6, true},
		{7, 7, true},
		{float64(8), 8, true},
		{[]byte("9"), 9, true},
		{"10", 10, true},
		{"bad", 0, false},
		{true, 0, false},
	}
	for _, tc := range cases {
		got, ok := toInt64(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("toInt64(%T %v) = %d,%v; want %d,%v", tc.in, tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
