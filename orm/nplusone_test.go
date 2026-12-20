package orm_test

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

type nPlusOneSafeExec struct {
	mu      sync.Mutex
	queries []string
}

func (s *nPlusOneSafeExec) Table(name string) *database.QueryBuilder {
	b := database.NewQueryBuilder(name)
	b.SetQuerierForTest(s)
	return b
}
func (s *nPlusOneSafeExec) Query(_ context.Context, sql string, _ ...any) (database.Rows, error) {
	s.mu.Lock()
	s.queries = append(s.queries, sql)
	s.mu.Unlock()
	return rowsOf([]string{"id", "username"}, nil), nil
}
func (s *nPlusOneSafeExec) Exec(context.Context, string, ...any) (database.Result, error) {
	return fakeORRes(0), nil
}

func TestNPlusOneTrackerRepeatedQueries(t *testing.T) {
	ctx, tracker := orm.TrackNPlusOne(context.Background(),
		orm.WithNPlusOneThreshold(3), orm.WithNPlusOneMaxArgs(2))
	fe := &fakeExec{}
	repo := orm.New[RelUser](fe)
	for i := 0; i < 4; i++ {
		if _, err := repo.Query(ctx).NoLimit().Where("id", i).Get(ctx); err != nil {
			t.Fatalf("Get: %v", err)
		}
	}
	// 不同形态查询不合并；参数值不出现在指纹中
	if _, err := repo.Query(ctx).NoLimit().Where("username", "super-secret").Get(ctx); err != nil {
		t.Fatalf("Get secret: %v", err)
	}
	report := tracker.Report()
	if report.QueryCount != 5 || len(report.Groups) != 2 {
		t.Fatalf("Report 汇总不符: %+v", report)
	}
	first := report.Groups[0]
	if first.Table != "rel_user" || first.Executions != 4 || first.MaxArgs != 1 || !first.Suspicious {
		t.Fatalf("重复单键查询应标记 Suspicious: %+v", first)
	}
	if strings.Contains(first.Fingerprint, "$1") || strings.Contains(first.Fingerprint, "super-secret") {
		t.Fatalf("指纹不应包含占位符编号/参数值: %q", first.Fingerprint)
	}
	if report.Groups[1].Suspicious || strings.Contains(report.Groups[1].Fingerprint, "super-secret") {
		t.Fatalf("少量不同参数查询不应误报/泄露参数: %+v", report.Groups[1])
	}
	// 快照隔离：后续查询不修改旧报告
	_, _ = repo.Query(ctx).NoLimit().Where("id", 9).Get(ctx)
	if len(tracker.Report().Groups) != 2 || tracker.Report().QueryCount != 6 {
		t.Fatalf("Report 快照/后续统计异常: %+v", tracker.Report())
	}
	if len(report.Groups) != 2 {
		t.Fatal("Report 快照不应被后续查询修改")
	}
	if r := tracker.Report().Groups[0].Executions; r != 5 {
		t.Fatalf("后续查询应累计同形态次数: %d", r)
	}
}

func TestNPlusOneBulkLoadNotSuspicious(t *testing.T) {
	ctx, tracker := orm.TrackNPlusOne(context.Background(),
		orm.WithNPlusOneThreshold(2), orm.WithNPlusOneMaxArgs(2))
	childRepo := orm.New[RelPost](&fakeExec{})
	parents := make([]RelUser, 501)
	for i := range parents {
		parents[i].ID = int64(i + 1)
	}
	if _, err := orm.LoadHasMany[RelUser, RelPost](ctx, childRepo, parents, "ID", "user_id"); err != nil {
		t.Fatalf("LoadHasMany: %v", err)
	}
	report := tracker.Report()
	if report.QueryCount != 2 || len(report.Groups) != 1 {
		t.Fatalf("501 键应分块 2 次查询: %+v", report)
	}
	g := report.Groups[0]
	if g.MaxArgs != 500 || g.Executions != 2 || g.Suspicious {
		t.Fatalf("批量 IN 分块不应误报 N+1: %+v", g)
	}
	if !strings.Contains(g.Fingerprint, "IN (?)") || strings.Contains(g.Fingerprint, "$") {
		t.Fatalf("IN 列表应折叠归一化: %q", g.Fingerprint)
	}

	// 父行循环单键查询应被发现
	ctx2, tracker2 := orm.TrackNPlusOne(context.Background(), orm.WithNPlusOneThreshold(3))
	childRepo2 := orm.New[RelPost](&fakeExec{})
	for i := 0; i < 4; i++ {
		one := []RelUser{{}}
		one[0].ID = int64(i + 1)
		if _, err := orm.LoadHasMany[RelUser, RelPost](ctx2, childRepo2, one, "ID", "user_id"); err != nil {
			t.Fatalf("LoadHasMany one: %v", err)
		}
	}
	if r := tracker2.Report(); len(r.Groups) != 1 || !r.Groups[0].Suspicious {
		t.Fatalf("循环 LoadHasMany 应被检测: %+v", r)
	}
}

