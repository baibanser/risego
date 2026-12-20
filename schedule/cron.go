package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/baibanser/risego/v2/errs"
)

// cronSpec 标准 5 字段 cron 表达式（分 时 日 月 周；仅支持 * , - /）。
// 周字段 0-6（0=周日，7 归一化为 0）；日/周字段均不以 * 开头（受限）时取 OR，
// 任一字段以 * 开头（含 */n，按 Vixie/cronie 惯例计入 star）时取 AND 且各字段解析限制仍生效。
type cronSpec struct {
	minute  [60]bool
	hour    [24]bool
	dom     [32]bool
	month   [13]bool
	dow     [7]bool
	domStar bool
	dowStar bool
}

// parseCron 解析 5 字段 cron 表达式；非法字段/范围/步长注册期返回 invalid_argument。
func parseCron(expr string) (*cronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, errs.NewError("invalid_argument",
			fmt.Sprintf("schedule: Cron 表达式必须为 5 字段（分 时 日 月 周）: %q", expr))
	}
	spec := &cronSpec{}
	var err error
	minute, err := parseCronField(fields[0], 0, 59, nil)
	if err != nil {
		return nil, cronErr(expr, "分钟", err)
	}
	copy(spec.minute[:], minute)
	hour, err := parseCronField(fields[1], 0, 23, nil)
	if err != nil {
		return nil, cronErr(expr, "小时", err)
	}
	copy(spec.hour[:], hour)
	dom, err := parseCronField(fields[2], 1, 31, nil)
	if err != nil {
		return nil, cronErr(expr, "日", err)
	}
	copy(spec.dom[:], dom)
	month, err := parseCronField(fields[3], 1, 12, nil)
	if err != nil {
		return nil, cronErr(expr, "月", err)
	}
	copy(spec.month[:], month)
	// 周支持 0-7（7 归一化为 0）。
	dowRaw, err := parseCronField(fields[4], 0, 7, nil)
	if err != nil {
		return nil, cronErr(expr, "周", err)
	}
	for i := 0; i < len(dowRaw) && i <= 6; i++ {
		spec.dow[i] = dowRaw[i]
	}
	if len(dowRaw) > 7 && dowRaw[7] {
		spec.dow[0] = true
	}
	spec.domStar = strings.TrimSpace(fields[2]) == "*" || strings.HasPrefix(strings.TrimSpace(fields[2]), "*/")
	spec.dowStar = strings.TrimSpace(fields[4]) == "*" || strings.HasPrefix(strings.TrimSpace(fields[4]), "*/")
	return spec, nil
}

func cronErr(expr, field string, err error) error {
	return errs.NewError("invalid_argument",
		fmt.Sprintf("schedule: Cron 表达式 %q 的%s字段非法: %v", expr, field, err))
}

// parseCronField 解析单字段，返回下标 0..max 的命中表（下标即值）。
// 支持 *、a、a-b、*/step、a-b/step、a/step（a/step 表示 a..max 按 step 递增）。
func parseCronField(field string, min, max int, _ []int) ([]bool, error) {
	set := make([]bool, max+1)
	items := strings.Split(field, ",")
	if len(items) == 0 {
		return nil, errs.NewError("invalid_argument", "空字段")
	}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, errs.NewError("invalid_argument", "包含空列表项")
		}
		step := 1
		hasSlash := false
		rng := item
		if idx := strings.Index(item, "/"); idx >= 0 {
			hasSlash = true
			rng = item[:idx]
			stepStr := item[idx+1:]
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 || n > max-min+1 {
				return nil, errs.NewError("invalid_argument", "步长须为正整数且不超过字段范围: "+stepStr)
			}
			step = n
		}
		var lo, hi int
		switch {
		case rng == "*":
			lo, hi = min, max
		case strings.Contains(rng, "-"):
			idx := strings.Index(rng, "-")
			a, err1 := strconv.Atoi(rng[:idx])
			b, err2 := strconv.Atoi(rng[idx+1:])
			if err1 != nil || err2 != nil {
				return nil, errs.NewError("invalid_argument", "范围格式错误: "+rng)
			}
			if a < min || b > max || a > b {
				return nil, errs.NewError("invalid_argument",
					fmt.Sprintf("范围越界或逆序: %s（允许 %d-%d）", rng, min, max))
			}
			lo, hi = a, b
		default:
			v, err := strconv.Atoi(rng)
			if err != nil || v < min || v > max {
				return nil, errs.NewError("invalid_argument",
					fmt.Sprintf("取值非法: %s（允许 %d-%d）", rng, min, max))
			}
			lo = v
			if hasSlash {
				hi = max // N/step：从 N 到字段最大值按 step 递增
			} else {
				hi = v
			}
		}
		count := (hi-lo)/step + 1
		for i := 0; i < count; i++ {
			set[lo+i*step] = true
		}
	}
	return set, nil
}

// matchesDay 判断某天是否命中（月 + 日/周）。
// 日/周任一字段以 * 开头（含 */n）时按 AND 匹配（star 字段自身解析限制仍参与），
// 两字段均不以 * 开头时按标准 cron 语义取 OR。
func (c *cronSpec) matchesDay(day time.Time) bool {
	if !c.month[int(day.Month())] {
		return false
	}
	domOK := c.dom[day.Day()]
	dowOK := c.dow[int(day.Weekday())]
	if c.domStar || c.dowStar {
		return domOK && dowOK
	}
	return domOK || dowOK
}

// nextSlotAfter 返回严格晚于 after 的最近一次计划触发时刻（8 年窗口内）；无匹配返回零值。
// 与 mostRecentSlot 互补，供 P-11 槽位窗口缓存计算命中区间上界。
func (c *cronSpec) nextSlotAfter(after time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	local := after.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	const lookbackDays = 366*8 + 1
	for i := 0; i < lookbackDays; i++ {
		if c.matchesDay(day) {
			minMinute := 0
			if i == 0 {
				minMinute = local.Hour()*60 + local.Minute() + 1
			}
			for m := minMinute; m < 24*60; m++ {
				hh, mm := m/60, m%60
				if c.hour[hh] && c.minute[mm] {
					if res := time.Date(day.Year(), day.Month(), day.Day(), hh, mm, 0, 0, loc); res.After(after) {
						return res
					}
				}
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}
}

// mostRecentSlot 返回 <= now 的最近一次计划触发时刻（时区 Loc）；8 年窗口内无匹配返回零值。
func (c *cronSpec) mostRecentSlot(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	const lookbackDays = 366*8 + 1 // 覆盖闰年 2 月 29 日及 2100 非闰年间隔（2096→2104）
	for i := 0; i < lookbackDays; i++ {
		if c.matchesDay(day) {
			maxMinute := 23*60 + 59
			if i == 0 {
				maxMinute = local.Hour()*60 + local.Minute()
			}
			for m := maxMinute; m >= 0; m-- {
				hh, mm := m/60, m%60
				if c.hour[hh] && c.minute[mm] {
					return time.Date(day.Year(), day.Month(), day.Day(), hh, mm, 0, 0, loc)
				}
			}
		}
		day = day.AddDate(0, 0, -1)
	}
	return time.Time{}
}
