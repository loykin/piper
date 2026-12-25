package k8s

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPodFailureReason(t *testing.T) {
	exited := func(code int32, reason, message string) corev1.ContainerState {
		return corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Reason: reason, Message: message}}
	}
	waiting := func(reason, message string) corev1.ContainerState {
		return corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}}
	}
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	const crash = "container main exited with code 1"
	deleted := metav1.NewTime(time.Now())

	cases := map[string]struct {
		pod  corev1.Pod
		main corev1.ContainerStatus
		init corev1.ContainerStatus
		want string
	}{
		"first start":                        {main: corev1.ContainerStatus{State: running}},
		"being created":                      {main: corev1.ContainerStatus{State: waiting("ContainerCreating", "")}},
		"init container done":                {init: corev1.ContainerStatus{Ready: true, State: exited(0, "Completed", "")}, main: corev1.ContainerStatus{State: running}},
		"crash loop shown as terminated":     {main: corev1.ContainerStatus{State: exited(1, "Error", "")}, want: crash},
		"crash loop shown as waiting":        {main: corev1.ContainerStatus{State: waiting("CrashLoopBackOff", "back-off 10s"), LastTerminationState: exited(1, "Error", "")}, want: crash},
		"crash loop, container up again":     {main: corev1.ContainerStatus{State: running, LastTerminationState: exited(1, "Error", "")}, want: crash},
		"ready again":                        {main: corev1.ContainerStatus{Ready: true, State: running, LastTerminationState: exited(1, "Error", "")}},
		"a server that ends without error":   {main: corev1.ContainerStatus{State: exited(0, "Completed", "")}, want: "container main exited with code 0 (Completed)"},
		"command not found":                  {main: corev1.ContainerStatus{State: waiting("RunContainerError", ""), LastTerminationState: exited(128, "StartError", "no such file")}, want: "container main exited with code 128 (StartError): no such file"},
		"image cannot be pulled":             {main: corev1.ContainerStatus{State: waiting("ErrImagePull", "not found")}, want: "container main: ErrImagePull: not found"},
		"model download failed":              {init: corev1.ContainerStatus{State: exited(1, "Error", "")}, main: corev1.ContainerStatus{State: waiting("PodInitializing", "")}, want: "container init exited with code 1"},
		"previous version, still being shut": {pod: corev1.Pod{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &deleted, Finalizers: []string{"x"}}}, main: corev1.ContainerStatus{State: exited(143, "Error", "")}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			pod := tc.pod
			pod.Name, pod.Namespace, pod.Labels = "p", "ns", map[string]string{"app": "a"}
			tc.main.Name, tc.init.Name = "main", "init"
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{tc.main}
			pod.Status.InitContainerStatuses = []corev1.ContainerStatus{tc.init}
			got := PodFailureReason(context.Background(), fake.NewSimpleClientset(&pod), "ns", &metav1.LabelSelector{MatchLabels: map[string]string{"app": "a"}})
			if got != tc.want {
				t.Fatalf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}
