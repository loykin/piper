package schedule

import (
	"time"
)

// Schedule types, the values Schedule.ScheduleType takes: a run now, one
// run at NextRunAt, or runs on CronExpr.
const (
	TypeImmediate = "immediate"
	TypeOnce      = "once"
	TypeCron      = "cron"
)

type Schedule struct {
	ID           string     `db:"id"`
	ProjectID    string     `db:"project_id"`
	Name         string     `db:"name"`
	PipelineYAML string     `db:"pipeline_yaml"`
	VersionID    string     `db:"template_version_id"`
	ScheduleType string     `db:"schedule_type"`
	CronExpr     string     `db:"cron_expr"`
	Enabled      bool       `db:"enabled"`
	MaxRuns      int        `db:"max_runs"`
	LastRunAt    *time.Time `db:"last_run_at"`
	NextRunAt    time.Time  `db:"next_run_at"`
	ParamsJSON   string     `db:"params_json"`
	CreatedAt    time.Time  `db:"created_at"`
	UpdatedAt    time.Time  `db:"updated_at"`
	// TemplateName and TemplateVersion say what VersionID is; read with the schedule.
	TemplateName    string `db:"template_name"`
	TemplateVersion int    `db:"template_version"`
}
