package validate_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/validate"
)

type validatorCtxKey struct{}

func TestValidatorCustomRuleAndMessages(t *testing.T) {
	type req struct {
		Name  string `json:"name" tp:"require|min:3|customRule:alpha"`
		Email string `json:"email" tp:"require|email"`
	}
	v := validate.New(
		validate.WithRule("customRule", func(ctx context.Context, value any, param string, data map[string]any) error {
			if ctx == nil {
				t.Error("RuleFunc 的 ctx 不应为 nil")
			}
			if param != "alpha" {
				t.Errorf("param = %q，期望 alpha", param)
			}
			if _, ok := data["Email"]; !ok {
				t.Errorf("Struct 回调 data 应包含字段值: %+v", data)
			}
			s, _ := value.(string)
			if strings.EqualFold(s, "forbidden") {
				return errors.New("名称不可用")
			}
			return nil
		}),
		validate.WithMessages(map[string]string{
			"name.min":        "名称至少 :1 个字符",
			"name.customRule": "字段 :attribute 不合法（:rule）",
			"email.require":   "邮箱必填",
		}),
	)
	if err := v.Struct(req{Name: "alice", Email: "a@b.com"}); err != nil {
		t.Fatalf("合法输入不应失败: %v", err)
	}
	ve := asVErr(t, v.Struct(req{Name: "ab", Email: "bad"}))
	if ve.Len() != 2 {
		t.Fatalf("应返回两条字段错误: %+v", ve.Fields)
	}
	got := map[string]validate.FieldError{}
	for _, f := range ve.Fields {
		got[f.Field] = f
	}
	if got["name"].Rule != "min" || got["name"].Message != "名称至少 3 个字符" {
		t.Fatalf("min 实例消息不符: %+v", got["name"])
	}
	if got["email"].Rule != "email" {
		t.Fatalf("email 规则不符: %+v", got["email"])
	}
	// 自定义规则返回普通 error：默认使用错误文本，实例消息优先。
	ve = asVErr(t, v.Struct(req{Name: "forbidden", Email: "a@b.com"}))
	if ve.Len() != 1 || ve.Fields[0].Rule != "customRule" || ve.Fields[0].Message != "字段 name 不合法（alpha）" {
		t.Fatalf("自定义规则消息不符: %+v", ve.Fields)
	}
	deny := validate.New(validate.WithRule("customRule", func(ctx context.Context, value any, param string, data map[string]any) error {
		return errors.New("名称不可用")
	}))
	ve = asVErr(t, deny.Struct(req{Name: "forbidden", Email: "a@b.com"}))
	if ve.Len() != 1 || ve.Fields[0].Message != "名称不可用" {
		t.Fatalf("普通 error 应作为验证失败消息: %+v", ve.Fields)
	}
}

