package k8sdriver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/pipeline"
	pdriver "github.com/loykin/piper/internal/pipeline/pipelinedriver"
	"github.com/loykin/piper/internal/pipeline/pipelinedriver/drivertest"
	agentpkg "github.com/loykin/piper/internal/pipeline/worker/agent"
	"github.com/loykin/piper/internal/proto"
)

var _ pdriver.Driver = (*Driver)(nil)

func TestDriverStartWaitUsesDriverResolvedExecution(t *testing.T) {
	client := fake.NewSimpleClientset()
	drv, err := New(Config{
		RuntimeID:  "worker-1",
		Namespaces: []string{"jobs"},
		AgentImage: "piper:test",
		K8sClient:  client,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := testTask(t, "jobs")
	task.Env = []string{"PIPER_GIT_USER=test-user", "PIPER_GIT_TOKEN=test-token"}
	task.Access = proto.Access{StorageURL: "http://piper:8080/store", Token: "ppt1.proj.mac"}

	handle, err := drv.Start(context.Background(), task, pdriver.ExecSpec{
		RuntimeKey: "worker-1-run-1-train-a1",
		Image:      "python:3.12", // pre-resolved by the worker layer
		Namespace:  "jobs",        // pre-resolved by the worker layer
		InputDir:   "/piper-inputs",
		OutputDir:  "/piper-outputs",
	})
	if err != nil {
		t.Fatal(err)
	}
	if handle.RuntimeKey == "" {
		t.Fatal("runtime key is empty")
	}
	job, err := client.BatchV1().Jobs("jobs").Get(context.Background(), handle.RuntimeKey, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := job.Spec.Template.Spec.InitContainers[0].Image; got != "piper:test" {
		t.Fatalf("agent image = %q", got)
	}
	if env := job.Spec.Template.Spec.Containers[0].Env; len(env) != 0 {
		t.Fatalf("job env = %#v", env)
	}
	args := job.Spec.Template.Spec.Containers[0].Args
	for _, want := range []string{
		"--task-file=/piper-task/task.json",
		"--result-file=/dev/termination-log",
	} {
		if !slices.Contains(args, want) {
			t.Fatalf("job args missing %q: %v", want, args)
		}
	}
	// Store access travels only in the task file (the per-task Secret),
	// never on argv or in env.
	for _, arg := range args {
		if strings.Contains(arg, "ppt1.proj.mac") || strings.Contains(arg, "/store") || strings.HasPrefix(arg, "--storage") {
			t.Fatalf("job args expose store access: %v", args)
		}
	}
	for _, notWant := range []string{"--git-user", "--git-token", "--task="} {
		for _, arg := range args {
			if strings.HasPrefix(arg, notWant) {
				t.Fatalf("job args must not expose git credentials as CLI flags: %v", args)
			}
		}
	}
	secret, err := client.CoreV1().Secrets("jobs").Get(context.Background(), handle.RuntimeKey+"-task", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(secret.Data["task.json"]), "test-token") {
		t.Fatal("task secret did not contain task env")
	}
	if !strings.Contains(string(secret.Data["task.json"]), "ppt1.proj.mac") {
		t.Fatal("task secret did not contain the task's store access")
	}

	resultData, err := agentpkg.WriteAgentResult(proto.TaskResult{
		TaskID:  task.ID,
		Attempt: 1,
		Status:  proto.TaskStatusDone,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods("jobs").Create(context.Background(), &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "job-pod",
			Namespace: "jobs",
			Labels:    map[string]string{"job-name": job.Name},
		},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "step",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				Message: string(resultData),
			}},
		}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	job.Status.Succeeded = 1
	if _, err := client.BatchV1().Jobs("jobs").UpdateStatus(context.Background(), job, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	drv.reconcileOnce(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	exit, err := drv.Wait(ctx, handle)
	if err != nil {
		t.Fatal(err)
	}
	if exit.Result == nil || exit.Result.Status != proto.TaskStatusDone {
		t.Fatalf("exit result = %#v", exit.Result)
	}
}

// A Job is only gone when the API says so: while it does not answer, the step
// is still waited for, and its result is collected once it does.
func TestDriverRecoverWaitsForTheAPI(t *testing.T) {
	const key = "worker-1-run-1-train-a1"
	for name, tc := range map[string]struct {
		job  bool
		want string
	}{"job succeeded meanwhile": {true, proto.TaskStatusDone}, "job is gone": {false, proto.TaskStatusFailed}} {
		t.Run(name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			if tc.job {
				result, err := agentpkg.WriteAgentResult(proto.TaskResult{TaskID: "run-1:train", Attempt: 1, Status: proto.TaskStatusDone})
				if err != nil {
					t.Fatal(err)
				}
				client = fake.NewSimpleClientset(
					&batchv1.Job{
						ObjectMeta: metav1.ObjectMeta{Name: key, Namespace: "jobs", Labels: map[string]string{k8smanifest.LabelManagedBy: k8smanifest.ManagedByPiper}},
						Status:     batchv1.JobStatus{Succeeded: 1},
					},
					&corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: "jobs", Labels: map[string]string{"job-name": key}},
						Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
							State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: string(result)}},
						}}},
					})
			}
			down := true
			client.PrependReactor("list", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
				return down, nil, errors.New("api unreachable")
			})
			drv, err := New(Config{RuntimeID: "worker-1", Namespaces: []string{"jobs"}, K8sClient: client})
			if err != nil {
				t.Fatal(err)
			}
			handle, err := drv.Recover(context.Background(), testTask(t, "jobs"), key)
			if err != nil {
				t.Fatal(err)
			}
			drv.reconcileOnce(context.Background())
			if n := len(drv.waiters[key]); n != 0 {
				t.Fatal("the step ended although the API did not answer")
			}
			down = false
			drv.reconcileOnce(context.Background())
			exit, err := drivertest.MustWait(t, context.Background(), drv, handle, 5*time.Second)
			if err != nil || exit.Result == nil || exit.Result.Status != tc.want {
				t.Fatalf("Wait = %+v, %v, want %s", exit.Result, err, tc.want)
			}
		})
	}
}

