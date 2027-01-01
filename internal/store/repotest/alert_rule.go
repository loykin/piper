package repotest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/project"
)

// AlertRuleRepoSuite is what every alert rule repository does: a rule fires once
// in its cooldown, and remembers its deliveries.
func AlertRuleRepoSuite(t *testing.T, projects project.ExecutionRepository, rules alerting.Repository) {
	ctx := context.Background()
	if err := projects.Create(ctx, "alerts"); err != nil {
		t.Fatal(err)
	}
	notifyJSON, _ := json.Marshal([]string{"ops"})
	cooldown := int64(60)
	rule := &alerting.Rule{ID: "rule-1", ProjectID: "alerts", Name: "low", Source: alerting.SourceMetric, MetricKey: "acc", Condition: "< 0.8", Notify: []string{"ops"}, NotifyJSON: string(notifyJSON), CooldownSeconds: &cooldown, Enabled: true}
	if err := rules.Create(ctx, rule); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	claimed, err := rules.TryClaimFire(ctx, "alerts", rule.ID, now, now.Add(-time.Minute))
	if err != nil || !claimed {
		t.Fatalf("first claim=%v err=%v", claimed, err)
	}
	claimed, err = rules.TryClaimFire(ctx, "alerts", rule.ID, now.Add(time.Second), now.Add(-59*time.Second))
	if err != nil || claimed {
		t.Fatalf("cooldown claim=%v err=%v", claimed, err)
	}
	if err := rules.RecordDelivery(ctx, "alerts", rule.ID, now, true, ""); err != nil {
		t.Fatal(err)
	}
	got, err := rules.Get(ctx, "alerts", rule.ID)
	if err != nil || got == nil || got.LastSuccessAt == nil || got.CooldownSeconds == nil || *got.CooldownSeconds != cooldown || len(got.Notify) != 1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	later := now.Add(time.Hour)
	if err := rules.RecordMatch(ctx, "alerts", rule.ID, later); err != nil {
		t.Fatal(err)
	}
	if err := rules.RecordDelivery(ctx, "alerts", rule.ID, later, false, "refused"); err != nil {
		t.Fatal(err)
	}
	got, err = rules.Get(ctx, "alerts", rule.ID)
	if err != nil || got.LastMatchedAt == nil || got.LastMatchedAt.Sub(later).Abs() > time.Millisecond || got.LastSuccessAt == nil || got.LastErrorAt == nil || got.LastError != "refused" {
		t.Fatalf("after a failed delivery: %+v, %v", got, err)
	}

	got.Name, got.Enabled = "off", false
	if err := rules.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if on, err := rules.ListEnabled(ctx); err != nil || len(on) != 0 {
		t.Fatalf("enabled rules = %+v, %v; want none", on, err)
	}
	if all, err := rules.List(ctx, "alerts", listing.Query{}); err != nil || len(all.Items) != 1 || all.Items[0].Name != "off" {
		t.Fatalf("rules = %+v, %v; want the changed one", all.Items, err)
	}
	if claimed, err := rules.TryClaimFire(ctx, "alerts", rule.ID, later.Add(time.Hour), later.Add(time.Hour)); err != nil || claimed {
		t.Fatalf("a disabled rule fired: %v, %v", claimed, err)
	}
	if err := rules.Delete(ctx, "alerts", rule.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := rules.Get(ctx, "alerts", rule.ID); err != nil && !errors.Is(err, alerting.ErrNotFound) || got != nil {
		t.Fatalf("after Delete: %+v, %v", got, err)
	}
}
