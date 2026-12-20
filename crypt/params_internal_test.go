package crypt

import (
	"errors"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/errs"
)

// v1.7.9：零值 Params 不再 panic，按安全默认归一化。
func TestNewHasherZeroParamsNormalized(t *testing.T) {
	h := NewHasher(Params{})
	def := DefaultParams()
	if h.err != nil {
		t.Fatalf("零值参数应归一化为默认: %v", h.err)
	}
	if h.p != def {
		t.Fatalf("归一化参数=%+v，期望 %+v", h.p, def)
	}
}

// v1.7.9：越界参数不 panic、不执行大内存计算；Hash/Verify 返回 invalid_argument。
func TestNewHasherInvalidParamsDoNotPanicOrAllocate(t *testing.T) {
	cases := []Params{
		{Memory: maxMemoryKiB + 1},
		{Memory: 1, Time: maxTime + 1},
		{Time: maxTime + 1},
		{Threads: maxThreads + 1},
		{KeyLen: 1},
		{SaltLen: 1},
	}
	for _, p := range cases {
		h := NewHasher(p)
		if h.err == nil {
			t.Fatalf("非法参数应记录错误: %+v", p)
		}
		if h.dummy != "" {
			t.Fatalf("非法参数不应生成 dummy 哈希: %+v", p)
		}
		if _, err := h.Hash("pw"); err == nil || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("Hash 应返回 invalid_argument: %v", err)
		}
		if ok, err := h.Verify("$argon2id$v=19$m=1024,t=1,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA", "pw"); err == nil || ok {
			t.Fatalf("Verify 应返回参数错误且不通过: ok=%v err=%v", ok, err)
		}
		if h.VerifyOrDummy("", "pw") {
			t.Fatal("非法 Hasher 的 VerifyOrDummy 必须为 false")
		}
	}
}

func TestHasherNilSafe(t *testing.T) {
	var h *Hasher
	if _, err := h.Hash("pw"); err == nil || !strings.Contains(err.Error(), "Hasher") {
		t.Fatalf("nil Hasher Hash 应报错: %v", err)
	}
	if ok, err := h.Verify("x", "pw"); err == nil || ok {
		t.Fatalf("nil Hasher Verify 应报错: ok=%v err=%v", ok, err)
	}
	if h.VerifyOrDummy("", "pw") {
		t.Fatal("nil Hasher 不得通过")
	}
}

// Verify 的输入/哈希非法路径统一返回 *errs.Error（invalid_argument）。
func TestVerifyInvalidHashReturnsErrsInvalid(t *testing.T) {
	h := NewHasher(DefaultParams())
	for _, hash := range []string{"", "plain", "$argon2i$v=19$m=65536,t=3,p=4$c2FsdHNhbHQ$aGFzaGhhc2hoYXNo"} {
		ok, err := h.Verify(hash, "pw")
		if ok || err == nil || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("Verify(%q) 应返回 invalid_argument 且 ok=false: ok=%v err=%v", hash, ok, err)
		}
		var ee *errs.Error
		if !errors.As(err, &ee) {
			t.Fatalf("Verify(%q) 应返回 *errs.Error: %v", hash, err)
		}
	}
}