func TestDriverRejectsUnsafeTTL(t *testing.T) {
	ttl := int32(10)
	if _, err := New(Config{
		K8sClient:        fake.NewSimpleClientset(),
		TTLAfterFinished: &ttl,
	}); err == nil {
		t.Fatal("expected short TTL to be rejected")
	}
}

// TestK8sDriverCancelDuringStartDeletesJustCreatedJob mirrors worker.go
// dispatch's canceledMidStart sequence (Start followed immediately by Stop)
// and freezes the driver contract's "cancel during start" behavior.
func TestK8sDriverCancelDuringStartDeletesJustCreatedJob(t *testing.T) {
	client := fake.NewSimpleClientset()
	drv, err := New(Config{
		RuntimeID:  "worker-1",
		Namespaces: []string{"jobs"},
		AgentImage: "piper:test",
		K8sClient:  client,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := testTask(t, "jobs")
	handle, err := drv.Start(context.Background(), task, pdriver.ExecSpec{
		RuntimeKey: "worker-1-run-1-train-a1",
		Image:      "python:3.12",
		Namespace:  "jobs",
		InputDir:   "/piper-inputs",
		OutputDir:  "/piper-outputs",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := drv.Stop(context.Background(), handle, time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := client.BatchV1().Jobs("jobs").Get(context.Background(), handle.RuntimeKey, metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		t.Fatalf("Get job after Stop: err = %v, want NotFound", err)
	}
	drv.mu.Lock()
	_, hasWaiter := drv.waiters[handle.RuntimeKey]
	_, hasTaskKey := drv.taskToKey[task.ID]
	_, hasNamespace := drv.namespaceByKey[handle.RuntimeKey]
	drv.mu.Unlock()
	if hasWaiter || hasTaskKey || hasNamespace {
		t.Fatalf("driver state not forgotten after Stop: waiter=%v taskKey=%v namespace=%v", hasWaiter, hasTaskKey, hasNamespace)
	}
}

// TestK8sDriverCancelWhileRunningForgetsHandleBeforeStopCanActOnIt mirrors
// worker.go's cancelRun (cancel the shared ctx, then Stop the handle) and
// freezes the driver contract's "cancel while running" behavior — including a
// currently-real divergence from docker, not an idealized one: k8s's own
// Wait already calls forget() (clearing waiters/taskToKey/namespaceByKey) on
// its ctx-cancel branch. Because Stop() looks up the Job's namespace from
// that same namespaceByKey map, a Stop that arrives after Wait has already
// unblocked on ctx-cancel finds no namespace and errors out WITHOUT deleting
// the Job — the Job is orphaned in the cluster. This is the actual behavior
// today; fixing it is out of scope for this contract-freezing pass.
func TestK8sDriverCancelWhileRunningForgetsHandleBeforeStopCanActOnIt(t *testing.T) {
	client := fake.NewSimpleClientset()
	drv, err := New(Config{
		RuntimeID:  "worker-1",
		Namespaces: []string{"jobs"},
		AgentImage: "piper:test",
		K8sClient:  client,
	})
	if err != nil {
		t.Fatal(err)
	}
	task := testTask(t, "jobs")
	handle, err := drv.Start(context.Background(), task, pdriver.ExecSpec{
		RuntimeKey: "worker-1-run-1-train-a1",
		Image:      "python:3.12",
		Namespace:  "jobs",
		InputDir:   "/piper-inputs",
		OutputDir:  "/piper-outputs",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Already-cancelled ctx: deterministic — no reconcile ever signals the waiter channel.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := drivertest.MustWait(t, ctx, drv, handle, 2*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait err = %v, want context.Canceled", err)
	}
	drv.mu.Lock()
	_, hasWaiter := drv.waiters[handle.RuntimeKey]
	_, hasNamespace := drv.namespaceByKey[handle.RuntimeKey]
	drv.mu.Unlock()
	if hasWaiter || hasNamespace {
		t.Fatalf("k8s driver's Wait must forget the handle (waiter+namespace) on its own ctx-cancel branch: hasWaiter=%v hasNamespace=%v", hasWaiter, hasNamespace)
	}

	// A Stop arriving after forget() has already run cannot resolve a
	// namespace, so it errors and leaves the Job in place — it is not deleted.
	if err := drv.Stop(context.Background(), handle, time.Second); err == nil {
		t.Fatal("Stop succeeded after forget() already cleared namespaceByKey; expected the current namespace-required error")
	}
	if _, err := client.BatchV1().Jobs("jobs").Get(context.Background(), handle.RuntimeKey, metav1.GetOptions{}); err != nil {
		t.Fatalf("Job was unexpectedly deleted despite Stop erroring out: %v", err)
	}
}

func testTask(t *testing.T, namespace string) *proto.Task {
	t.Helper()
	pl := pipeline.Pipeline{}
	pl.Spec.Defaults = &pipeline.PipelineDefaults{
		Driver: manifest.DriverSpec{
			K8s: &manifest.DriverK8sSpec{
				Image:     "python:3.12",
				Namespace: namespace,
			},
		},
	}
	step := pipeline.Step{Name: "train"}
	step.Run.Command = []string{"python", "train.py"}
	stepJSON, err := json.Marshal(step)
	if err != nil {
		t.Fatal(err)
	}
	pipelineJSON, err := json.Marshal(pl)
	if err != nil {
		t.Fatal(err)
	}
	return &proto.Task{
		ID:       "run-1:train",
		RunID:    "run-1",
		StepName: "train",
		Attempt:  1,
		Step:     stepJSON,
		Pipeline: pipelineJSON,
	}
}
