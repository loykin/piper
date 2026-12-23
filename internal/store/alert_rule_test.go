package store_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

func TestAlertRuleRepositoryCooldownAndDelivery(t *testing.T) {
	ctx := context.Background()
	repos, err := execstore.Open(store.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(ctx, "alerts"); err != nil {
		t.Fatal(err)
	}
	notifyJSON, _ := json.Marshal([]string{"ops"})
	cooldown := int64(60)
	rule := &alerting.Rule{ID: "rule-1", ProjectID: "alerts", Name: "low", Source: alerting.SourceMetric, MetricKey: "acc", Condition: "< 0.8", Notify: []string{"ops"}, NotifyJSON: string(notifyJSON), CooldownSeconds: &cooldown, Enabled: true}
	if err := repos.AlertRule.Create(ctx, rule); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	claimed, err := repos.AlertRule.TryClaimFire(ctx, "alerts", rule.ID, now, now.Add(-time.Minute))
	if err != nil || !claimed {
		t.Fatalf("first claim=%v err=%v", claimed, err)
	}
	claimed, err = repos.AlertRule.TryClaimFire(ctx, "alerts", rule.ID, now.Add(time.Second), now.Add(-59*time.Second))
	if err != nil || claimed {
		t.Fatalf("cooldown claim=%v err=%v", claimed, err)
	}
	if err := repos.AlertRule.RecordDelivery(ctx, "alerts", rule.ID, now, true, ""); err != nil {
		t.Fatal(err)
	}
	got, err := repos.AlertRule.Get(ctx, "alerts", rule.ID)
	if err != nil || got == nil || got.LastSuccessAt == nil || got.CooldownSeconds == nil || *got.CooldownSeconds != cooldown || len(got.Notify) != 1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}
