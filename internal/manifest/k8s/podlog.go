package k8s

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/loykin/piper/internal/workloadlog"
)

// NewestPod returns the pod of the selector that was created last, or nil.
func NewestPod(ctx context.Context, client kubernetes.Interface, namespace string, selector *metav1.LabelSelector) (*corev1.Pod, error) {
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: metav1.FormatLabelSelector(selector)})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	var newest *corev1.Pod
	for i := range pods.Items {
		if pod := &pods.Items[i]; newest == nil || newest.CreationTimestamp.Before(&pod.CreationTimestamp) {
			newest = pod
		}
	}
	return newest, nil
}

// ReadPodLog reads the log of a pod's container as workloadlog.Read does. The
// cursor is the pod and the line's time. A container that has not started has no
// lines yet.
func ReadPodLog(ctx context.Context, client kubernetes.Interface, pod *corev1.Pod, container, cursor string, follow bool, emit func(workloadlog.Line) error) error {
	opts := &corev1.PodLogOptions{Container: container, Follow: follow, Timestamps: true}
	var after time.Time
	if uid, at, _ := strings.Cut(cursor, "/"); uid == string(pod.UID) {
		if after, _ = time.Parse(time.RFC3339Nano, at); !after.IsZero() {
			opts.SinceTime = &metav1.Time{Time: after} // in whole seconds
		}
	}
	body, err := client.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, opts).Stream(ctx)
	if k8serrors.IsNotFound(err) || k8serrors.IsBadRequest(err) { // gone, or "waiting to start"
		return nil
	}
	if err != nil {
		return fmt.Errorf("pod log: %w", err)
	}
	defer func() { _ = body.Close() }()

	reader := bufio.NewReader(body)
	for {
		raw, readErr := reader.ReadString('\n')
		if err := ctx.Err(); err != nil {
			return err
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			slog.Debug("pod log: stream broke off", "pod", pod.Name, "err", readErr)
			return nil
		}
		// A line without a time is not the program's: the kubelet writes its own
		// errors, such as having no inotify instance left, into the stream.
		stamp, text, _ := strings.Cut(strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r"), " ")
		if ts, err := time.Parse(time.RFC3339Nano, stamp); err == nil && ts.After(after) {
			line := workloadlog.Line{Cursor: string(pod.UID) + "/" + ts.Format(time.RFC3339Nano), Ts: ts, Stream: workloadlog.StreamCombined, Text: text}
			if err := emit(line); err != nil {
				return err
			}
		}
		if readErr != nil {
			return nil
		}
	}
}