func TestValidatorValidateMapContextAndRules(t *testing.T) {
	ctx := context.WithValue(context.Background(), validatorCtxKey{}, "req-1")
	var seenCtx any
	var seenData map[string]any
	var seenValue any
	var seenParam string
	v := validate.New(validate.WithRule("myRule", func(c context.Context, value any, param string, data map[string]any) error {
		seenCtx = c.Value(validatorCtxKey{})
		seenValue = value
		seenParam = param
		seenData = data
		if _, ok := data["existed"]; ok {
			return errors.New("已存在")
		}
		if data["other"] != "ignored" {
			return errors.New("data 未透传")
		}
		return nil
	}))
	data := map[string]any{"name": "tom", "other": "ignored"}
	if err := v.ValidateMap(ctx, map[string]string{"name": "myRule:users,name|require"}, data); err != nil {
		t.Fatalf("自定义规则应通过: %v", err)
	}
	if seenCtx != "req-1" || seenParam != "users,name" || seenValue != "tom" {
		t.Fatalf("ctx/param/value 透传不符: ctx=%v param=%q value=%v", seenCtx, seenParam, seenValue)
	}
	if _, ok := seenData["existed"]; ok {
		t.Fatalf("回调不应修改传入数据: %+v", seenData)
	}
	// 回调可读取数据，但数据 copy 隔离调用方 map 不被回调写入。
	vMut := validate.New(validate.WithRule("mutate", func(c context.Context, value any, param string, data map[string]any) error {
		data["mutated"] = true
		return nil
	}))
	in := map[string]any{"name": "x"}
	if err := vMut.ValidateMap(context.Background(), map[string]string{"name": "mutate"}, in); err != nil {
		t.Fatalf("mutate 规则应通过: %v", err)
	}
	if _, exists := in["mutated"]; exists {
		t.Fatalf("回调不应污染调用方 data: %+v", in)
	}
	// 消息占位符 :1/:rule 与 rule 级键。
	vMsg := validate.New(
		validate.WithRule("myRule", func(c context.Context, value any, param string, data map[string]any) error {
			return errors.New("raw")
		}),
		validate.WithMessages(map[string]string{
			"myRule":      ":attribute 必须符合 :rule（首参 :1）",
			"name.myRule": "名称 :rule 不合法",
		}),
	)
	ve := asVErr(t, vMsg.ValidateMap(ctx, map[string]string{"name": "myRule:users,name"}, map[string]any{"name": "tom"}))
	if ve.Fields[0].Rule != "myRule" || ve.Fields[0].Message != "名称 users,name 不合法" {
		t.Fatalf("field.rule 消息不符: %+v", ve.Fields)
	}
	ve = asVErr(t, vMsg.ValidateMap(ctx, map[string]string{"other": "myRule:abc"}, map[string]any{"other": "tom"}))
	if ve.Fields[0].Message != "other 必须符合 abc（首参 abc）" {
		t.Fatalf("rule 级占位符消息不符: %+v", ve.Fields)
	}
}

func TestValidatorUniqueAndRequireCallback(t *testing.T) {
	// unique：应用层闭包注入模拟数据库；validate 不依赖 database/orm。
	taken := map[string]bool{"taken@example.com": true}
	var uniqueCalls atomic.Int32
	v := validate.New(
		validate.WithRule("unique", func(ctx context.Context, value any, param string, data map[string]any) error {
			uniqueCalls.Add(1)
			if param != "users,email" {
				return errors.New("unique 参数不符: " + param)
			}
			if tbl, ok := data["Table"]; ok && tbl != "users" {
				return errors.New("unique 未收到字段数据")
			}
			s, _ := value.(string)
			if taken[s] {
				return errors.New("邮箱已存在")
			}
			return nil
		}),
		validate.WithRule("requireCallback", func(ctx context.Context, value any, param string, data map[string]any) error {
			if param != "mode" {
				return errors.New("requireCallback 参数不符: " + param)
			}
			if data["Mode"] == "email" && value == "" {
				return errors.New("联系方式不能为空")
			}
			return nil
		}),
	)
	type userReq struct {
		Table   string `json:"-"`
		Email   string `json:"email" tp:"require|email|unique:users,email"`
		Mode    string `json:"mode" tp:"require"`
		Contact string `json:"contact" tp:"requireCallback:mode"`
	}
	ok := userReq{Table: "users", Email: "new@example.com", Mode: "phone"}
	if err := v.Struct(ok); err != nil {
		t.Fatalf("合法输入不应失败: %v", err)
	}
	bad := userReq{Table: "users", Email: "taken@example.com", Mode: "email"}
	ve := asVErr(t, v.Struct(bad))
	got := map[string]validate.FieldError{}
	for _, f := range ve.Fields {
		got[f.Field] = f
	}
	if got["email"].Rule != "unique" || got["email"].Message != "邮箱已存在" {
		t.Fatalf("unique 失败字段不符: %+v", ve.Fields)
	}
	if got["contact"].Rule != "requireCallback" || got["contact"].Message != "联系方式不能为空" {
		t.Fatalf("requireCallback 失败字段不符（空值不应跳过）: %+v", ve.Fields)
	}
	if uniqueCalls.Load() != 2 {
		t.Fatalf("unique 调用次数 = %d，期望 2", uniqueCalls.Load())
	}
	// 普通规则遇空值跳过；requireCallback 在空值仍执行（上面已证）。
	if err := v.Struct(userReq{Table: "users", Email: "", Mode: "phone"}); err != nil {
		// Email 有 require 仍报错，验证 unique 未在空值执行（replace require 单独验证）。
		ve2 := asVErr(t, err)
		for _, f := range ve2.Fields {
			if f.Rule == "unique" {
				t.Fatalf("空值不应执行 unique: %+v", ve2.Fields)
			}
		}
	}
	// ValidateMap 同样支持注入规则。
	ve = asVErr(t, v.ValidateMap(context.Background(),
		map[string]string{"email": "unique:users,email"},
		map[string]any{"email": "taken@example.com"}))
	if ve.Len() != 1 || ve.Fields[0].Rule != "unique" || ve.Fields[0].Message != "邮箱已存在" {
		t.Fatalf("ValidateMap unique 不符: %+v", ve.Fields)
	}
}

