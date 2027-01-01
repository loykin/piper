package statsstore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"
)

func integrationURL(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Skipf("%s is not set", name)
	}
	return value
}

func TestDockerElasticsearchIntegration(t *testing.T) {
	raw := integrationURL(t, "PIPER_TEST_ELASTICSEARCH_URL")
	ctx := context.Background()
	backend, err := openElasticsearch(raw, Login{}, 2*time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	project := "docker-es"
	defer func() {
		_ = backend.PurgeProjectMetrics(ctx, project)
	}()
	now := time.Now().UTC().Truncate(time.Millisecond)
	points := []MetricPoint{{ID: 1, EventID: "es-1", ProjectID: project, RunID: "run", StepName: "step", Key: "loss", Value: .5, Ts: now}, {ID: 2, EventID: "es-2", ProjectID: project, RunID: "run", StepName: "step", Key: "accuracy", Value: .9, Ts: now}}
	if err = backend.AppendMetrics(ctx, points); err != nil {
		t.Fatal(err)
	}
	if err = backend.AppendMetrics(ctx, points[:1]); err != nil {
		t.Fatal(err)
	}
	first, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Keys: []string{"loss"}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Points) != 1 || first.Points[0].EventID != "es-1" {
		t.Fatalf("first=%+v", first)
	}
	all, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Points) != 2 {
		t.Fatalf("dedup/order page=%+v", all)
	}
	pageOne, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 1})
	if err != nil || pageOne.NextCursor == "" {
		t.Fatalf("first cursor page=%+v err=%v", pageOne, err)
	}
	pageTwo, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Cursor: pageOne.NextCursor, Limit: 1})
	if err != nil || len(pageTwo.Points) != 1 || pageTwo.Points[0].ID != 2 {
		t.Fatalf("second cursor page=%+v err=%v", pageTwo, err)
	}
	checkLatestAcrossSteps(t, backend, project)
	if err = backend.PurgeRunMetrics(ctx, project, []string{"run", "none"}); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
	if err = backend.PurgeProjectMetrics(ctx, project); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
}

func TestDockerClickHouseIntegration(t *testing.T) {
	raw := integrationURL(t, "PIPER_TEST_CLICKHOUSE_URL")
	ctx := context.Background()
	credential := Login{Username: os.Getenv("PIPER_TEST_CLICKHOUSE_USER"), Password: os.Getenv("PIPER_TEST_CLICKHOUSE_PASSWORD")}
	backend, err := openClickHouse(raw, credential, 2*time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	project := "docker-ch"
	defer func() {
		_ = backend.PurgeProjectMetrics(ctx, project)
	}()
	now := time.Now().UTC().Truncate(time.Millisecond)
	points := []MetricPoint{{ID: 1, EventID: "ch-1", ProjectID: project, RunID: "run", StepName: "step", Key: "loss", Value: .5, Ts: now}, {ID: 2, EventID: "ch-2", ProjectID: project, RunID: "run", StepName: "step", Key: "accuracy", Value: .9, Ts: now}}
	if err = backend.AppendMetrics(ctx, points); err != nil {
		t.Fatal(err)
	}
	if err = backend.AppendMetrics(ctx, points[:1]); err != nil {
		t.Fatal(err)
	}
	page, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Points) != 1 || page.NextCursor == "" {
		t.Fatalf("page=%+v", page)
	}
	next, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Cursor: page.NextCursor, Limit: 1})
	if err != nil || len(next.Points) != 1 || next.Points[0].ID != 2 {
		t.Fatalf("next=%+v err=%v", next, err)
	}
	checkLatestAcrossSteps(t, backend, project)
	if err = backend.PurgeRunMetrics(ctx, project, []string{"run", "none"}); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
	if err = backend.PurgeProjectMetrics(ctx, project); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
}

