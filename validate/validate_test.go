package validate_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/baibanser/risego/validate"
)

type createUserReq struct {
	Username string `json:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    validate:"required,email"`
	Password string `json:"password" validate:"required,min=8"`
}

func asVErr(t *testing.T, err error) *validate.Errors {
	t.Helper()
	var ve *validate.Errors
	if !errors.As(err, &ve) {
		t.Fatalf("应返回 *validate.Errors，实际 %T: %v", err, err)
	}
	return ve
}

func TestStructValid(t *testing.T) {
	err := validate.Struct(createUserReq{Username: "tom", Email: "t@x.com", Password: "12345678"})
	if err != nil {
		t.Fatalf("合法输入不应报错: %v", err)
	}
}

func TestStructInvalid(t *testing.T) {
	ve := asVErr(t, validate.Struct(createUserReq{Username: "a", Email: "bad", Password: ""}))
	if ve.Len() != 3 {
		t.Fatalf("应有 3 个字段错误，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	// 首字段摘要可直接当 message
	if ve.Error() == "" {
		t.Fatal("Error() 不得为空")
	}
}

func TestFromRulesTranslate(t *testing.T) {
	rs := validate.FromRules(map[string]string{
		"username": "require|min:3|max:30",
		"email":    "require|email",
		"role":     "in:admin,staff",
	})
	ve := asVErr(t, rs.ValidateMap(map[string]any{"username": "a", "email": "bad", "role": "guest"}))
	if ve.Len() != 3 {
		t.Fatalf("require/min/in 应各报一条，实际 %d: %+v", ve.Len(), ve.Fields)
	}
	rules := map[string]bool{}
	for _, f := range ve.Fields {
		rules[f.Rule] = true
	}
	// 语义：username="a" 触发 min；email="bad" 触发 email；role="guest" 触发 oneof。
	// 非空值不触发 required（TP require 语义 = validator required）。
	for _, want := range []string{"min", "email", "oneof"} {
		if !rules[want] {
			t.Fatalf("缺少规则 %s: %+v", want, ve.Fields)
		}
	}
}

func TestFromRulesValid(t *testing.T) {
	rs := validate.FromRules(map[string]string{"username": "require|min:3"})
	if err := rs.ValidateMap(map[string]any{"username": "tom"}); err != nil {
		t.Fatalf("合法输入不应报错: %v", err)
	}
}

func TestFromRulesUnknownRulePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("未支持的 TP 规则应 panic（禁止静默跳过）")
		}
	}()
	validate.FromRules(map[string]string{"x": "token"})
}

// v1.7.4 P-01：校验器并发安全（无全局锁），-race 下并发调用无竞态。
func TestStructConcurrentSafe(t *testing.T) {
	type in struct {
		Name  string `validate:"required,min=2"`
		Email string `validate:"email"`
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if err := validate.Struct(in{Name: "tom", Email: "a@b.com"}); err != nil {
					t.Errorf("合法输入不应失败: %v", err)
					return
				}
				if err := validate.Struct(in{Name: "", Email: "bad"}); err == nil {
					t.Error("非法输入应失败")
					return
				}
			}
		}()
	}
	wg.Wait()
}
