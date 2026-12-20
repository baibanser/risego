package schedule

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/errs"
)

func TestParseCronErrorBranches(t *testing.T) {
	for _, expr := range []string{
		"x * * * *", "* x * * *", "* * x * *", "* * * x *", "* * * * x",
		"1,,2 * * * *", "*/x * * * *", "1-2-3 * * * *", "5-2 * * * *", "60 * * * *",
	} {
		if _, err := parseCron(expr); err == nil || !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("非法表达式 %q 应 invalid: %v", expr, err)
		}
	}
}

func TestCronDayMatchingSemantics(t *testing.T) {
	loc := time.UTC
	// 日与周同时受限 → OR：2026-12-18 为周五（5），但日=18 也匹配
	spec, err := parseCron("0 12 18 * 1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 13, 0, 0, 0, loc)
	if got := spec.mostRecentSlot(now, loc); !got.Equal(time.Date(2026, 12, 18, 12, 0, 0, 0, loc)) {
		t.Fatalf("日/周 OR 语义不符: %v", got)
	}
	// 仅周受限
	spec2, _ := parseCron("0 12 * * 1")
	if got := spec2.mostRecentSlot(now, loc); !got.Equal(time.Date(2026, 12, 14, 12, 0, 0, 0, loc)) {
		t.Fatalf("仅周受限应匹配周一: %v", got)
	}
	// 仅日受限
	spec3, _ := parseCron("0 12 18 * *")
	if got := spec3.mostRecentSlot(now, loc); !got.Equal(time.Date(2026, 12, 18, 12, 0, 0, 0, loc)) {
		t.Fatalf("仅日受限应匹配 18 日: %v", got)
	}
}

func TestRunnerStateAndRunOnceCanceled(t *testing.T) {
	r := New()
	st1 := stateOf(r)
	st2 := stateOf(r)
	if st1 != st2 {
		t.Fatal("stateOf 应返回同一状态")
	}
	// Cron 空 Fn / 空名
	if err := r.Cron("x", "* * * * *", nil); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("nil Fn 应 invalid")
	}
	if err := r.Cron("", "* * * * *", func(context.Context) error { return nil }); !errors.Is(err, errs.ErrInvalid) {
		t.Fatal("空名应 invalid")
	}
	// RunOnce：ctx 已取消走 ctx.Done 分支
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r2 := New().WithTickInterval(time.Millisecond)
	if err := r2.RunOnce(ctx); err != nil {
		t.Fatalf("取消的 RunOnce 应返回 nil: %v", err)
	}
	// slotSeq 默认分支与 lastRunTTL 长周期
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	if _, ok := r.slotSeq(Task{Name: "unknown", Loc: time.UTC}, now); ok {
		t.Fatal("未知 cron 任务应 ok=false")
	}
	if ttl := lastRunTTL(Task{Interval: 100 * time.Hour}); ttl != 200*time.Hour {
		t.Fatalf("长周期 TTL 应取 2 倍周期: %v", ttl)
	}
}

// fakeLastRunStore 可注入 Get/Set 错误与已有槽位。
type fakeLastRunStore struct {
	getVal []byte
	getErr error
	setErr error
}

func (f *fakeLastRunStore) Get(context.Context, string) ([]byte, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.getVal != nil {
		return f.getVal, nil
	}
	return nil, errs.ErrMiss
}
func (f *fakeLastRunStore) Set(context.Context, string, []byte, time.Duration) error {
	return f.setErr
}
func (f *fakeLastRunStore) Delete(context.Context, string) error         { return nil }
func (f *fakeLastRunStore) Exists(context.Context, string) (bool, error) { return false, nil }
func (f *fakeLastRunStore) Incr(context.Context, string, int64) (int64, error) {
	return 0, nil
}
func (f *fakeLastRunStore) Expire(context.Context, string, time.Duration) (bool, error) {
	return false, nil
}

var _ cache.Store = (*fakeLastRunStore)(nil)

func TestRunTaskLastRunStoreBranches(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	task := Task{Name: "task-x", Interval: time.Hour, Fn: func(context.Context) error { return nil }}

	// Get 返回非 Miss 错误 → 记录错误且不执行
	rec := &captureRecorder{}
	r := New().WithRecorder(rec).WithLastRunStore(&fakeLastRunStore{getErr: errors.New("store down")})
	r.runTask(context.Background(), task, now)
	if len(rec.records) != 1 || rec.records[0].Err == nil {
		t.Fatalf("Get 错误应记录: %+v", rec.records)
	}
	// Set 错误（任务成功后写游标失败）：任务仍执行并记录成功
	rec2 := &captureRecorder{}
	r2 := New().WithRecorder(rec2).WithLastRunStore(&fakeLastRunStore{setErr: errors.New("write down")})
	r2.runTask(context.Background(), task, now)
	if len(rec2.records) != 1 || rec2.records[0].Err != nil {
		t.Fatalf("Set 错误应不影响已执行任务记录: %+v", rec2.records)
	}
	// 已有更大槽位游标 → Skipped（JSON 编码 int64）
	rec3 := &captureRecorder{}
	r3 := New().WithRecorder(rec3).WithLastRunStore(&fakeLastRunStore{getVal: []byte("999999999999999999")})
	r3.runTask(context.Background(), task, now)
	if len(rec3.records) != 1 || !rec3.records[0].Skipped {
		t.Fatalf("已有槽位应 Skipped: %+v", rec3.records)
	}
}

