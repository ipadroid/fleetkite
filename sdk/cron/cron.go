package cron

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// maxSearchYears 限制 Next 向后搜索的最大年数，防止如 2 月 30 日等不可能日期导致死循环。
	maxSearchYears = 5
	// defaultPreviewCount 为 NextN 的默认返回条数。
	defaultPreviewCount = 5
	// maxPreviewCount 为 NextN 的最大返回条数。
	maxPreviewCount = 20
)

var (
	// ErrInvalidExpression 表示 Cron 表达式格式非法。
	ErrInvalidExpression = errors.New("invalid cron expression")
	// ErrNoNextRun 表示在搜索上限内找不到下一次触发时间。
	ErrNoNextRun = errors.New("no matching run time found within search limit")
)

// Schedule 表示已解析的标准 5 位 Linux Cron 调度规则。
type Schedule struct {
	expr    string
	minutes [60]bool
	hours   [24]bool
	doms    [32]bool // 下标 1..31
	months  [13]bool // 下标 1..12
	dows    [7]bool  // 下标 0..6（0 表示周日）
	domWild bool
	dowWild bool
}

// String 返回规范化后的 5 位 Cron 表达式。
func (s *Schedule) String() string {
	if s == nil {
		return ""
	}
	return s.expr
}

// Parse 解析并严格校验标准 5 位 Cron 表达式（minute hour dom month dow）。
func Parse(expr string) (*Schedule, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("%w: expected 5 fields, got %d", ErrInvalidExpression, len(fields))
	}

	s := &Schedule{
		expr:    strings.Join(fields, " "),
		domWild: fields[2] == "*",
		dowWild: fields[4] == "*",
	}

	if err := parseField(fields[0], 0, 59, s.minutes[:], false); err != nil {
		return nil, fmt.Errorf("%w: minute: %v", ErrInvalidExpression, err)
	}
	if err := parseField(fields[1], 0, 23, s.hours[:], false); err != nil {
		return nil, fmt.Errorf("%w: hour: %v", ErrInvalidExpression, err)
	}
	if err := parseField(fields[2], 1, 31, s.doms[:], false); err != nil {
		return nil, fmt.Errorf("%w: day-of-month: %v", ErrInvalidExpression, err)
	}
	if err := parseField(fields[3], 1, 12, s.months[:], false); err != nil {
		return nil, fmt.Errorf("%w: month: %v", ErrInvalidExpression, err)
	}
	if err := parseField(fields[4], 0, 7, s.dows[:], true); err != nil {
		return nil, fmt.Errorf("%w: day-of-week: %v", ErrInvalidExpression, err)
	}

	return s, nil
}

func parseField(field string, minVal, maxVal int, target []bool, isDow bool) error {
	if field == "" {
		return errors.New("empty field")
	}
	parts := strings.Split(field, ",")
	for _, part := range parts {
		if part == "" {
			return errors.New("empty list item")
		}
		if err := parsePart(part, minVal, maxVal, target, isDow); err != nil {
			return err
		}
	}
	return nil
}

func parsePart(part string, minVal, maxVal int, target []bool, isDow bool) error {
	rangeStr := part
	step := 1

	if strings.Contains(part, "/") {
		segments := strings.Split(part, "/")
		if len(segments) != 2 || segments[0] == "" || segments[1] == "" {
			return fmt.Errorf("invalid step syntax %q", part)
		}
		rangeStr = segments[0]
		parsedStep, err := parseStrictInt(segments[1])
		if err != nil || parsedStep <= 0 {
			return fmt.Errorf("invalid step %q", segments[1])
		}
		step = parsedStep
	}

	var start, end int
	if rangeStr == "*" {
		start = minVal
		end = maxVal
	} else if strings.Contains(rangeStr, "-") {
		bounds := strings.Split(rangeStr, "-")
		if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
			return fmt.Errorf("invalid range %q", rangeStr)
		}
		var err error
		start, err = parseStrictInt(bounds[0])
		if err != nil {
			return fmt.Errorf("invalid range start %q", bounds[0])
		}
		end, err = parseStrictInt(bounds[1])
		if err != nil {
			return fmt.Errorf("invalid range end %q", bounds[1])
		}
		if start < minVal || end > maxVal || start > end {
			return fmt.Errorf("range %d-%d out of bounds [%d,%d]", start, end, minVal, maxVal)
		}
	} else {
		val, err := parseStrictInt(rangeStr)
		if err != nil {
			return fmt.Errorf("invalid value %q", rangeStr)
		}
		if val < minVal || val > maxVal {
			return fmt.Errorf("value %d out of bounds [%d,%d]", val, minVal, maxVal)
		}
		if step != 1 {
			// 标准 Vixie Cron 不建议单值带步长，如若出现 `a/n` 视为从 a 到 maxVal 按步长递增，或拒绝非法语法；
			// 为保持严格校验并避免歧义，此处明确拒绝非范围的 `a/n`。
			return fmt.Errorf("step requires wildcard or range in %q", part)
		}
		start = val
		end = val
	}

	for v := start; v <= end; v += step {
		idx := v
		if isDow && idx == 7 {
			idx = 0
		}
		target[idx] = true
	}
	return nil
}

