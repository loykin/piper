package alerting_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/loykin/piper/internal/alerting"
	"github.com/loykin/piper/internal/credential"
	"github.com/loykin/piper/internal/event"
	"github.com/loykin/piper/internal/notify"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/pipeline/run"
	storemod "github.com/loykin/piper/internal/store"
	"github.com/loykin/piper/internal/store/execstore"
)

type testCredentialResolver struct{}

func (testCredentialResolver) ResolveNotification(context.Context, string, string) (credential.NotificationCredential, error) {
	return credential.NotificationCredential{Kind: credential.KindWebhook, Data: map[string]string{"url": "https://example.com/hook"}}, nil
}

type captureNotifier struct{ messages chan notify.Message }

func (n captureNotifier) Send(_ context.Context, message notify.Message) error {
	n.messages <- message
	return nil
}

type captureOpener struct{ messages chan notify.Message }

func (o captureOpener) Open(string, map[string]string) (notify.Notifier, error) {
	return captureNotifier(o), nil
}

type closedBus struct{}

func (closedBus) Publish(event.Event) {}
func (closedBus) Subscribe() (<-chan event.Event, func()) {
	ch := make(chan event.Event)
	close(ch)
	return ch, func() {}
}

func TestEngineStopsWhenEventSubscriptionCloses(t *testing.T) {
	engine := alerting.NewEngine(nil, testCredentialResolver{}, captureOpener{})
	done := engine.Start(context.Background(), closedBus{})
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("engine did not stop after its event subscription closed")
	}
}

// Subscribers share the event's Fields map. Another one (the event stream)
// encodes it while the engine evaluates it; under -race, and in production, a
// write by the engine aborts the process.
func TestEngineLeavesTheEventAlone(t *testing.T) {
	engine := alerting.NewEngine(nil, testCredentialResolver{}, captureOpener{})
	hub := event.NewHub()
	other, cancelOther := hub.Subscribe()
	defer cancelOther()
	ctx, cancel := context.WithCancel(t.Context())
	done := engine.Start(ctx, hub)
	defer func() { cancel(); <-done }()
	for range 200 {
		for _, eventType := range []string{"notebook.running", "notebook.stopped", "notebook.failed"} {
			hub.Publish(event.New("p", eventType, map[string]any{"name": "nb"}))
			got := <-other
			if _, err := json.Marshal(got); err != nil {
				t.Fatal(err)
			}
			if len(got.Fields) != 1 {
				t.Fatalf("%s: fields changed to %v", eventType, got.Fields)
			}
		}
	}
}

func TestEngineDeliversPipelineOutcomeTemplate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	messages := make(chan notify.Message, 1)
	engine := alerting.NewEngine(nil, testCredentialResolver{}, captureOpener{messages: messages})
	done := engine.Start(ctx, event.NewHub())
	pl := &pipeline.Pipeline{
		Spec: pipeline.PipelineSpec{OnFailure: &pipeline.OnOutcome{Notify: []pipeline.NotifyAction{{
			CredentialRef: "ops",
			Message:       "{{.PipelineName}}/{{.RunID}}={{.Status}}",
		}}}},
	}
	pl.Metadata.Name = "training"
	engine.NotifyPipelineOutcome(ctx, "p", "run-1", run.StatusFailed, pl)
	select {
	case message := <-messages:
		if message.Body != "training/run-1=failed" || message.Fields["project_id"] != "p" {
			t.Fatalf("message = %#v", message)
		}
	case <-time.After(time.Second):
		t.Fatal("pipeline outcome notification was not delivered")
	}
	cancel()
	<-done
}

