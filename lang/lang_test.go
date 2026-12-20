package lang_test

import (
	"context"
	"testing"

	"github.com/baibanser/risego/v2/lang"
)

func TestNullTranslator(t *testing.T) {
	var tr lang.Translator = lang.NullTranslator{}
	if tr.T(context.Background(), "user.not_found", "用户不存在") != "用户不存在" {
		t.Fatal("NullTranslator 应返回 fallback")
	}
}

func TestMapTranslator(t *testing.T) {
	tr := lang.MapTranslator{
		Default: "zh-CN",
		Messages: map[string]map[string]string{
			"zh-CN": {"user.not_found": "用户不存在"},
			"en":    {"user.not_found": "User not found"},
		},
	}
	ctx := lang.WithLocale(context.Background(), "en")
	if tr.T(ctx, "user.not_found", "默认") != "User not found" {
		t.Fatalf("en 翻译不符: %q", tr.T(ctx, "user.not_found", "默认"))
	}
	ctxZh := lang.WithLocale(context.Background(), "zh-CN")
	if tr.T(ctxZh, "user.not_found", "默认") != "用户不存在" {
		t.Fatalf("zh-CN 翻译不符")
	}
	// 未知 locale → 兜底
	ctxJP := lang.WithLocale(context.Background(), "ja")
	if tr.T(ctxJP, "user.not_found", "默认") != "用户不存在" {
		t.Fatal("未知 locale 应走兜底")
	}
	// 未知 code → fallback
	if tr.T(ctxZh, "unknown.code", "兜底文案") != "兜底文案" {
		t.Fatal("未知 code 应返回 fallback")
	}
}

func TestParseAcceptLanguage(t *testing.T) {
	tests := []struct {
		header, want string
	}{
		{"en-US,en;q=0.9", "en_US"},
		{"zh-CN,zh;q=0.9,en;q=0.8", "zh_CN"},
		{"fr-FR,fr;q=0.9", "fr_FR"},
		{"", "zh-CN"},
		{"*", "zh-CN"},
	}
	for _, tc := range tests {
		got := lang.ParseAcceptLanguage(tc.header)
		if got != tc.want {
			t.Errorf("ParseAcceptLanguage(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}
