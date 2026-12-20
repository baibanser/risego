package view

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/baibanser/risego/v2/errs"
)

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("期望 *errs.Error，得到 %T: %v", err, err)
	}
	return e.Code
}

func TestLoadCollectsNestedTemplatesInOrder(t *testing.T) {
	fsys := fstest.MapFS{
		"index/index.html":     {Data: []byte("a")},
		"layout/base.html":     {Data: []byte("b")},
		"partials/footer.html": {Data: []byte("c")},
		"index/readme.md":      {Data: []byte("x")},
	}
	got, err := load(fsys, ".html", 1<<20)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := []string{"index/index.html", "layout/base.html", "partials/footer.html"}
	if len(got) != len(want) {
		t.Fatalf("得到 %d 个模板，期望 %d: %v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].name != w {
			t.Fatalf("第 %d 个模板为 %q，期望 %q", i, got[i].name, w)
		}
	}
}

func TestLoadRejectsOversizedTemplate(t *testing.T) {
	fsys := fstest.MapFS{"big.html": {Data: make([]byte, 16)}}
	_, err := load(fsys, ".html", 8)
	if code := codeOf(t, err); code != CodeTooLarge {
		t.Fatalf("期望 %s，得到 %s", CodeTooLarge, code)
	}
}

func TestLoadEmptyDirectory(t *testing.T) {
	_, err := load(fstest.MapFS{"style.css": {Data: []byte("x")}}, ".html", 1<<20)
	if code := codeOf(t, err); code != CodeConfigInvalid {
		t.Fatalf("期望 %s，得到 %s", CodeConfigInvalid, code)
	}
}

func TestResolveRegistersDualNames(t *testing.T) {
	binds, err := resolve([]source{{name: "index/index.html", src: []byte("x")}}, ".html")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(binds) != 1 || binds[0].key != "index/index" || binds[0].alias != "index/index.html" {
		t.Fatalf("注册名不符合双模约定: %+v", binds)
	}
}

func TestResolveDetectsAliasKeyConflict(t *testing.T) {
	// x.html 的别名与 x.html.html 的主名相同，必须报冲突而不是静默覆盖。
	srcs := []source{
		{name: "x.html", src: []byte("a")},
		{name: "x.html.html", src: []byte("b")},
	}
	_, err := resolve(srcs, ".html")
	if code := codeOf(t, err); code != CodeAmbiguousName {
		t.Fatalf("期望 %s，得到 %s", CodeAmbiguousName, code)
	}
}

func TestResolveRejectsIllegalNames(t *testing.T) {
	cases := []struct{ name string }{
		{"a b.html"},
		{".hidden.html"},
		{"a//b.html"},
		{"../escape.html"},
	}
	for _, tc := range cases {
		if _, err := resolve([]source{{name: tc.name}}, ".html"); err == nil {
			t.Fatalf("%q 应被拒绝", tc.name)
		}
	}
}

func TestLookupName(t *testing.T) {
	ok := []string{"index/index", "index/index.html", "a", `win\path`}
	for _, name := range ok {
		if _, valid := lookupName(name); !valid {
			t.Fatalf("%q 应被接受", name)
		}
	}
	bad := []string{"", "/abs", "../up", "a b", ".hidden", "a//b"}
	for _, name := range bad {
		if _, valid := lookupName(name); valid {
			t.Fatalf("%q 应被拒绝", name)
		}
	}
	// 反斜杠归一化为斜杠
	if got, _ := lookupName(`win\index`); got != "win/index" {
		t.Fatalf("反斜杠未归一化: %q", got)
	}
}
