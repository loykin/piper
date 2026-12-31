package pipeline

import (
	"fmt"
	"strings"
)

// Which end of a metric is best.
const (
	GoalLowest  = "lowest"
	GoalHighest = "highest"
)

// Metric says what a metric of the steps means. Declaring one records nothing,
// and a metric needs no declaration.
type Metric struct {
	// Name is the metric's name in every step, or step/name for one step.
	Name        string `yaml:"name" json:"name"`
	Label       string `yaml:"label,omitempty" json:"label,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// Unit is any text; the page knows some, such as percent and bytes.
	Unit string `yaml:"unit,omitempty" json:"unit,omitempty"`
	Goal string `yaml:"goal,omitempty" json:"goal,omitempty"`
}

func (p *Pipeline) validateMetrics() error {
	seen := map[string]bool{}
	for i, m := range p.Spec.Metrics {
		switch {
		case strings.TrimSpace(m.Name) == "":
			return fmt.Errorf("metrics[%d].name is required", i)
		case seen[m.Name]:
			return fmt.Errorf("metrics[%d]: %q is declared twice", i, m.Name)
		case m.Goal != "" && m.Goal != GoalLowest && m.Goal != GoalHighest:
			return fmt.Errorf("metrics[%d].goal must be %s or %s, got %q", i, GoalLowest, GoalHighest, m.Goal)
		}
		seen[m.Name] = true
	}
	return nil
}