func TestDockerInfluxDBIntegration(t *testing.T) {
	raw := integrationURL(t, "PIPER_TEST_INFLUXDB_URL")
	token := integrationURL(t, "PIPER_TEST_INFLUXDB_TOKEN")
	org := integrationURL(t, "PIPER_TEST_INFLUXDB_ORG")
	orgID := lookupInfluxOrgID(t, raw, org, token)
	backend, err := openInfluxDB(raw+"&org_id="+orgID, Login{Token: token}, 2*time.Hour, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	project := "docker-influx"
	defer func() { _ = backend.PurgeProjectMetrics(ctx, project) }()
	now := time.Now().UTC().Truncate(time.Millisecond)
	points := []MetricPoint{{ID: 1, EventID: "influx-1", ProjectID: project, RunID: "run", StepName: "step", Key: "loss", Value: .5, Ts: now}, {ID: 2, EventID: "influx-2", ProjectID: project, RunID: "run", StepName: "step", Key: "accuracy", Value: .9, Ts: now.Add(time.Millisecond)}}
	if err = backend.AppendMetrics(ctx, points); err != nil {
		t.Fatal(err)
	}
	if err = backend.AppendMetrics(ctx, points[:1]); err != nil {
		t.Fatal(err)
	}
	page, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Keys: []string{"loss"}, Limit: 10})
	if err != nil || len(page.Points) != 1 || page.Points[0].EventID != "influx-1" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	first, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 1})
	if err != nil || first.NextCursor == "" {
		t.Fatalf("first cursor page=%+v err=%v", first, err)
	}
	second, err := backend.QueryMetrics(ctx, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Cursor: first.NextCursor, Limit: 1})
	if err != nil || len(second.Points) != 1 || second.Points[0].ID != 2 {
		t.Fatalf("second cursor page=%+v err=%v", second, err)
	}
	checkLatestAcrossSteps(t, backend, project)
	if err = backend.PurgeRunMetrics(ctx, project, []string{"run", "none"}); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
	if err = backend.PurgeProjectMetrics(ctx, project); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run", StepName: "step", Limit: 10})
}

// A tag that differs for every point makes InfluxDB read and delete some thousand
// of them for longer than a request may take.
func TestDockerInfluxDBManyPoints(t *testing.T) {
	raw := integrationURL(t, "PIPER_TEST_INFLUXDB_URL")
	backend, err := openInfluxDB(raw, Login{Token: integrationURL(t, "PIPER_TEST_INFLUXDB_TOKEN")}, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	project := "docker-influx-many"
	now := time.Now().UTC().Truncate(time.Microsecond)
	points := make([]MetricPoint, 12000)
	for i := range points {
		// Twenty of one series share a time, and the clock of the step is ahead.
		points[i] = MetricPoint{ID: int64(i + 1), EventID: fmt.Sprintf(`e"%d`, i), ProjectID: project, RunID: "run", StepName: "step", Key: "loss", Value: float64(i), Ts: now.Add(time.Minute + time.Duration(i/20)*time.Microsecond)}
	}
	if err = backend.AppendMetrics(ctx, points); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	q := MetricQuery{ProjectID: project, RunID: "run", Limit: MaxPageLimit}
	var read []MetricPoint
	for {
		page, err := backend.QueryMetrics(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		read = append(read, page.Points...)
		if q.Cursor = page.NextCursor; q.Cursor == "" {
			break
		}
	}
	if !slices.Equal(read, points) {
		t.Fatalf("read %d of %d points, or others", len(read), len(points))
	}
	if err = backend.PurgeRunMetrics(ctx, project, []string{"run"}); err != nil {
		t.Fatal(err)
	}
	eventuallyEmptyMetrics(t, backend, MetricQuery{ProjectID: project, RunID: "run"})
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("reading and deleting took %v", took)
	}
}

func lookupInfluxOrgID(t *testing.T, raw, org, token string) string {
	t.Helper()
	h, _, err := newHTTPBackend(raw, Login{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	h.base.Path = ""
	h.tokenScheme = "Token"
	data, err := h.request(context.Background(), http.MethodGet, "api/v2/orgs", url.Values{"org": {org}}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Orgs []struct {
			ID string `json:"id"`
		} `json:"orgs"`
	}
	if err = json.Unmarshal(data, &response); err != nil || len(response.Orgs) != 1 {
		t.Fatalf("org lookup response=%s err=%v", data, err)
	}
	return response.Orgs[0].ID
}

func eventuallyEmptyMetrics(t *testing.T, backend MetricBackend, q MetricQuery) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		page, err := backend.QueryMetrics(context.Background(), q)
		if err == nil && len(page.Points) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("purged metrics remained visible")
}

func checkLatestAcrossSteps(t *testing.T, backend MetricBackend, project string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	err := backend.AppendMetrics(ctx, []MetricPoint{
		{ID: 3, EventID: "train-loss", ProjectID: project, RunID: "run", StepName: "step", Key: "loss", Value: .2, Ts: now},
		{ID: 4, EventID: "eval-loss", ProjectID: project, RunID: "run", StepName: "eval", Key: "loss", Value: .3, Ts: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := LatestMetrics(ctx, backend, MetricQuery{ProjectID: project, RunID: "run", Keys: []string{"loss"}})
	if err != nil || len(got) != 2 || got[0].ID != 3 || got[1].ID != 4 {
		t.Fatalf("latest loss by step = %+v, err=%v", got, err)
	}
}
