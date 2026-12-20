package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/loykin/piper/internal/manifest"
	k8smanifest "github.com/loykin/piper/internal/manifest/k8s"
	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/proto"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func makeTask(runID, stepName string, step pipeline.Step, pl pipeline.Pipeline) *proto.Task {
	stepJSON, _ := json.Marshal(step)
	plJSON, _ := json.Marshal(pl)
	return &proto.Task{
		ID:       runID + ":" + stepName,
		RunID:    runID,
		StepName: stepName,
		Step:     stepJSON,
		Pipeline: plJSON,
	}
}

var testDirs = StepDirs{Input: "/piper-inputs", Output: "/piper-outputs"}

func mustBuildJob(t *testing.T, l *Launcher, task *proto.Task, image string, agentArgs []string, extraEnv ...[]string) *batchv1.Job {
	t.Helper()
	job, err := l.buildJob(task, image, testDirs, agentArgs, extraEnv...)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// ─── sanitizeName ─────────────────────────────────────────────────────────────

func TestSanitizeName_basic(t *testing.T) {
	cases := []struct{ in, want string }{
		{"hello-world", "hello-world"},
		{"My_Step", "my-step"},
		{"run-123:data-prep", "run-123-data-prep"},
		{"a", "a"},
	}
	for _, c := range cases {
		if got := k8smanifest.SafeName(c.in); got != c.want {
			t.Errorf("sanitizeName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSanitizeName_truncate(t *testing.T) {
	long := "piper-run-1234567890-very-long-step-name-that-exceeds-sixty-three-characters"
	got := k8smanifest.SafeName(long)
	if len(got) > 63 {
		t.Errorf("sanitizeName should truncate to 63 chars, got %d: %q", len(got), got)
	}
}

func TestSanitizeName_noLeadingTrailingHyphen(t *testing.T) {
	got := k8smanifest.SafeName("--hello--")
	if len(got) > 0 && (got[0] == '-' || got[len(got)-1] == '-') {
		t.Errorf("sanitizeName should not start/end with hyphen, got %q", got)
	}
}

// ─── jobName ──────────────────────────────────────────────────────────────────

func TestJobName_format(t *testing.T) {
	task := &proto.Task{RunID: "run-123", StepName: "data-prep"}
	name := jobName(task)
	if len(name) == 0 {
		t.Fatal("empty job name")
	}
	if len(name) > 63 {
		t.Errorf("job name too long: %d", len(name))
	}
}

func TestJobName_includesRetryAttempt(t *testing.T) {
	first := jobName(&proto.Task{RunID: "run-123", StepName: "data-prep", Attempt: 1})
	retry := jobName(&proto.Task{RunID: "run-123", StepName: "data-prep", Attempt: 2})
	if first == retry {
		t.Fatalf("retry job name should differ from first attempt: %q", retry)
	}
	if retry != "piper-run-123-data-prep-a2" {
		t.Fatalf("retry job name = %q, want piper-run-123-data-prep-a2", retry)
	}
}

// A long run ID + step name pushes the attempt suffix past 63 characters;
// each attempt must still get its own Job name.
func TestJobName_longNamesKeepAttemptsDistinct(t *testing.T) {
	task := &proto.Task{RunID: "run-0123456789abcdef0123456789abcdef", StepName: "a-very-long-training-step-name"}
	task.Attempt = 1
	first := jobName(task)
	task.Attempt = 2
	retry := jobName(task)
	if len(first) > 63 || len(retry) > 63 {
		t.Fatalf("job names exceed 63 chars: %q, %q", first, retry)
	}
	if first == retry {
		t.Fatalf("attempts 1 and 2 collided on job name %q", first)
	}
}

// ─── buildJob ─────────────────────────────────────────────────────────────────

func TestBuildJob_structure(t *testing.T) {
	ttl := int32(300)
	l := &Launcher{cfg: Config{
		AgentImage:       "piper/agent:latest",
		Namespace:        "ml",
		TTLAfterFinished: &ttl,
	}}
	task := &proto.Task{RunID: "run-1", StepName: "train"}
	job := mustBuildJob(t, l, task, "pytorch:latest", []string{agentSubcmd, agentExecSubcmd, "--result-file=/dev/termination-log"})

	if job.Namespace != "ml" {
		t.Errorf("namespace = %q, want ml", job.Namespace)
	}
	if *job.Spec.TTLSecondsAfterFinished != 300 {
		t.Errorf("TTL = %v, want 300", job.Spec.TTLSecondsAfterFinished)
	}
	if *job.Spec.BackoffLimit != 0 {
		t.Errorf("BackoffLimit should be 0, got %d", *job.Spec.BackoffLimit)
	}

	initContainers := job.Spec.Template.Spec.InitContainers
	if len(initContainers) != 1 {
		t.Fatalf("want 1 initContainer, got %d", len(initContainers))
	}
	if initContainers[0].Image != "piper/agent:latest" {
		t.Errorf("initContainer image = %q", initContainers[0].Image)
	}
	if got := initContainers[0].Command; len(got) < 3 || got[1] != agentBinarySrc || got[2] != agentBinaryDst {
		t.Errorf("initContainer command = %v, want [cp %s %s]", got, agentBinarySrc, agentBinaryDst)
	}

	containers := job.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("want 1 container, got %d", len(containers))
	}
	if containers[0].Image != "pytorch:latest" {
		t.Errorf("container image = %q, want pytorch:latest", containers[0].Image)
	}
	if got := containers[0].Command; len(got) != 1 || got[0] != agentBinaryDst {
		t.Errorf("container command = %v, want [%s]", got, agentBinaryDst)
	}
}

func TestBuildJob_agentPullPolicyDoesNotControlStepImage(t *testing.T) {
	l := &Launcher{cfg: Config{
		AgentImage:           "piper/agent:latest",
		AgentImagePullPolicy: string(corev1.PullNever),
	}}
	task := &proto.Task{RunID: "r", StepName: "s"}
	job := mustBuildJob(t, l, task, "alpine:3.20", []string{agentSubcmd, agentExecSubcmd, "--task-file=/piper-task/task.json"})

	init := job.Spec.Template.Spec.InitContainers[0]
	if init.ImagePullPolicy != corev1.PullNever {
		t.Fatalf("agent init pull policy = %q, want Never", init.ImagePullPolicy)
	}
	step := job.Spec.Template.Spec.Containers[0]
	if step.ImagePullPolicy != corev1.PullIfNotPresent {
		t.Fatalf("step pull policy = %q, want IfNotPresent", step.ImagePullPolicy)
	}
}

func TestBuildJob_volumeMounts(t *testing.T) {
	l := &Launcher{cfg: Config{AgentImage: "piper/agent:latest"}}
	task := &proto.Task{RunID: "r", StepName: "s"}
	job := mustBuildJob(t, l, task, "python:3.11", nil)

	volumes := job.Spec.Template.Spec.Volumes
	volumeNames := map[string]bool{}
	for _, v := range volumes {
		volumeNames[v.Name] = true
	}
	for _, name := range []string{"piper-tools", "piper-outputs", "piper-inputs"} {
		if !volumeNames[name] {
			t.Errorf("missing volume %q", name)
		}
	}

	mounts := job.Spec.Template.Spec.Containers[0].VolumeMounts
	mountNames := map[string]bool{}
	for _, m := range mounts {
		mountNames[m.Name] = true
	}
	for _, name := range []string{"piper-tools", "piper-outputs", "piper-inputs"} {
		if !mountNames[name] {
			t.Errorf("container missing volumeMount %q", name)
		}
	}
}

func TestBuildJob_stepRuntimeOptions(t *testing.T) {
	l := &Launcher{cfg: Config{AgentImage: "piper/agent:latest"}}
	step := pipeline.Step{
		Name: "train",
		Options: manifest.SpecOptions{Env: []manifest.EnvVar{
			{Name: "MASTER_ADDR", Value: "trainer-0"},
			{Name: "WORLD_SIZE", Value: "4"},
		}},
		Driver: manifest.DriverSpec{
			K8s: &manifest.DriverK8sSpec{
				Resources: manifest.ResourceSpec{CPU: "2", Memory: "4Gi", GPU: "1"},
				PodTemplate: func() corev1.PodTemplateSpec {
					var tpl corev1.PodTemplateSpec
					tpl.Spec.NodeSelector = map[string]string{"accelerator": "nvidia-a100"}
					tpl.Spec.Tolerations = []corev1.Toleration{{
						Key:      "nvidia.com/gpu",
						Operator: "Exists",
						Effect:   "NoSchedule",
					}}
					return tpl
				}(),
			},
		},
	}
	task := makeTask("run-1", "train", step, pipeline.Pipeline{})

	job := mustBuildJob(t, l, task, "python:3.11", nil)
	podSpec := job.Spec.Template.Spec
	container := podSpec.Containers[0]

	env := map[string]string{}
	for _, item := range container.Env {
		env[item.Name] = item.Value
	}
	if env["MASTER_ADDR"] != "trainer-0" || env["WORLD_SIZE"] != "4" {
		t.Fatalf("container env = %#v", container.Env)
	}
	gpuLimit := container.Resources.Limits[corev1.ResourceName("nvidia.com/gpu")]
	if got := gpuLimit.String(); got != "1" {
		t.Fatalf("gpu limit = %q, want 1", got)
	}
	cpuRequest := container.Resources.Requests[corev1.ResourceCPU]
	if got := cpuRequest.String(); got != "2" {
		t.Fatalf("cpu request = %q, want 2", got)
	}
	memoryLimit := container.Resources.Limits[corev1.ResourceMemory]
	if got := memoryLimit.String(); got != "4Gi" {
		t.Fatalf("memory limit = %q, want 4Gi", got)
	}
	if podSpec.NodeSelector["accelerator"] != "nvidia-a100" {
		t.Fatalf("nodeSelector = %#v", podSpec.NodeSelector)
	}
	if len(podSpec.Tolerations) != 1 || podSpec.Tolerations[0].Key != "nvidia.com/gpu" || podSpec.Tolerations[0].Operator != corev1.TolerationOpExists {
		t.Fatalf("tolerations = %#v", podSpec.Tolerations)
	}
}

func TestBuildJob_activeDeadlineSecondsFromStepTimeout(t *testing.T) {
	l := &Launcher{cfg: Config{AgentImage: "piper/agent:latest"}}
	step := pipeline.Step{Name: "train", Options: manifest.SpecOptions{Timeout: 300}}
	task := makeTask("run-1", "train", step, pipeline.Pipeline{})

	job := mustBuildJob(t, l, task, "python:3.11", nil)
	if job.Spec.ActiveDeadlineSeconds == nil {
		t.Fatal("ActiveDeadlineSeconds is nil, want set from step.options.timeout")
	}
	if got := *job.Spec.ActiveDeadlineSeconds; got != 300 {
		t.Fatalf("ActiveDeadlineSeconds = %d, want 300", got)
	}
}

func TestBuildJob_activeDeadlineSecondsOmittedWhenTimeoutZero(t *testing.T) {
	l := &Launcher{cfg: Config{AgentImage: "piper/agent:latest"}}
	step := pipeline.Step{Name: "train"}
	task := makeTask("run-1", "train", step, pipeline.Pipeline{})

	job := mustBuildJob(t, l, task, "python:3.11", nil)
	if job.Spec.ActiveDeadlineSeconds != nil {
		t.Fatalf("ActiveDeadlineSeconds = %v, want nil for options.timeout=0", *job.Spec.ActiveDeadlineSeconds)
	}
}

func TestBuildJob_invalidResourcesReturnsError(t *testing.T) {
	l := &Launcher{cfg: Config{AgentImage: "piper/agent:latest"}}
	step := pipeline.Step{
		Name: "train",
		Driver: manifest.DriverSpec{
			K8s: &manifest.DriverK8sSpec{
				Resources: manifest.ResourceSpec{CPU: "2 cores"},
			},
		},
	}
	task := makeTask("run-1", "train", step, pipeline.Pipeline{})

	if _, err := l.buildJob(task, "python:3.11", testDirs, nil); err == nil {
		t.Fatal("buildJob returned nil error for invalid k8s resources")
	}
}

func TestCancelRunDeletesJobsByRunLabel(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	l := &Launcher{cfg: Config{Namespace: "default"}, clientset: clientset}

	runTask := &proto.Task{RunID: "run-1", StepName: "train"}
	otherTask := &proto.Task{RunID: "run-2", StepName: "train"}
	if _, err := clientset.BatchV1().Jobs("default").Create(context.Background(), mustBuildJob(t, l, runTask, "python:3.11", nil), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := clientset.BatchV1().Jobs("default").Create(context.Background(), mustBuildJob(t, l, otherTask, "python:3.11", nil), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := l.CancelRun(context.Background(), "run-1"); err != nil {
		t.Fatal(err)
	}
	jobs, err := clientset.BatchV1().Jobs("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 1 || jobs.Items[0].Labels["piper.io/run-id"] != "run-2" {
		t.Fatalf("remaining jobs = %#v, want only run-2", jobs.Items)
	}
}

// Every Job delete must request background propagation: batch/v1's server
// default is OrphanDependents, and the fake clientset has no GC to catch that,
// so assert on the recorded DeleteOptions instead.
func TestJobDeletesUseBackgroundPropagation(t *testing.T) {
	for _, tc := range []struct {
		name string
		del  func(l *Launcher, jobName string) error
	}{
		{"DeleteJob", func(l *Launcher, jobName string) error { return l.DeleteJob(context.Background(), jobName) }},
		{"CancelRun", func(l *Launcher, _ string) error { return l.CancelRun(context.Background(), "run-1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientset := fake.NewSimpleClientset()
			l := &Launcher{cfg: Config{Namespace: "default"}, clientset: clientset}
			job := mustBuildJob(t, l, &proto.Task{RunID: "run-1", StepName: "train"}, "python:3.11", nil)
			if _, err := clientset.BatchV1().Jobs("default").Create(context.Background(), job, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := tc.del(l, job.Name); err != nil {
				t.Fatal(err)
			}
			var sawJobDelete bool
			for _, action := range clientset.Actions() {
				da, ok := action.(k8stesting.DeleteAction)
				if !ok || action.GetResource().Resource != "jobs" {
					continue
				}
				sawJobDelete = true
				policy := da.GetDeleteOptions().PropagationPolicy
				if policy == nil || *policy != metav1.DeletePropagationBackground {
					t.Fatalf("job delete PropagationPolicy = %v, want Background", policy)
				}
			}
			if !sawJobDelete {
				t.Fatal("no job delete action recorded")
			}
		})
	}
}

func TestCancelRunContinuesAfterOneJobDeleteFails(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	l := &Launcher{cfg: Config{Namespace: "default"}, clientset: clientset}

	task1 := &proto.Task{RunID: "run-1", StepName: "train"}
	task2 := &proto.Task{RunID: "run-1", StepName: "evaluate"}
	job1 := mustBuildJob(t, l, task1, "python:3.11", nil)
	job2 := mustBuildJob(t, l, task2, "python:3.11", nil)
	if _, err := clientset.BatchV1().Jobs("default").Create(context.Background(), job1, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := clientset.BatchV1().Jobs("default").Create(context.Background(), job2, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	failedName := job1.Name
	clientset.PrependReactor("delete", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if da, ok := action.(k8stesting.DeleteAction); ok && da.GetName() == failedName {
			return true, nil, errors.New("delete job failed")
		}
		return false, nil, nil
	})

	err := l.CancelRun(context.Background(), "run-1")
	if err == nil {
		t.Fatal("expected CancelRun to return the accumulated delete error")
	}

	jobs, listErr := clientset.BatchV1().Jobs("default").List(context.Background(), metav1.ListOptions{})
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(jobs.Items) != 1 || jobs.Items[0].Name != failedName {
		t.Fatalf("jobs after partial-failure cancel = %#v, want only the failed-to-delete job %q to remain", jobs.Items, failedName)
	}
}

func TestReconcileJobsReportsFailedJob(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	l := &Launcher{cfg: Config{Namespace: "default"}, clientset: clientset}
	task := &proto.Task{ID: "run-1:train", RunID: "run-1", StepName: "train", Attempt: 1}
	job := mustBuildJob(t, l, task, "python:3.11", nil)
	job.Status.Conditions = []batchv1.JobCondition{{
		Type:    batchv1.JobFailed,
		Status:  corev1.ConditionTrue,
		Reason:  "BackoffLimitExceeded",
		Message: "job failed",
	}}
	if _, err := clientset.BatchV1().Jobs("default").Create(context.Background(), job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	l.watchJob(job.Name, task)

	var gotTaskID, gotStatus, gotErr string
	l.ReconcileJobs(context.Background(), func(_ context.Context, result proto.TaskResult) error {
		gotTaskID = result.TaskID
		gotStatus = result.Status
		gotErr = result.Error
		return nil
	})
	if gotTaskID != task.ID || gotStatus != proto.TaskStatusFailed || gotErr != "job failed" {
		t.Fatalf("report = (%q, %q, %q), want (%q, %q, %q)", gotTaskID, gotStatus, gotErr, task.ID, proto.TaskStatusFailed, "job failed")
	}
	if len(l.watched) != 0 {
		t.Fatalf("failed job remained watched: %#v", l.watched)
	}
}

func TestRecoverJobsRestoresActiveTaskIDs(t *testing.T) {
	client := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "job-1",
				Namespace: "jobs",
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "piper",
					"piper.io/runtime-id":          "Worker-1",
				},
				Annotations: map[string]string{
					"piper.io/task-id": "run-1:step-1",
					"piper.io/attempt": "3",
				},
			},
		},
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "other-worker-job",
				Namespace: "jobs",
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "piper",
					"piper.io/runtime-id":          "worker-2",
				},
				Annotations: map[string]string{
					"piper.io/task-id": "run-2:step-1",
				},
			},
		},
	)
	launcher := NewWithClient(Config{Namespace: "jobs", RuntimeID: "Worker 1"}, client)

	launcher.RecoverJobs(context.Background(), nil)
	taskIDs := launcher.ActiveTaskIDs()
	if len(taskIDs) != 1 || taskIDs[0] != "run-1:step-1" {
		t.Fatalf("active task IDs = %v", taskIDs)
	}
	launcher.mu.Lock()
	rec := launcher.watched["job-1"]
	launcher.mu.Unlock()
	if rec.RuntimeID != "Worker 1" {
		t.Fatalf("runtime ID = %q, want Worker 1", rec.RuntimeID)
	}
	if rec.Attempt != 3 {
		t.Fatalf("attempt = %d, want 3", rec.Attempt)
	}
}

func TestRecoverJobsDoesNotWatchUnknownDBTask(t *testing.T) {
	client := fake.NewSimpleClientset(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{
		Name: "orphan", Namespace: "jobs",
		Labels:      map[string]string{"app.kubernetes.io/managed-by": "piper"},
		Annotations: map[string]string{"piper.io/task-id": "lost-run:train"},
	}})
	launcher := NewWithClient(Config{Namespace: "jobs"}, client)
	launcher.RecoverJobs(context.Background(), func(string) bool { return false })
	if got := launcher.ActiveTaskIDs(); len(got) != 0 {
		t.Fatalf("orphan task was recovered: %v", got)
	}
	if _, err := client.BatchV1().Jobs("jobs").Get(context.Background(), "orphan", metav1.GetOptions{}); err != nil {
		t.Fatalf("orphan should be preserved for explicit cleanup: %v", err)
	}
}

func TestCreateJobUsesPreparedExecutionContract(t *testing.T) {
	step := pipeline.Step{
		Name:   "train",
		Run:    pipeline.Run{Command: []string{"sh", "-c", "echo train"}},
		Driver: manifest.DriverSpec{K8s: &manifest.DriverK8sSpec{Image: "python:3.11"}},
	}
	pl := pipeline.Pipeline{Metadata: manifest.ObjectMeta{Name: "pipe"}}
	task := makeTask("run-1", "train", step, pl)
	task.RunParams = map[string]any{"lr": "0.2"}
	task.Attempt = 2

	l := &Launcher{
		cfg: Config{
			AgentImage:           "loykin/piper:agent",
			AgentImagePullPolicy: "Always",
			Namespace:            "default",
		},
		clientset: fake.NewSimpleClientset(),
	}
	preparedArgs := []string{
		"agent",
		"exec",
		"--task-file=/piper-task/task.json",
		"--result-file=/dev/termination-log",
	}
	if _, err := l.CreateJob(context.Background(), task, "", "python:3.11", testDirs, preparedArgs, nil); err != nil {
		t.Fatal(err)
	}

	jobs, err := l.clientset.BatchV1().Jobs("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs.Items))
	}
	job := jobs.Items[0]
	if job.Name != "piper-run-1-train-a2" {
		t.Fatalf("job name = %q, want piper-run-1-train-a2", job.Name)
	}
	if got := *job.Spec.BackoffLimit; got != 0 {
		t.Fatalf("BackoffLimit = %d, want 0", got)
	}
	init := job.Spec.Template.Spec.InitContainers[0]
	if init.Image != "loykin/piper:agent" {
		t.Fatalf("init image = %q", init.Image)
	}
	if init.ImagePullPolicy != "Always" {
		t.Fatalf("init pull policy = %q, want Always", init.ImagePullPolicy)
	}
	stepContainer := job.Spec.Template.Spec.Containers[0]
	if stepContainer.Image != "python:3.11" {
		t.Fatalf("step image = %q, want python:3.11", stepContainer.Image)
	}
	if !hasArg(stepContainer.Args, "--task-file=/piper-task/task.json") {
		t.Fatalf("agent args missing --task-file: %v", stepContainer.Args)
	}
	if hasArgPrefix(stepContainer.Args, "--task=") {
		t.Fatalf("agent args must not expose task payload: %v", stepContainer.Args)
	}
	if hasArgPrefix(stepContainer.Args, "--master=") {
		t.Fatalf("job pod must not receive a master URL: %v", stepContainer.Args)
	}
	if hasArg(stepContainer.Args, "--") || hasArg(stepContainer.Args, "echo") || hasArg(stepContainer.Args, "train") {
		t.Fatalf("launcher must not append command override args: %v", stepContainer.Args)
	}
	// Non-root step images (jupyter/* runs as UID 1000) must be able to read
	// the root-owned task file.
	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.Name == "piper-task" && (v.Secret == nil || v.Secret.DefaultMode == nil || *v.Secret.DefaultMode&0o004 == 0) {
			t.Fatalf("piper-task secret volume must be world-readable, got %+v", v.Secret)
		}
	}

	if job.Spec.Template.Spec.RestartPolicy != "Never" {
		t.Fatalf("restart policy = %q, want Never", job.Spec.Template.Spec.RestartPolicy)
	}
}

func TestCreateJobOwnerReferenceFailureRollsBackSecretAndJob(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("update", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("update secret failed")
	})
	l := &Launcher{
		cfg:       Config{AgentImage: "loykin/piper:agent", Namespace: "default"},
		clientset: client,
	}
	task := makeTask("run-1", "train", pipeline.Step{Name: "train"}, pipeline.Pipeline{})

	if _, err := l.CreateJob(context.Background(), task, "", "python:3.11", testDirs, []string{"agent", "exec", "--task-file=/piper-task/task.json"}, nil); err == nil {
		t.Fatal("CreateJob returned nil error")
	}
	jobs, err := client.BatchV1().Jobs("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs.Items) != 0 {
		t.Fatalf("jobs remained after owner ref failure: %#v", jobs.Items)
	}
	secrets, err := client.CoreV1().Secrets("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets.Items) != 0 {
		t.Fatalf("secrets remained after owner ref failure: %#v", secrets.Items)
	}
}

func hasArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func hasArgPrefix(args []string, prefix string) bool {
	for _, arg := range args {
		if len(arg) >= len(prefix) && arg[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}
