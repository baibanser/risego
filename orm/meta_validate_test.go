package orm_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/orm"
)

// CORE-007：非法模型元数据必须在构造期 panic（程序员错误尽早暴露，
// 与缺主键/D18 float 的既有惯例一致），错误信息清晰，不得静默覆盖。
func metaPanicMsg(t *testing.T, fn func()) (msg string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			if err, ok := r.(error); ok {
				msg = err.Error()
			} else {
				msg = "non-error panic"
			}
		}
	}()
	fn()
	return msg
}

func TestMetaDuplicateColumnPanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[dupColModel](&fakeExec{}) })
	if !strings.Contains(msg, "重复定义") {
		t.Fatalf("重复列名应报清晰错误: %q", msg)
	}
}

func TestMetaIllegalColumnPanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[badColModel](&fakeExec{}) })
	if !strings.Contains(msg, "非法") {
		t.Fatalf("非法列名应报清晰错误: %q", msg)
	}
}

func TestMetaIllegalTablePanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[illegalTable](&fakeExec{}) })
	if !strings.Contains(msg, "非法") {
		t.Fatalf("非法表名应报清晰错误: %q", msg)
	}
}

func TestMetaEmbeddedConflictPanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[embeddedConflict](&fakeExec{}) })
	if !strings.Contains(msg, "重复定义") {
		t.Fatalf("嵌入结构体列冲突应报清晰错误: %q", msg)
	}
}

// CORE-007：解析失败不写入缓存（连续两次构造均失败）；正常嵌入 Model 不受影响。
func TestMetaValidationNoCachePollution(t *testing.T) {
	for i := 0; i < 2; i++ {
		msg := metaPanicMsg(t, func() { _ = orm.New[badColModel](&fakeExec{}) })
		if msg == "" {
			t.Fatalf("第 %d 次构造应失败", i+1)
		}
	}
	if msg := metaPanicMsg(t, func() { _ = orm.New[normModel](&fakeExec{}) }); msg != "" {
		t.Fatalf("正常模型不应受影响: %s", msg)
	}
}

// 回归 ORM-005：嵌入深度超过两层应在构造期报错，而非静默忽略深层字段。
func TestMetaDeepEmbeddedPanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[deepEmbeddedModel](&fakeExec{}) })
	if !strings.Contains(msg, "层级过深") {
		t.Fatalf("三层嵌入应报清晰错误: %q", msg)
	}
	// 直接嵌入 orm.Model 的正常模型不受影响。
	if msg := metaPanicMsg(t, func() { _ = orm.New[normModel](&fakeExec{}) }); msg != "" {
		t.Fatalf("正常模型不应受影响: %s", msg)
	}
}

type DeepEmbeddedLevel3 struct {
	DeepField string `db:"deep_field"`
}

type DeepEmbeddedLevel2 struct {
	DeepEmbeddedLevel3
}

type DeepEmbeddedLevel1 struct {
	DeepEmbeddedLevel2
}

type deepEmbeddedModel struct {
	orm.Model
	DeepEmbeddedLevel1
}

type dupColModel struct {
	orm.Model
	A string `db:"name"`
	B string `db:"name"` // 重复列名
}

type badColModel struct {
	orm.Model
	Note string `db:"col;drop"` // 非法列名
}

type illegalTable struct {
	orm.Model
}

func (illegalTable) TableName() string { return "evil-table" }

type EmbeddedInner struct {
	ID int64 `db:"id"` // 与 Model.ID 冲突（展平后）
}

type embeddedConflict struct {
	orm.Model
	EmbeddedInner // 匿名嵌入无 db 标签 → 展平 → 列 id 重复
}

type normModel struct {
	orm.Model
	Username string `db:"username"`
}

// ---- Q5：先映射后校验 + 参数校验 + 时间戳列类型守卫 ----

// pathBModel Q5 核心回归场景（审查文档复现）：普通字段 db:"created" 声明在
// 嵌入 Model 之前，WithTimestampColumns("created","updated") 把 Model.CreatedAt
// 替换为 "created"——修复前替换后二次写入无查重，静默覆盖 Nickname 映射、
// cols 出现重复列（INSERT 列重复）；修复后构造期报「重复定义」。
type pathBModel struct {
	orm.Model
	Nickname string `db:"created"`
}

func TestMetaTimestampReplacementConflictPanics(t *testing.T) {
	msg := metaPanicMsg(t, func() {
		_ = orm.New[pathBModel](&fakeExec{},
			orm.WithTimestampColumns[pathBModel]("created", "updated"))
	})
	if !strings.Contains(msg, "重复定义") {
		t.Fatalf("时间戳列替换后的冲突应报清晰错误（Q5）: %q", msg)
	}
}

func TestMetaIllegalColumnOptionPanics(t *testing.T) {
	msg := metaPanicMsg(t, func() {
		_ = orm.New[normModel](&fakeExec{},
			orm.WithTimestampColumns[normModel]("created;x", "updated"))
	})
	if !strings.Contains(msg, "非法") {
		t.Fatalf("覆盖参数含非法标识符应报清晰错误（Q5）: %q", msg)
	}
	msg2 := metaPanicMsg(t, func() {
		_ = orm.New[normModel](&fakeExec{}, orm.WithDeletedAtColumn[normModel]("drop;"))
	})
	if !strings.Contains(msg2, "非法") {
		t.Fatalf("deleted 覆盖参数含非法标识符应报清晰错误（Q5）: %q", msg2)
	}
}

// tsWrongTypeModel 时间戳列被非 time.Time 字段占据：修复前 createdI 静默
// 错指 string 字段、时间戳不再写入；修复后构造期报错。
// （不嵌入 orm.Model——其 CreatedAt 为 time.Time，会先触发重复定义而非类型守卫。）
type tsWrongTypeModel struct {
	ID        int64  `db:"id"`
	CreatedAt string `db:"created_at"`
}

func TestMetaTimestampColumnTypePanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[tsWrongTypeModel](&fakeExec{}) })
	if !strings.Contains(msg, "time.Time") {
		t.Fatalf("时间戳列类型不符应报清晰错误（Q5）: %q", msg)
	}
}

type pointerModel struct {
	orm.Model
	Username string `db:"username"`
}

// R-02：指针模型类型必须在构造期拒绝并提示 orm.New[T]，而不是读取行时 panic。
func TestMetaPointerModelPanics(t *testing.T) {
	for _, fn := range []func(){
		func() { _ = orm.New[*pointerModel](&fakeExec{}) },
		func() { _ = orm.New[**pointerModel](&fakeExec{}) },
	} {
		msg := metaPanicMsg(t, fn)
		if !strings.Contains(msg, "必须为结构体") || !strings.Contains(msg, "orm.New[T]") {
			t.Fatalf("指针模型类型应在构造期被拒绝并提示 orm.New[T]: %q", msg)
		}
	}
	if msg := metaPanicMsg(t, func() { _ = orm.New[pointerModel](&fakeExec{}) }); msg != "" {
		t.Fatalf("正常结构体模型不应受影响: %s", msg)
	}
}

// softDeleteWrongTypeModel 软删除列非 *time.Time：构造期报错。
type softDeleteWrongTypeModel struct {
	ID        int64     `db:"id"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	DeletedAt string    `db:"deleted_at"`
}

func TestMetaSoftDeleteColumnTypePanics(t *testing.T) {
	msg := metaPanicMsg(t, func() { _ = orm.New[softDeleteWrongTypeModel](&fakeExec{}) })
	if !strings.Contains(msg, "*time.Time") {
		t.Fatalf("软删除列类型不符应报清晰错误（Q5）: %q", msg)
	}
}
