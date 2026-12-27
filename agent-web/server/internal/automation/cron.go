package automation

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidCron is returned when a 5-field cron expression cannot be parsed.
var ErrInvalidCron = errors.New("automation: invalid 5-field cron expression")

// CronSchedule represents a parsed 5-field cron schedule (minute hour dom month dow).
type CronSchedule struct {
	expr    string
	minutes [60]bool
	hours   [24]bool
	doms    [32]bool // 1..31
	months  [13]bool // 1..12
	dows    [7]bool  // 0=Sun..6=Sat
	domWild bool
	dowWild bool
}

// ParseCron parses a standard 5-field cron expression: "minute hour day-of-month month day-of-week".
// Supports *, */step, single values, ranges a-b, stepped ranges a-b/step, and comma-separated lists.
// Day-of-week accepts both 0 and 7 for Sunday.
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("%w: expected 5 fields, got %d in %q", ErrInvalidCron, len(fields), expr)
	}

	s := &CronSchedule{
		expr:    strings.Join(fields, " "),
		domWild: fields[2] == "*",
		dowWild: fields[4] == "*",
	}

	if err := parseCronField(fields[0], 0, 59, false, s.minutes[:]); err != nil {
		return nil, fmt.Errorf("%w: minute: %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[1], 0, 23, false, s.hours[:]); err != nil {
		return nil, fmt.Errorf("%w: hour: %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[2], 1, 31, false, s.doms[:]); err != nil {
		return nil, fmt.Errorf("%w: day-of-month: %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[3], 1, 12, false, s.months[:]); err != nil {
		return nil, fmt.Errorf("%w: month: %v", ErrInvalidCron, err)
	}
	if err := parseCronField(fields[4], 0, 7, true, s.dows[:]); err != nil {
		return nil, fmt.Errorf("%w: day-of-week: %v", ErrInvalidCron, err)
	}

	return s, nil
}

// String returns the normalized cron expression.
func (c *CronSchedule) String() string {
	if c == nil {
		return ""
	}
	return c.expr
}

// Matches reports whether t (evaluated at minute granularity) matches the cron schedule.
func (c *CronSchedule) Matches(t time.Time) bool {
	if c == nil {
		return false
	}
	if !c.minutes[t.Minute()] || !c.hours[t.Hour()] || !c.months[int(t.Month())] {
		return false
	}
	domMatch := c.doms[t.Day()]
	dowMatch := c.dows[int(t.Weekday())]
	// Standard Vixie cron semantics: if both dom and dow are restricted (non-*), either match triggers.
	if !c.domWild && !c.dowWild {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// TimeSlot formats t into a canonical UTC minute slot key used for multi-replica deduplication locks.
func TimeSlot(t time.Time) string {
	return t.UTC().Truncate(time.Minute).Format("2006-01-02T15:04Z")
}

func parseCronField(field string, minVal, maxVal int, wrapSevenToZero bool, dest []bool) error {
	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return fmt.Errorf("empty list element")
		}

		step := 1
		rangeExpr := part
		if strings.Contains(part, "/") {
			pieces := strings.Split(part, "/")
			if len(pieces) != 2 {
				return fmt.Errorf("invalid step syntax %q", part)
			}
			rangeExpr = pieces[0]
			n, err := strconv.Atoi(pieces[1])
			if err != nil || n <= 0 {
				return fmt.Errorf("invalid step %q", pieces[1])
			}
			step = n
		}

		var start, end int
		switch {
		case rangeExpr == "*":
			start = minVal
			end = maxVal
			if wrapSevenToZero {
				end = 6
			}
		case strings.Contains(rangeExpr, "-"):
			bounds := strings.Split(rangeExpr, "-")
			if len(bounds) != 2 {
				return fmt.Errorf("invalid range %q", rangeExpr)
			}
			a, err1 := strconv.Atoi(bounds[0])
			b, err2 := strconv.Atoi(bounds[1])
			if err1 != nil || err2 != nil {
				return fmt.Errorf("non-numeric range %q", rangeExpr)
			}
			if a < minVal || a > maxVal || b < minVal || b > maxVal || a > b {
				return fmt.Errorf("range %q out of bounds [%d..%d]", rangeExpr, minVal, maxVal)
			}
			start, end = a, b
		default:
			v, err := strconv.Atoi(rangeExpr)
			if err != nil || v < minVal || v > maxVal {
				return fmt.Errorf("value %q out of bounds [%d..%d]", rangeExpr, minVal, maxVal)
			}
			if strings.Contains(part, "/") {
				start = v
				end = maxVal
				if wrapSevenToZero {
					end = 6
				}
			} else {
				start = v
				end = v
			}
		}

		for v := start; v <= end; v += step {
			idx := v
			if wrapSevenToZero && idx == 7 {
				idx = 0
			}
			if idx < 0 || idx >= len(dest) {
				return fmt.Errorf("value %d out of destination bounds", idx)
			}
			dest[idx] = true
		}
	}
	return nil
}