func TestValidatorRuleErrorPropagation(t *testing.T) {
	boom := errs.NewError("db.connection_failed", "数据库连接失败")
	vErr := validate.New(validate.WithRule("unique", func(ctx context.Context, value any, param string, data map[string]any) error {
		return boom
	}))
	err := vErr.ValidateMap(context.Background(),
		map[string]string{"email": "unique:users,email"},
		map[string]any{"email": "a@b.com"})
	if err == nil {
		t.Fatal("系统错误应向上传播")
	}
	var ve *validate.Errors
	if errors.As(err, &ve) {
		t.Fatalf("系统错误不应包装为字段校验错误: %+v", ve)
	}
	if !errors.Is(err, boom) {
		t.Fatalf("应可 errors.Is 识别原始 *errs.Error: %T %v", err, err)
	}
	// Struct 路径同样传播 *errs.Error。
	type req struct {
		Email string `json:"email" tp:"unique:users,email"`
	}
	err = vErr.Struct(req{Email: "a@b.com"})
	if err == nil || errors.As(err, &ve) || !errors.Is(err, boom) {
		t.Fatalf("Struct 系统错误传播不符: %T %v", err, err)
	}
	// 取消的 ctx 直接传播 context.Canceled，不调用回调。
	var calls atomic.Int32
	vCancel := validate.New(validate.WithRule("myRule", func(ctx context.Context, value any, param string, data map[string]any) error {
		calls.Add(1)
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = vCancel.ValidateMap(ctx, map[string]string{"name": "myRule"}, map[string]any{"name": "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消 ctx 应返回 context.Canceled: %T %v", err, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("ctx 已取消不应调用 RuleFunc，实际 %d 次", calls.Load())
	}
	// 回调返回 ctx.Err() 同样传播，而不是字段错误。
	vCtxErr := validate.New(validate.WithRule("myRule", func(ctx context.Context, value any, param string, data map[string]any) error {
		return ctx.Err()
	}))
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	err = vCtxErr.ValidateMap(ctx2, map[string]string{"name": "myRule"}, map[string]any{"name": "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应传播回调 ctx.Err(): %T %v", err, err)
	}
}

func TestValidatorValidateTagMessagesAndDefaultIsolation(t *testing.T) {
	type req struct {
		Username string `json:"username" validate:"required,min=3" tp:"require|min:1"`
		Email    string `json:"email" validate:"required,email"`
	}
	v := validate.New(validate.WithMessages(map[string]string{
		"username.min": "用户名至少 :1 位",
		"required":     ":attribute 必填",
	}))
	ve := asVErr(t, v.Struct(req{Username: "ab", Email: ""}))
	got := map[string]validate.FieldError{}
	for _, f := range ve.Fields {
		got[f.Field] = f
	}
	if got["username"].Message != "用户名至少 3 位" {
		t.Fatalf("validate 标签字段级消息不符: %+v", ve.Fields)
	}
	if got["email"].Rule != "required" || got["email"].Message != "email 必填" {
		t.Fatalf("validate 标签规则级消息不符: %+v", ve.Fields)
	}
	// 实例消息不影响包级默认实例。
	veDefault := asVErr(t, validate.Struct(req{Username: "ab", Email: ""}))
	for _, f := range veDefault.Fields {
		if f.Field == "username" && f.Message != "username 长度不能小于 3" {
			t.Fatalf("包级默认消息被实例污染: %+v", f)
		}
		if f.Field == "email" && f.Message != "email 不能为空" {
			t.Fatalf("包级默认消息被实例污染: %+v", f)
		}
	}
	// validate 优先于 tp：tp min:1 不生效，仅报 validate min=3。
	if veDefault.Len() != 2 {
		t.Fatalf("validate 优先不符: %+v", veDefault.Fields)
	}
	// 自定义规则仅注册在实例内：未注册实例/包级默认均不可静默跳过。
	type withUnique struct {
		Email string `json:"email" tp:"unique:users,email"`
	}
	if _, err := validate.FromRulesE(map[string]string{"email": "unique:users,email"}); err == nil || !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("FromRulesE 未注入 unique 应返回 invalid_argument: %T %v", err, err)
	}
	err := validate.New().ValidateMap(context.Background(),
		map[string]string{"email": "unique:users,email"},
		map[string]any{"email": "a@b.com"})
	if err == nil || !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未注入实例应返回 invalid_argument: %T %v", err, err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("默认实例 Struct 遇到未注入 unique 应按静态配置错误 fail-fast panic")
			}
		}()
		_ = validate.Struct(withUnique{Email: "a@b.com"})
	}()
}

