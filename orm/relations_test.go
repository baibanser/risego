package orm_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

type RelUser struct {
	orm.Model
	Username string      `db:"username"`
	Posts    []RelPost   `db:"-"`
	Profile  *RelProfile `db:"-"`
	Tags     []RelTag    `db:"-"`
}

type RelPost struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

type RelProfile struct {
	orm.Model
	UserID int64  `db:"user_id"`
	Bio    string `db:"bio"`
}

type RelTag struct {
	orm.Model
	Name string `db:"name"`
}

type RelPostAuthor struct {
	orm.Model
	UserID int64    `db:"user_id"`
	Title  string   `db:"title"`
	Author *RelUser `db:"-"`
}

type RelCodeUser struct {
	orm.UUIDModel
	Username string        `db:"username"`
	Posts    []RelCodePost `db:"-"`
	Profile  *RelCodeUser  `db:"-"`
	Owner    *RelCodeUser  `db:"-"`
	Tags     []RelCodeTag  `db:"-"`
}

type RelCodePost struct {
	orm.Model
	UserID string       `db:"user_id"`
	Title  string       `db:"title"`
	Author *RelCodeUser `db:"-"`
	Owner  *RelCodeUser `db:"-"`
}

type RelCodeTag struct {
	orm.UUIDModel
	Name string `db:"name"`
}

func TestDeclarativeRelationsAndAutoPreload(t *testing.T) {
	ctx := context.Background()
	parentFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_user"`):
			return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "alice"}, {int64(2), "bob"}}), nil
		case strings.Contains(sql, `FROM "rel_post"`):
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(10), int64(1), "p1"}}), nil
		case strings.Contains(sql, `FROM "rel_profile"`):
			return rowsOf([]string{"id", "user_id", "bio"}, [][]any{{int64(20), int64(2), "bio"}}), nil
		case strings.Contains(sql, `FROM "rel_user_tag"`):
			return rowsOf([]string{"__p", "__c"}, [][]any{{int64(1), int64(30)}}), nil
		case strings.Contains(sql, `FROM "rel_tag"`):
			return rowsOf([]string{"id", "name"}, [][]any{{int64(30), "go"}}), nil
		default:
			t.Fatalf("意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	childFe := &fakeExec{}
	postRepo := orm.New[RelPost](childFe)
	profileRepo := orm.New[RelProfile](childFe)
	tagRepo := orm.New[RelTag](childFe)
	var preloadSawPosts bool
	userRepo := orm.New[RelUser](parentFe,
		orm.WithAutoPreload[RelUser](),
		orm.WithPreloader[RelUser]("check_posts", func(_ context.Context, _ *orm.Repository[RelUser], list []RelUser) error {
			preloadSawPosts = len(list) > 0 && len(list[0].Posts) == 1
			return nil
		}),
		orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo),
		orm.WithHasOne[RelUser, RelProfile]("Profile", "ID", "user_id", profileRepo),
		orm.WithManyToMany[RelUser, RelTag]("Tags", "ID", "rel_user_tag", "user_id", "tag_id", tagRepo),
	)
	got, err := userRepo.Query(ctx).NoLimit().With("check_posts").Get(ctx)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("父行映射不符: %+v", got)
	}
	if len(got[0].Posts) != 1 || got[0].Posts[0].Title != "p1" {
		t.Fatalf("HasMany 赋值不符: %+v", got[0].Posts)
	}
	if got[1].Posts == nil || len(got[1].Posts) != 0 {
		t.Fatalf("无关联 HasMany 应为空非 nil 切片: %#v", got[1].Posts)
	}
	if got[0].Profile != nil || got[1].Profile == nil || got[1].Profile.Bio != "bio" {
		t.Fatalf("HasOne 赋值不符: %+v / %+v", got[0].Profile, got[1].Profile)
	}
	if len(got[0].Tags) != 1 || got[0].Tags[0].Name != "go" || got[1].Tags == nil || len(got[1].Tags) != 0 {
		t.Fatalf("ManyToMany 赋值不符: %+v / %+v", got[0].Tags, got[1].Tags)
	}
	if !preloadSawPosts {
		t.Fatal("自动关系应先于命名预加载器执行")
	}
	if len(childFe.querySQL) != 0 {
		t.Fatalf("关系子查询应重绑父执行器而非子仓储原执行器: %v", childFe.querySQL)
	}

	// 默认关闭自动预加载；显式 Preload 才加载；Builder 开关可覆盖
	offFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, `FROM "rel_user"`) {
			return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "alice"}}), nil
		}
		if strings.Contains(sql, `FROM "rel_post"`) {
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(10), int64(1), "p1"}}), nil
		}
		return emptyPGRows{}, nil
	}}
	offRepo := orm.New[RelUser](offFe,
		orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", orm.New[RelPost](&fakeExec{})),
	)
	gotOff, err := offRepo.Query(ctx).NoLimit().Get(ctx)
	if err != nil || len(gotOff) != 1 || len(gotOff[0].Posts) != 0 {
		t.Fatalf("默认不应自动加载关系: %+v err=%v", gotOff, err)
	}
	if len(offFe.querySQL) != 1 {
		t.Fatalf("默认只应执行父查询: %v", offFe.querySQL)
	}
	gotPre, err := offRepo.Query(ctx).NoLimit().Preload("Posts").Get(ctx)
	if err != nil || len(gotPre[0].Posts) != 1 {
		t.Fatalf("显式 Preload 应加载关系: %+v err=%v", gotPre, err)
	}
	gotDisable, err := userRepo.Query(ctx).NoLimit().WithoutAutoPreload().Get(ctx)
	if err != nil || len(gotDisable[0].Posts) != 0 {
		t.Fatalf("WithoutAutoPreload 应关闭自动关系: %+v err=%v", gotDisable, err)
	}
	gotEnable, err := offRepo.Query(ctx).NoLimit().WithAutoPreload().Get(ctx)
	if err != nil || len(gotEnable[0].Posts) != 1 {
		t.Fatalf("WithAutoPreload 应开启自动关系: %+v err=%v", gotEnable, err)
	}
}

