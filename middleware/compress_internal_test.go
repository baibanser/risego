package middleware

import "testing"

// 回归 B-02：Accept-Encoding 的 q 值必须按数值解析（q=0.5 可接受、q=0 拒绝），
// 支持大小写与多参数/参数乱序。
func TestParseAcceptEncodingQValues(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"gzip;q=0.5", "gzip"},
		{"zstd;q=0.8", "zstd"},
		{"gzip;q=0.0", ""},
		{"gzip;q=0", ""},
		{"gzip;q=1", "gzip"},
		{"GZIP;Q=0.5", "gzip"},
		{" gzip ; q = 0.5 ", "gzip"},
		{"zstd;level=1;q=0, gzip", "gzip"},
		{"zstd;level=1;q=0.5", "zstd"},
		{"gzip;q=abc", ""},
		{"gzip;q=NaN", ""},
		{"gzip;q=0.5, zstd;q=0", "gzip"},
		{"gzip;q=0, zstd;q=0.1", "zstd"},
		{"gzip;q=0.5, zstd", "zstd"},
		{"gzip;foo=bar;q=0", ""},
		{"gzip;q=0;foo=bar", ""},
		{"*;q=0.5", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := parseAcceptEncoding(tc.header); got != tc.want {
			t.Fatalf("parseAcceptEncoding(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}
