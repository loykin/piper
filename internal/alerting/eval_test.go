package alerting

import "testing"

func TestValidateAndMatchRules(t *testing.T) {
	eventRule := &Rule{Name: "failures", Source: SourceEvent, EventType: "run.completed", When: `fields.status == "failed"`, Notify: []string{"ops"}}
	if err := ValidateRule(eventRule); err != nil {
		t.Fatal(err)
	}
	if !MatchEvent(eventRule, "run.completed", map[string]any{"status": "failed"}) {
		t.Fatal("failure event did not match")
	}
	if MatchEvent(eventRule, "run.completed", map[string]any{"status": "success"}) {
		t.Fatal("success event matched failure rule")
	}

	metricRule := &Rule{Name: "accuracy", Source: SourceMetric, MetricKey: "accuracy", Condition: "< 0.8", Notify: []string{"ops"}}
	if err := ValidateRule(metricRule); err != nil {
		t.Fatal(err)
	}
	if eventRule.CooldownSeconds != nil {
		t.Fatalf("event rule got a cooldown: %d", *eventRule.CooldownSeconds)
	}
	if metricRule.CooldownSeconds == nil || *metricRule.CooldownSeconds != DefaultCooldownSeconds {
		t.Fatalf("metric rule cooldown = %v, want the default", metricRule.CooldownSeconds)
	}
	if !MatchMetric(metricRule, "accuracy", .7) || MatchMetric(metricRule, "accuracy", .9) {
		t.Fatal("metric comparison mismatch")
	}
}

func TestValidateRuleRejectsUnsafeOrUnboundedShapes(t *testing.T) {
	cases := []*Rule{
		{Name: "bad-event", Source: SourceEvent, EventType: "run.status", Notify: []string{"ops"}},
		{Name: "bad-expression", Source: SourceEvent, EventType: "run.completed", When: `delete_everything()`, Notify: []string{"ops"}},
		{Name: "event-cooldown", Source: SourceEvent, EventType: "run.completed", Notify: []string{"ops"}, CooldownSeconds: seconds(60)},
		{Name: "no-cooldown", Source: SourceMetric, MetricKey: "loss", Condition: "> 1", Notify: []string{"ops"}, CooldownSeconds: seconds(1)},
	}
	for _, rule := range cases {
		if err := ValidateRule(rule); err == nil {
			t.Fatalf("rule %+v should be rejected", rule)
		}
	}
}

func seconds(n int64) *int64 { return &n }