func TestRelationBelongsToAndStringKeys(t *testing.T) {
	ctx := context.Background()
	authorFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_post_author"`):
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(1), int64(100), "post"}}), nil
		case strings.Contains(sql, `FROM "rel_user"`):
			return rowsOf([]string{"id", "username"}, [][]any{{int64(100), "alice"}}), nil
		default:
			t.Fatalf("BelongsTo 意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	userRepo := orm.New[RelUser](&fakeExec{})
	postRepo := orm.New[RelPostAuthor](authorFe,
		orm.WithBelongsTo[RelPostAuthor, RelUser]("Author", "UserID", "id", userRepo),
	)
	got, err := postRepo.Query(ctx).NoLimit().Preload("Author").Get(ctx)
	if err != nil || len(got) != 1 || got[0].Author == nil || got[0].Author.ID != 100 {
		t.Fatalf("BelongsTo 自动赋值不符: %+v err=%v", got, err)
	}

	// string / UUID 键关系走 *Str 加载器
	codeUserFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_code_user"`):
			return rowsOf([]string{"id", "username"}, [][]any{{"uuid-1", "alice"}}), nil
		case strings.Contains(sql, `FROM "rel_code_post"`):
			if len(args) != 1 || args[0] != "uuid-1" {
				t.Fatalf("string 键参数不符: %#v", args)
			}
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(1), "uuid-1", "p"}}), nil
		default:
			t.Fatalf("意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	codeRepo := orm.New[RelCodeUser](codeUserFe,
		orm.WithUUIDPK[RelCodeUser](),
		orm.WithAutoPreload[RelCodeUser](),
		orm.WithHasMany[RelCodeUser, RelCodePost]("Posts", "ID", "user_id", orm.New[RelCodePost](&fakeExec{})),
	)
	gotCode, err := codeRepo.Query(ctx).NoLimit().Get(ctx)
	if err != nil || len(gotCode) != 1 || len(gotCode[0].Posts) != 1 || gotCode[0].Posts[0].Title != "p" {
		t.Fatalf("string 键关系加载不符: %+v err=%v", gotCode, err)
	}
}