func TestValidatorOptionPanicsAndNilReceiver(t *testing.T) {
	noop := func(ctx context.Context, value any, param string, data map[string]any) error { return nil }
	cases := []struct {
		name string
		fn   func()
	}{
		{"empty name", func() { validate.New(validate.WithRule("", noop)) }},
		{"space name", func() { validate.New(validate.WithRule("my rule", noop)) }},
		{"pipe name", func() { validate.New(validate.WithRule("a|b", noop)) }},
		{"colon name", func() { validate.New(validate.WithRule("a:b", noop)) }},
		{"builtin", func() { validate.New(validate.WithRule("MIN", noop)) }},
		{"builtin alias", func() { validate.New(validate.WithRule("required", noop)) }},
		{"nil fn", func() { validate.New(validate.WithRule("unique", nil)) }},
		{"duplicate", func() {
			validate.New(validate.WithRule("unique", noop), validate.WithRule("UNIQUE", noop))
		}},
		{"nil Struct receiver", func() {
			var v *validate.Validator
			_ = v.Struct(struct{}{})
		}},
		{"nil ValidateMap receiver", func() {
			var v *validate.Validator
			_ = v.ValidateMap(context.Background(), nil, nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("应 panic（显式配置错误）")
				}
			}()
			tc.fn()
		})
	}
}

func TestValidatorConcurrentIsolation(t *testing.T) {
	allow := validate.New(
		validate.WithRule("verdict", func(ctx context.Context, value any, param string, data map[string]any) error {
			return nil
		}),
		validate.WithMessages(map[string]string{"verdict": "allow"}),
	)
	deny := validate.New(
		validate.WithRule("verdict", func(ctx context.Context, value any, param string, data map[string]any) error {
			return errors.New("deny")
		}),
		validate.WithMessages(map[string]string{"verdict": "deny msg"}),
	)
	rules := map[string]string{"name": "verdict:x"}
	data := map[string]any{"name": "tom"}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if err := allow.ValidateMap(context.Background(), rules, data); err != nil {
					t.Errorf("allow 实例不应失败: %v", err)
					return
				}
				err := deny.ValidateMap(context.Background(), rules, data)
				var ve *validate.Errors
				if !errors.As(err, &ve) || ve.Len() != 1 || ve.Fields[0].Message != "deny msg" {
					t.Errorf("deny 实例结果不符: %v", err)
					return
				}
				// 未注册规则的新实例不受其他实例影响。
				if err := validate.New().ValidateMap(context.Background(), rules, data); err == nil || !errors.Is(err, errs.ErrInvalid) {
					t.Errorf("新实例不应继承自定义规则: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