// v1.7.15 复审：N/step 语义、超大 step 不 panic、非法任务名安全编码、8 年回看。
func TestCronStepAndTaskKeySafety(t *testing.T) {
	spec, err := parseCron("5/15 * * * *")
	if err != nil {
		t.Fatalf("N/step 解析: %v", err)
	}
	for _, m := range []int{5, 20, 35, 50} {
		if !spec.minute[m] {
			t.Fatalf("5/15 应命中分钟 %d", m)
		}
	}
	if spec.minute[6] {
		t.Fatal("5/15 不应命中分钟 6")
	}
	if _, err := parseCron("5/9223372036854775807 * * * *"); err == nil {
		t.Fatal("超大 step 应 invalid_argument 而不是 panic")
	}
	if _, err := parseCron("*/100 * * * *"); err == nil {
		t.Fatal("超过字段范围的 step 应 invalid_argument")
	}
	// 任务名含冒号/空格/中文仍必须可生成缓存键（不得 panic）
	badNames := []string{"sync:orders", "has space", "每天同步", "a/b"}
	for _, n := range badNames {
		part := taskKeyPart(n)
		if _, err := cache.Key("schedule", part); err != nil {
			t.Fatalf("任务名 %q 编码后仍非法: %q (%v)", n, part, err)
		}
		if part != taskKeyPart(n) {
			t.Fatalf("taskKeyPart(%q) 应确定性", n)
		}
	}
	if taskKeyPart("safe-name_1") != "safe-name_1" {
		t.Fatal("合法任务名应保持原样（滚动升级兼容）")
	}
	// 8 年回看覆盖 2100 非闰年造成的 2 月 29 日空档
	spec29, err := parseCron("0 0 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2104, 2, 28, 12, 0, 0, 0, time.UTC)
	if got := spec29.mostRecentSlot(now, time.UTC); !got.Equal(time.Date(2096, 2, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("应回看到 2096-02-29，实际 %v", got)
	}
}

// 回归 B-06：日/周字段以 * 开头（含 */n）时按 Vixie/cronie 语义取 AND，
// 且 */n 字段自身解析限制仍参与匹配。
func TestCronStepDaySemantics(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	match := func(expr string, d time.Time) bool {
		t.Helper()
		spec, err := parseCron(expr)
		if err != nil {
			t.Fatalf("parseCron(%q): %v", expr, err)
		}
		return spec.matchesDay(d)
	}

	// 0 0 */2 * 1：奇数日且周一。2026-12-21 周一且为奇数日；12-14 周一是偶数日；12-17 是奇数日但非周一。
	if !match("0 0 */2 * 1", day(2026, 12, 21)) {
		t.Fatal("*/2 且周一：2026-12-21 应命中")
	}
	if match("0 0 */2 * 1", day(2026, 12, 14)) {
		t.Fatal("*/2 且周一：2026-12-14 偶数日不应命中（限制不得被丢弃）")
	}
	if match("0 0 */2 * 1", day(2026, 12, 17)) {
		t.Fatal("*/2 且周一：2026-12-17 非周一不应命中")
	}

	// 0 0 */2 * *：仅奇数日；2026-12-18 为偶数日，最近槽位应回到 12-17 00:00。
	spec, err := parseCron("0 0 */2 * *")
	if err != nil {
		t.Fatal(err)
	}
	now := day(2026, 12, 18).Add(13 * time.Hour)
	if got := spec.mostRecentSlot(now, time.UTC); !got.Equal(day(2026, 12, 17)) {
		t.Fatalf("*/2 日字段应只匹配奇数日，最近槽位=%v", got)
	}

	// 0 0 13 * */2：13 号且 dow ∈ {0,2,4,6}（*/2 从 0 起步进 2）。
	if !match("0 0 13 * */2", day(2026, 12, 13)) { // 周日
		t.Fatal("13 号周日应命中 13 * */2")
	}
	if match("0 0 13 * */2", day(2026, 11, 13)) { // 周五
		t.Fatal("13 号周五不应命中 13 * */2")
	}

	// 两字段均不以 * 开头：保持 OR。
	if !match("0 0 1 * 5", day(2026, 12, 18)) { // 18 号周五
		t.Fatal("1 号或周五应命中 1 * 5（OR 语义）")
	}
	// 仅周受限（日字段为 *）。
	if !match("0 0 * * 1", day(2026, 12, 21)) || match("0 0 * * 1", day(2026, 12, 22)) {
		t.Fatal("仅周一应命中（仅周受限）")
	}
}