func TestRelationValidationAndErrors(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{queryFn: func(string, []any) (database.Rows, error) {
		return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "alice"}}), nil
	}}
	postRepo := orm.New[RelPost](fe)

	// 构造期校验（panic invalid_argument）
	guard := func(name string, fn func()) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil {
				t.Fatalf("%s: 应 panic", name)
			}
			var e *errs.Error
			if !errors.As(errOrPanic(r), &e) || e.Code != "invalid_argument" {
				t.Fatalf("%s: 应为 invalid_argument，实际 %v", name, r)
			}
		}()
		fn()
	}
	guard("missing-field", func() {
		orm.New[RelUser](fe, orm.WithHasMany[RelUser, RelPost]("Missing", "ID", "user_id", postRepo))
	})
	guard("missing-db-dash", func() {
		type Bad struct {
			orm.Model
			Posts []RelPost `db:"posts"`
		}
		orm.New[Bad](fe, orm.WithHasMany[Bad, RelPost]("Posts", "ID", "user_id", postRepo))
	})
	guard("wrong-field-type", func() {
		type Bad struct {
			orm.Model
			Posts *RelPost `db:"-"`
		}
		orm.New[Bad](fe, orm.WithHasMany[Bad, RelPost]("Posts", "ID", "user_id", postRepo))
	})
	guard("nil-child", func() {
		orm.New[RelUser](fe, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", nil))
	})
	guard("nil-belongs-to-child", func() {
		orm.New[RelPostAuthor](fe, orm.WithBelongsTo[RelPostAuthor, RelUser]("Author", "UserID", "id", nil))
	})
	guard("nil-m2m-child", func() {
		orm.New[RelUser](fe, orm.WithManyToMany[RelUser, RelTag]("Tags", "ID", "rel_user_tag", "user_id", "tag_id", nil))
	})
	guard("bad-parent-key", func() {
		type Bad struct {
			orm.Model
			Code  string    `db:"code"`
			Posts []RelPost `db:"-"`
		}
		orm.New[Bad](fe, orm.WithHasMany[Bad, RelPost]("Posts", "MissingKey", "user_id", postRepo))
	})
	guard("uint-key", func() {
		type Bad struct {
			ID    uint      `db:"id"`
			Posts []RelPost `db:"-"`
		}
		orm.New[Bad](fe, orm.WithHasMany[Bad, RelPost]("Posts", "ID", "user_id", postRepo))
	})
	guard("missing-child-col", func() {
		orm.New[RelUser](fe, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "nope", postRepo))
	})
	guard("duplicate-relation", func() {
		orm.New[RelUser](fe,
			orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo),
			orm.WithHasOne[RelUser, RelPost]("Posts", "ID", "user_id", postRepo),
		)
	})
	guard("bad-m2m-table", func() {
		orm.New[RelUser](fe, orm.WithManyToMany[RelUser, RelTag]("Tags", "ID", "bad;table", "user_id", "tag_id", orm.New[RelTag](&fakeExec{})))
	})

	// 运行期：未声明关系/未注册 With、空结果校验、First 无行错误优先级、投影保护
	repo := orm.New[RelUser](fe, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo))
	if _, err := repo.Query(ctx).NoLimit().WhereNull("deleted_at").WhereNotExists(
		database.NewQueryBuilder("rel_post").Where("id", 1).NoLimit(),
	).Get(ctx); err != nil {
		t.Fatalf("WhereNull/WhereNotExists 透传执行: %v", err)
	}
	if _, err := repo.Query(ctx).NoLimit().Preload("Nope").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未声明关系应 invalid: %v", err)
	}
	if _, err := repo.Query(ctx).NoLimit().With("Nope").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("未注册预加载器应 invalid: %v", err)
	}
	if _, err := repo.Query(ctx).NoLimit().Preload("Posts").Field("id").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("自定义投影应拒绝关系加载: %v", err)
	}
	emptyFe := &fakeExec{}
	emptyRepo := orm.New[RelUser](emptyFe, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo))
	if _, err := emptyRepo.Query(ctx).NoLimit().Preload("Nope").Get(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("空结果也应校验关系名: %v", err)
	}
	if _, err := emptyRepo.Query(ctx).NoLimit().With("Nope").First(ctx); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("First 无行应优先返回未注册错误: %v", err)
	}
	if _, err := emptyRepo.Query(ctx).NoLimit().First(ctx); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("无 With 无行应 ErrNotFound: %v", err)
	}
	// 关系加载查询错误传播
	errFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		if strings.Contains(sql, `FROM "rel_user"`) {
			return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "alice"}}), nil
		}
		return nil, errors.New("child boom")
	}}
	errRepo := orm.New[RelUser](errFe, orm.WithAutoPreload[RelUser](),
		orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo))
	if _, err := errRepo.Query(ctx).NoLimit().Get(ctx); err == nil {
		t.Fatal("关系加载错误应传播")
	}
}