func TestEngineMatchesEventAndPersistsDelivery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repos, err := execstore.Open(storemod.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	notifyJSON, _ := json.Marshal([]string{"ops"})
	rule := &alerting.Rule{ID: "r", ProjectID: "p", Name: "failures", Source: alerting.SourceEvent, EventType: "run.completed", When: `fields.status == "failed"`, Notify: []string{"ops"}, NotifyJSON: string(notifyJSON), Enabled: true}
	if err := repos.AlertRule.Create(ctx, rule); err != nil {
		t.Fatal(err)
	}
	messages := make(chan notify.Message, 1)
	engine := alerting.NewEngine(repos.AlertRule, testCredentialResolver{}, captureOpener{messages: messages})
	if err := engine.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	hub := event.NewHub()
	done := engine.Start(ctx, hub)
	hub.Publish(event.New("p", "run.completed", map[string]any{"run_id": "run-1", "status": "failed"}))
	select {
	case message := <-messages:
		if message.Fields["event_type"] != "run.completed" {
			t.Fatalf("message=%+v", message)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("notification was not delivered")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		got, _ := repos.AlertRule.Get(ctx, "p", "r")
		if got.LastSuccessAt != nil {
			cancel()
			<-done
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("last_success_at was not persisted")
}

// openRules opens an empty rule repository for project p.
func openRules(t *testing.T) alerting.Repository {
	t.Helper()
	repos, err := execstore.Open(storemod.DBConfig{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repos.Close() })
	if err := repos.Project.Create(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	return repos.AlertRule
}

type anyCredential struct{}

func (anyCredential) ValidateNotificationCredential(context.Context, string, string) error {
	return nil
}

func createRule(t *testing.T, repo alerting.Repository, req alerting.CreateRequest) *alerting.Rule {
	t.Helper()
	rule, err := alerting.NewService(repo, anyCredential{}, nil).Create(t.Context(), "p", "", req)
	if err != nil {
		t.Fatal(err)
	}
	return rule
}

func startEngine(t *testing.T, repo alerting.Repository, opener alerting.NotifierOpener) *event.Hub {
	t.Helper()
	engine := alerting.NewEngine(repo, testCredentialResolver{}, opener)
	if err := engine.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	hub := event.NewHub()
	done := engine.Start(ctx, hub)
	t.Cleanup(func() { cancel(); <-done })
	return hub
}

func waitRule(t *testing.T, repo alerting.Repository, id, what string, ok func(*alerting.Rule) bool) *alerting.Rule {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		rule, err := repo.Get(t.Context(), "p", id)
		if err != nil {
			t.Fatal(err)
		}
		if ok(rule) {
			return rule
		}
	}
	t.Fatalf("rule never got %s", what)
	return nil
}

func onRunFailure(name string) alerting.CreateRequest {
	return alerting.CreateRequest{Name: name, Source: alerting.SourceEvent, EventType: "run.completed", When: `fields.status == "failed"`, Notify: []string{"ops"}}
}

// Every failed run is its own occurrence: two failures in the same instant
// are two notifications. The second used to fall into the first's cooldown.
func TestEventRuleNotifiesEveryOccurrence(t *testing.T) {
	repo := openRules(t)
	createRule(t, repo, onRunFailure("failures"))
	messages := make(chan notify.Message, 4)
	hub := startEngine(t, repo, captureOpener{messages: messages})
	for _, id := range []string{"run-1", "run-2"} {
		hub.Publish(event.New("p", "run.completed", map[string]any{"run_id": id, "status": "failed"}))
	}
	got := map[any]bool{}
	for range 2 {
		select {
		case message := <-messages:
			got[message.Fields["event"].(map[string]any)["run_id"]] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("delivered %v, want run-1 and run-2", got)
		}
	}
	if !got["run-1"] || !got["run-2"] {
		t.Fatalf("delivered %v, want run-1 and run-2", got)
	}
}

// A metric condition matches at every recorded point; the cooldown bounds
// how often that notifies.
func TestMetricRuleNotifiesOncePerCooldown(t *testing.T) {
	repo := openRules(t)
	createRule(t, repo, alerting.CreateRequest{Name: "low", Source: alerting.SourceMetric, MetricKey: "acc", Condition: "< 0.8", Notify: []string{"ops"}})
	messages := make(chan notify.Message, 4)
	hub := startEngine(t, repo, captureOpener{messages: messages})
	for range 3 {
		hub.Publish(event.New("p", "metric.recorded", map[string]any{"key": "acc", "value": 0.5}))
	}
	select {
	case <-messages:
	case <-time.After(2 * time.Second):
		t.Fatal("metric rule did not notify")
	}
	select {
	case <-messages:
		t.Fatal("metric rule notified twice within its cooldown")
	case <-time.After(100 * time.Millisecond):
	}
}

// blockingOpener's notifiers wait until release is closed.
type blockingOpener struct{ release chan struct{} }

func (o blockingOpener) Open(string, map[string]string) (notify.Notifier, error) { return o, nil }
func (o blockingOpener) Send(context.Context, notify.Message) error {
	<-o.release
	return nil
}

// A notification dropped because the delivery queue is full stays visible on
// the rule after later deliveries succeed.
func TestDroppedNotificationStaysOnTheRule(t *testing.T) {
	repo := openRules(t)
	rule := createRule(t, repo, onRunFailure("failures"))
	opener := blockingOpener{release: make(chan struct{})}
	hub := startEngine(t, repo, opener)
	// The workers hold one delivery each and the queue the next 256; go on
	// until one is dropped.
	dropped := func() bool {
		got, err := repo.Get(t.Context(), "p", rule.ID)
		return err == nil && got.LastErrorAt != nil
	}
	for i := 0; i < 1000 && !dropped(); i++ {
		hub.Publish(event.New("p", "run.completed", map[string]any{"status": "failed"}))
		time.Sleep(time.Millisecond)
	}
	if !dropped() {
		t.Fatal("no drop was recorded")
	}
	close(opener.release)
	got := waitRule(t, repo, rule.ID, "a later success", func(r *alerting.Rule) bool {
		return r.LastSuccessAt != nil && r.LastSuccessAt.After(*r.LastErrorAt)
	})
	if !strings.Contains(got.LastError, "queue is full") {
		t.Fatalf("last_error = %q after a later success, want the drop", got.LastError)
	}
}

func TestCooldownBelongsToMetricRules(t *testing.T) {
	repo := openRules(t)
	service := alerting.NewService(repo, anyCredential{}, nil)
	minute := int64(60)

	withCooldown := onRunFailure("refused")
	withCooldown.CooldownSeconds = &minute
	if _, err := service.Create(t.Context(), "p", "", withCooldown); !errors.Is(err, alerting.ErrInvalid) {
		t.Fatalf("create = %v, want ErrInvalid", err)
	}

	rule := createRule(t, repo, onRunFailure("failures"))
	if _, err := service.Patch(t.Context(), "p", rule.ID, alerting.PatchRequest{CooldownSeconds: &minute}); !errors.Is(err, alerting.ErrInvalid) {
		t.Fatalf("patch = %v, want ErrInvalid", err)
	}

	// Changing the source drops what belonged to the old one.
	metric, eventSource := alerting.SourceMetric, alerting.SourceEvent
	key, condition, eventType := "acc", "< 0.8", "run.completed"
	patched, err := service.Patch(t.Context(), "p", rule.ID, alerting.PatchRequest{Source: &metric, MetricKey: &key, Condition: &condition})
	if err != nil || patched.CooldownSeconds == nil || *patched.CooldownSeconds != alerting.DefaultCooldownSeconds {
		t.Fatalf("event to metric = %+v, %v; want the default cooldown", patched, err)
	}
	patched, err = service.Patch(t.Context(), "p", rule.ID, alerting.PatchRequest{Source: &eventSource, EventType: &eventType})
	if err != nil || patched.CooldownSeconds != nil {
		t.Fatalf("metric to event = %+v, %v; want no cooldown", patched, err)
	}
	stored, err := repo.Get(t.Context(), "p", rule.ID)
	if err != nil || stored.CooldownSeconds != nil {
		t.Fatalf("stored = %+v, %v; want no cooldown", stored, err)
	}
}
