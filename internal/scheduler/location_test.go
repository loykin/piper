package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/loykin/piper/internal/schedule"
)

// TestCronFiresInUTC: the alarm rings at the UTC tick that the schedule's
// next_run_at names, whatever the machine's time zone.
func TestCronFiresInUTC(t *testing.T) {
	s := New(func(context.Context, string, string) {})
	s.Start()
	t.Cleanup(s.Stop)
	if err := s.Add(&schedule.Schedule{ID: "nightly", ScheduleType: "cron", CronExpr: "0 2 * * *"}); err != nil {
		t.Fatal(err)
	}
	if next := s.cr.Entry(s.entries["nightly"].cronID).Next; next.UTC().Hour() != 2 {
		t.Errorf("0 2 * * * rings at %s", next.UTC())
	}
	if loc := s.cr.Location(); loc != time.UTC {
		t.Errorf("cron location = %s, want UTC", loc)
	}
}