// 辅助：把 recover 值转为 error（应对 panic 为 error 的情况）。
func errOrPanic(v any) error {
	if err, ok := v.(error); ok {
		return err
	}
	return errors.New("non-error panic")
}

func TestRelationNestedAutoDisabled(t *testing.T) {
	ctx := context.Background()
	var childQueries int
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_post_author"`):
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(1), int64(1), "p"}}), nil
		case strings.Contains(sql, `FROM "rel_user"`):
			childQueries++
			return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "alice"}}), nil
		default:
			t.Fatalf("意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	userRepo := orm.New[RelUser](fe, orm.WithAutoPreload[RelUser]())
	postRepo := orm.New[RelPostAuthor](fe,
		orm.WithAutoPreload[RelPostAuthor](),
		orm.WithBelongsTo[RelPostAuthor, RelUser]("Author", "UserID", "id", userRepo),
	)
	got, err := postRepo.Query(ctx).NoLimit().Get(ctx)
	if err != nil || len(got) != 1 || got[0].Author == nil || got[0].Author.ID != 1 {
		t.Fatalf("BelongsTo 自动加载失败: %+v err=%v", got, err)
	}
	if got[0].Author.Posts != nil {
		t.Fatalf("子仓储自动关系不应级联加载: %+v", got[0].Author.Posts)
	}
	_ = childQueries
	// 确保类型断言/字段反射赋值正确
	if reflect.TypeOf(got[0].Author) != reflect.TypeOf(&RelUser{}) {
		t.Fatal("关系字段类型异常")
	}
}

func TestStringPointerRelationsAndManyToMany(t *testing.T) {
	ctx := context.Background()
	fe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_code_post"`):
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(1), "uuid-1", "p"}}), nil
		case strings.Contains(sql, `FROM "rel_code_user"`):
			return rowsOf([]string{"id", "username"}, [][]any{{"uuid-1", "alice"}}), nil
		default:
			t.Fatalf("string 指针关系意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	userRepo := orm.New[RelCodeUser](fe, orm.WithUUIDPK[RelCodeUser]())
	postRepo := orm.New[RelCodePost](fe,
		orm.WithBelongsTo[RelCodePost, RelCodeUser]("Author", "UserID", "id", userRepo),
		orm.WithHasOne[RelCodePost, RelCodeUser]("Owner", "UserID", "id", userRepo),
	)
	got, err := postRepo.Query(ctx).NoLimit().Preload("Author").Preload("Owner").Get(ctx)
	if err != nil || len(got) != 1 || got[0].Author == nil || got[0].Author.Username != "alice" || got[0].Owner == nil {
		t.Fatalf("string BelongsTo/HasOne 加载不符: %+v err=%v", got, err)
	}

	// string UUID ManyToMany 路径
	m2mFe := &fakeExec{queryFn: func(sql string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sql, `FROM "rel_code_user"`):
			return rowsOf([]string{"id", "username"}, [][]any{{"uuid-1", "alice"}}), nil
		case strings.Contains(sql, `FROM "rel_code_user_tag"`):
			if len(args) != 1 || args[0] != "uuid-1" {
				t.Fatalf("string M2M 中间表参数不符: %#v", args)
			}
			return rowsOf([]string{"__p", "__c"}, [][]any{{"uuid-1", "tag-1"}}), nil
		case strings.Contains(sql, `FROM "rel_code_tag"`):
			return rowsOf([]string{"id", "name"}, [][]any{{"tag-1", "go"}}), nil
		default:
			t.Fatalf("string M2M 意外 SQL: %s", sql)
			return nil, nil
		}
	}}
	tagRepo := orm.New[RelCodeTag](m2mFe, orm.WithUUIDPK[RelCodeTag]())
	codeRepo := orm.New[RelCodeUser](m2mFe,
		orm.WithUUIDPK[RelCodeUser](),
		orm.WithManyToMany[RelCodeUser, RelCodeTag]("Tags", "ID", "rel_code_user_tag", "user_id", "tag_id", tagRepo),
	)
	tagged, err := codeRepo.Query(ctx).NoLimit().Preload("Tags").Get(ctx)
	if err != nil || len(tagged) != 1 || len(tagged[0].Tags) != 1 || tagged[0].Tags[0].Name != "go" {
		t.Fatalf("string M2M 赋值不符: %+v err=%v", tagged, err)
	}
}
