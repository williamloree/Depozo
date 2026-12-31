package ci

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Cron is a time in the usual five fields: minute, hour, day, month, weekday.
type Cron struct {
	min, hour, day, month, week uint64
	either                      bool // day and weekday are both given: one is enough
}

var ErrCron = errors.New("write five fields: minute hour day month weekday, like 0 3 * * *")

func ParseCron(src string) (c Cron, err error) {
	f := strings.Fields(src)
	if len(f) != 5 {
		return c, ErrCron
	}
	for i, x := range []struct {
		to        *uint64
		low, high int
	}{{&c.min, 0, 59}, {&c.hour, 0, 23}, {&c.day, 1, 31}, {&c.month, 1, 12}, {&c.week, 0, 7}} {
		if *x.to, err = cronField(f[i], x.low, x.high); err != nil {
			return c, err
		}
	}
	if c.week&(1<<7) != 0 { // 7 is Sunday too
		c.week |= 1
	}
	c.either = !strings.HasPrefix(f[2], "*") && !strings.HasPrefix(f[4], "*")
	if c.Next(time.Now()).IsZero() {
		return c, ErrCron
	}
	return c, nil
}

func cronField(s string, low, high int) (set uint64, err error) {
	for part := range strings.SplitSeq(s, ",") {
		span, by, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			if step, err = strconv.Atoi(by); err != nil || step < 1 {
				return 0, ErrCron
			}
		}
		from, to := low, high
		if span != "*" {
			a, b, ranged := strings.Cut(span, "-")
			if from, err = strconv.Atoi(a); err != nil {
				return 0, ErrCron
			}
			if ranged {
				if to, err = strconv.Atoi(b); err != nil {
					return 0, ErrCron
				}
			} else if !stepped {
				to = from
			}
		}
		if from < low || to > high || from > to {
			return 0, ErrCron
		}
		for n := from; n <= to; n += step {
			set |= 1 << n
		}
	}
	return set, nil
}

// Next is the first matching minute after t, or zero when there is none (31 February).
func (c Cron) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	has := func(set uint64, n int) bool { return set&(1<<n) != 0 }
	for end := t.AddDate(5, 0, 0); t.Before(end); {
		var n time.Time
		day, week := has(c.day, t.Day()), has(c.week, int(t.Weekday()))
		switch {
		case !has(c.month, int(t.Month())):
			n = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
		case c.either && !day && !week, !c.either && !(day && week):
			n = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		case !has(c.hour, t.Hour()):
			n = t.Add(time.Duration(60-t.Minute()) * time.Minute)
		case !has(c.min, t.Minute()):
			n = t.Add(time.Minute)
		default:
			return t
		}
		if !n.After(t) { // the clock change removed that midnight
			n = t.Add(time.Hour)
		}
		t = n
	}
	return time.Time{}
}