func TestNPlusOneBoundaryAndConcurrency(t *testing.T) {
	// Count 不在 queryRows 统计范围
	ctx, tracker := orm.TrackNPlusOne(context.Background())
	fe := &fakeExec{}
	repo := orm.New[RelUser](fe)
	if _, err := repo.Query(ctx).Count(ctx); err != nil {
		t.Fatalf("Count: %v", err)
	}
	if r := tracker.Report(); r.QueryCount != 0 || len(r.Groups) != 0 {
		t.Fatalf("Count 不应进入 ORM queryRows 追踪: %+v", r)
	}

	// 并发共享 tracker/context（race 测试覆盖）
	safe := &nPlusOneSafeExec{}
	concRepo := orm.New[RelUser](safe)
	ctx, concTracker := orm.TrackNPlusOne(context.Background(),
		orm.WithNPlusOneThreshold(5), orm.WithNPlusOneMaxArgs(2))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_, _ = concRepo.Query(ctx).NoLimit().Where("id", 1).Get(ctx)
			}
		}()
	}
	wg.Wait()
	if r := concTracker.Report(); r.QueryCount != 160 || len(r.Groups) != 1 || r.Groups[0].Executions != 160 || !r.Groups[0].Suspicious {
		t.Fatalf("并发追踪统计不符: %+v", r)
	}

	// 指纹条目上限（256）：新形态被忽略但 QueryCount 仍累计
	capCtx, capTracker := orm.TrackNPlusOne(context.Background())
	capFe := &fakeExec{}
	capRepo := orm.New[RelUser](capFe)
	for i := 0; i < 300; i++ {
		_, _ = capRepo.Query(capCtx).NoLimit().Where("c"+strconv.Itoa(i), 1).Get(capCtx)
	}
	if r := capTracker.Report(); r.QueryCount != 300 || len(r.Groups) > 256 || len(r.Groups) == 0 {
		t.Fatalf("指纹上限/查询计数不符: query=%d groups=%d", r.QueryCount, len(r.Groups))
	}
	// 无 tracker 上下文仍正常执行
	if _, err := repo.Query(context.Background()).NoLimit().Where("id", 1).Get(context.Background()); err != nil {
		t.Fatalf("无 tracker 查询: %v", err)
	}
}

func TestNPlusOneNilAndOptionBranches(t *testing.T) {
	var nilTracker *orm.NPlusOneTracker
	if r := nilTracker.Report(); r.QueryCount != 0 || len(r.Groups) != 0 {
		t.Fatalf("nil tracker Report 应为空: %+v", r)
	}
	ctx, tracker := orm.TrackNPlusOne(context.TODO(), nil)
	if ctx == nil || tracker == nil {
		t.Fatal("TrackNPlusOne(nil, nil) 应返回有效 ctx/tracker")
	}
	if r := tracker.Report(); r.QueryCount != 0 || len(r.Groups) != 0 {
		t.Fatalf("空 tracker 报告不符: %+v", r)
	}
}

func TestNPlusOneLoopGetPreloadDetected(t *testing.T) {
	fe := &fakeExec{queryFn: func(sqlStr string, args []any) (database.Rows, error) {
		switch {
		case strings.Contains(sqlStr, `FROM "rel_post"`):
			return rowsOf([]string{"id", "user_id", "title"}, [][]any{{int64(10), int64(1), "p1"}}), nil
		default:
			return rowsOf([]string{"id", "username"}, [][]any{{int64(1), "alice"}}), nil
		}
	}}
	postRepo := orm.New[RelPost](fe)
	parentRepo := orm.New[RelUser](fe, orm.WithHasMany[RelUser, RelPost]("Posts", "ID", "user_id", postRepo))
	ctx, tracker := orm.TrackNPlusOne(context.Background(),
		orm.WithNPlusOneThreshold(3), orm.WithNPlusOneMaxArgs(2))
	for i := 0; i < 4; i++ {
		if _, err := parentRepo.Query(ctx).Preload("Posts").Where("id", i+1).Limit(1).Get(ctx); err != nil {
			t.Fatalf("第 %d 次 Get+Preload: %v", i, err)
		}
	}
	report := tracker.Report()
	if report.QueryCount != 8 || len(report.Groups) != 2 {
		t.Fatalf("循环 Get+Preload 应记录父/子两组查询: %+v", report)
	}
	for _, g := range report.Groups {
		if g.Executions != 4 || g.MaxArgs > 2 || !g.Suspicious {
			t.Fatalf("循环 Get+Preload 两表形态均应标记 Suspicious: %+v", g)
		}
		if strings.Contains(g.Fingerprint, "$") {
			t.Fatalf("指纹不应包含参数占位符: %q", g.Fingerprint)
		}
	}
}
