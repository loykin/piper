package k8s

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// PodFailureReason says why a long-running workload that is not ready has
// failed, or "" when it is still starting: a container has exited, now or
// before its present restart, or its image cannot be pulled. Neither shows on
// the Deployment or StatefulSet, whose ready count only stays low.
//
// It does not look for CrashLoopBackOff: while a container waits for its
// restart the kubelet reports it as terminated or as waiting, and both happen
// within one crash loop.
func PodFailureReason(ctx context.Context, client kubernetes.Interface, namespace string, selector *metav1.LabelSelector) string {
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: metav1.FormatLabelSelector(selector)})
	if err != nil {
		return ""
	}
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil {
			continue // the previous version, being stopped
		}
		for _, cs := range pod.Status.InitContainerStatuses {
			if reason := containerFailure(cs); reason != "" {
				return reason
			}
		}
		for _, cs := range pod.Status.ContainerStatuses {
			if reason := containerFailure(cs); reason != "" {
				return reason
			}
		}
	}
	return ""
}

// containerFailure skips a ready container; an init container that finished
// its work is one.
func containerFailure(cs corev1.ContainerStatus) string {
	if cs.Ready {
		return ""
	}
	if w := cs.State.Waiting; w != nil && (w.Reason == "ImagePullBackOff" || w.Reason == "ErrImagePull") {
		return withMessage(fmt.Sprintf("container %s: %s", cs.Name, w.Reason), w.Message)
	}
	exit := cs.State.Terminated
	if exit == nil {
		exit = cs.LastTerminationState.Terminated
	}
	if exit == nil {
		return ""
	}
	reason := fmt.Sprintf("container %s exited with code %d", cs.Name, exit.ExitCode)
	if exit.Reason != "" && exit.Reason != "Error" {
		reason += " (" + exit.Reason + ")"
	}
	return withMessage(reason, exit.Message)
}

func withMessage(reason, message string) string {
	if message == "" {
		return reason
	}
	return reason + ": " + message
}
