package schedule

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrCronRequired    = errors.New("cron is required for type=cron")
	ErrNextTimeMissing = errors.New("NextTime not configured")
	ErrInvalidCronExpr = errors.New("invalid cron expression")
)

// NextTimeFunc returns the first time a cron expression fires after from, or
// an error when the expression is invalid or never fires.
type NextTimeFunc func(expr string, from time.Time) (time.Time, error)

// NextRuns returns the next n times cron fires after from. An empty, invalid
// or never-firing expression is refused here, for a schedule being created
// and for a preview alike.
func NextRuns(cron string, from time.Time, n int, nextTime NextTimeFunc) ([]time.Time, error) {
	cron = strings.TrimSpace(cron)
	if cron == "" {
		return nil, ErrCronRequired
	}
	if nextTime == nil {
		return nil, ErrNextTimeMissing
	}
	times := make([]time.Time, 0, n)
	for len(times) < n {
		next, err := nextTime(cron, from)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidCronExpr, err)
		}
		times = append(times, next)
		from = next
	}
	return times, nil
}

// ApplyCron makes sc a cron schedule that fires next after now.
func ApplyCron(sc *Schedule, cron string, now time.Time, nextTime NextTimeFunc) error {
	next, err := NextRuns(cron, now, 1, nextTime)
	if err != nil {
		return err
	}
	sc.ScheduleType = TypeCron
	sc.CronExpr = strings.TrimSpace(cron)
	sc.NextRunAt = next[0]
	return nil
}
