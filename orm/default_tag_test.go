package orm_test

import (
	"context"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type defaultTagModel struct {
	orm.Model
	Name    string `db:"name"`
	Status  int    `db:"status"  default:"1"`
	Enabled bool   `db:"enabled" default:"true"`
}

func (defaultTagModel) TableName() string { return "default_tag_model" }

type allDefaultModel struct {
	ID     int64 `db:"id"`
	Status int   `db:"status" default:"1"`
}

func (allDefaultModel) TableName() string { return "all_default_model" }

// R-05：Create 对带 default 标签的零值列省略，由 DB DEFAULT 生效，并通过 RETURNING 回填模型。
func TestCreateSkipsZeroDefaultTaggedColumns(t *testing.T) {
	var gotArgsLen int
	fe := &fakeExec{queryFn: func(_ string, args []any) (database.Rows, error) {
		gotArgsLen = len(args)
		return rowsOf([]string{"id", "status", "enabled"}, [][]any{{int64(42), int32(1), true}}), nil
	}}
	m := &defaultTagModel{Name: "alice"}
	if err := orm.New[defaultTagModel](fe).Create(context.Background(), m); err != nil {
		t.Fatalf("Create: %v", err)
	}
	sql := fe.querySQL[0]
	insertPart, _, _ := strings.Cut(sql, "RETURNING")
	if strings.Contains(insertPart, `"status"`) || strings.Contains(insertPart, `"enabled"`) {
		t.Fatalf("零值 default 列不应进入 INSERT: %s", sql)
	}
	if !strings.Contains(sql, `RETURNING "id", "status", "enabled"`) {
		t.Fatalf("RETURNING 应回填默认列: %s", sql)
	}
	if gotArgsLen != 3 {
		t.Fatalf("INSERT 参数应为 created_at/updated_at/name 共 3 个，实际 %d", gotArgsLen)
	}
	if m.ID != 42 || m.Status != 1 || !m.Enabled {
		t.Fatalf("默认列应回填模型: %+v", m)
	}
}

func TestCreateWritesNonZeroDefaultTaggedColumns(t *testing.T) {
	fe := &fakeExec{queryFn: func(_ string, _ []any) (database.Rows, error) {
		return rowsOf([]string{"id", "status", "enabled"}, [][]any{{int64(43), int32(5), true}}), nil
	}}
	m := &defaultTagModel{Name: "bob", Status: 5, Enabled: true}
	if err := orm.New[defaultTagModel](fe).Create(context.Background(), m); err != nil {
		t.Fatalf("Create: %v", err)
	}
	insertPart, _, _ := strings.Cut(fe.querySQL[0], "RETURNING")
	if !strings.Contains(insertPart, `"status"`) || !strings.Contains(insertPart, `"enabled"`) {
		t.Fatalf("非零 default 列应写入 INSERT: %s", fe.querySQL[0])
	}
	if m.Status != 5 || !m.Enabled {
		t.Fatalf("模型值不符: %+v", m)
	}
}

func TestCreateAllDefaultColumnsOmitted(t *testing.T) {
	fe := &fakeExec{}
	repo := orm.New[defaultTagModel](fe)
	if _, err := repo.CreateAll(context.Background(), []*defaultTagModel{
		{Name: "a"}, {Name: "b", Status: 0, Enabled: false},
	}); err != nil {
		t.Fatalf("CreateAll: %v", err)
	}
	insertPart, _, _ := strings.Cut(fe.execSQL[0], "RETURNING")
	if strings.Contains(insertPart, `"status"`) || strings.Contains(insertPart, `"enabled"`) {
		t.Fatalf("全部行均为零值的 default 列应省略: %s", fe.execSQL[0])
	}
}

func TestSaveUpdateStillWritesZeroDefaultTaggedColumns(t *testing.T) {
	fe := &fakeExec{}
	m := &defaultTagModel{Name: "alice", Status: 0, Enabled: false}
	m.ID = 42
	if err := orm.New[defaultTagModel](fe).Save(context.Background(), m); err != nil {
		t.Fatalf("Save: %v", err)
	}
	sql := fe.execSQL[0]
	if !strings.Contains(sql, `"status" =`) || !strings.Contains(sql, `"enabled" =`) {
		t.Fatalf("Save 更新路径应写零值 default 列（可显式清零）: %s", sql)
	}
}

func TestCreateDEFAULTVALUESWhenAllColumnsDefault(t *testing.T) {
	fe := &fakeExec{queryFn: func(_ string, _ []any) (database.Rows, error) {
		return rowsOf([]string{"id", "status"}, [][]any{{int64(7), int32(1)}}), nil
	}}
	m := &allDefaultModel{}
	if err := orm.New[allDefaultModel](fe).Create(context.Background(), m); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.Contains(fe.querySQL[0], `INSERT INTO "all_default_model" DEFAULT VALUES RETURNING "id", "status"`) {
		t.Fatalf("无显式列时应用 DEFAULT VALUES: %s", fe.querySQL[0])
	}
	if m.ID != 7 || m.Status != 1 {
		t.Fatalf("回填不符: %+v", m)
	}
}
