package orm_test

import (
	"strings"
	"testing"

	"github.com/baibanser/risego/orm"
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