func parseStrictInt(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty integer")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("non-digit character in %q", s)
		}
	}
	return strconv.Atoi(s)
}

func (s *Schedule) matchDay(t time.Time) bool {
	domMatch := s.doms[t.Day()]
	dowMatch := s.dows[int(t.Weekday())]
	if !s.domWild && !s.dowWild {
		// 标准 Vixie Cron 语义：当 dom 与 dow 均非通配符时，满足其一即触发。
		return domMatch || dowMatch
	}
	if !s.domWild {
		return domMatch
	}
	if !s.dowWild {
		return dowMatch
	}
	return true
}

// Next 返回严格晚于 after 的下一个触发时间（秒与纳秒归零，保留 after 所在时区）。
func (s *Schedule) Next(after time.Time) (time.Time, error) {
	if s == nil {
		return time.Time{}, ErrInvalidExpression
	}
	loc := after.Location()
	// 对齐到下一个整分钟，确保结果严格晚于 after。
	cur := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), 0, 0, loc).Add(time.Minute)
	limit := cur.AddDate(maxSearchYears, 0, 0)

	for cur.Before(limit) {
		if !s.months[int(cur.Month())] {
			// 跳转到下个月 1 日 00:00。
			nextMonth := time.Date(cur.Year(), cur.Month()+1, 1, 0, 0, 0, 0, loc)
			if !nextMonth.After(cur) {
				nextMonth = cur.Add(time.Hour)
			}
			cur = nextMonth
			continue
		}

		if !s.matchDay(cur) {
			// 跳转到次日 00:00。
			nextDay := time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, loc)
			if !nextDay.After(cur) {
				nextDay = cur.Add(time.Hour)
			}
			cur = nextDay
			continue
		}

		if !s.hours[cur.Hour()] {
			// 步进到下一小时整点，并防止夏令时回拨导致原地踏步。
			nextHour := time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour(), 0, 0, 0, loc).Add(time.Hour)
			if !nextHour.After(cur) {
				nextHour = cur.Add(time.Hour)
			}
			cur = nextHour
			continue
		}

		if !s.minutes[cur.Minute()] {
			cur = cur.Add(time.Minute)
			continue
		}

		return cur, nil
	}

	return time.Time{}, fmt.Errorf("%w: %s", ErrNoNextRun, s.expr)
}

// NextN 计算从 after 之后起接下来的 count 次触发时间（count 默认 5，上限 20）。
func NextN(expr string, after time.Time, count int) ([]time.Time, error) {
	sched, err := Parse(expr)
	if err != nil {
		return nil, err
	}
	if count <= 0 {
		count = defaultPreviewCount
	}
	if count > maxPreviewCount {
		count = maxPreviewCount
	}
	runs := make([]time.Time, 0, count)
	cursor := after
	for i := 0; i < count; i++ {
		next, err := sched.Next(cursor)
		if err != nil {
			if len(runs) > 0 {
				return runs, nil
			}
			return nil, err
		}
		runs = append(runs, next)
		cursor = next
	}
	return runs, nil
}

// IntervalToCron 将旧版固定间隔秒数（60..604800）近似转换为合法的 5 位 Cron 表达式。
func IntervalToCron(intervalSeconds int64) string {
	if intervalSeconds <= 60 {
		return "* * * * *"
	}
	if intervalSeconds < 3600 {
		mins := int(math.Round(float64(intervalSeconds) / 60.0))
		if mins <= 1 {
			return "* * * * *"
		}
		if mins >= 60 {
			return "0 * * * *"
		}
		return fmt.Sprintf("*/%d * * * *", mins)
	}
	if intervalSeconds < 86400 {
		hours := int(math.Round(float64(intervalSeconds) / 3600.0))
		if hours <= 1 {
			return "0 * * * *"
		}
		if hours >= 24 {
			return "0 0 * * *"
		}
		return fmt.Sprintf("0 */%d * * *", hours)
	}
	if intervalSeconds >= 604800 {
		return "0 0 * * 0"
	}
	days := int(math.Round(float64(intervalSeconds) / 86400.0))
	if days <= 1 {
		return "0 0 * * *"
	}
	if days >= 7 {
		return "0 0 * * 0"
	}
	return fmt.Sprintf("0 0 */%d * *", days)
}
