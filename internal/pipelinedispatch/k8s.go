package pipelinedispatch

import (
	"context"

	"github.com/loykin/piper/internal/access"
	k8spipeline "github.com/loykin/piper/internal/k8sruntime/pipeline"
	"github.com/loykin/piper/internal/logsink"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/queue"
	"k8s.io/client-go/kubernetes"
)

const localK8sRuntimeID = "piper-k8s-runtime"

// K8sBackendConfig configures direct, in-process Kubernetes pipeline
// execution. The client is expected to target the cluster owned by this Piper
// installation.
type K8sBackendConfig struct {
	Context             context.Context
	Client              kubernetes.Interface
	Namespaces          []string
	PipelineRunnerImage string
	ImagePullPolicy     string
	TTLAfterFinished    *int32
	// PlanStep is the composed access step planner (store access and step roots).
	PlanStep  func(ctx context.Context, projectID string) (access.StepPlan, error)
	LogClient logsink.PushClient
	Complete  func(proto.TaskResult) error
}

// K8sBackend is the Kubernetes pipeline runtime.
type K8sBackend struct {
	*k8spipeline.Runtime
	namespaces []string
}

func NewK8sBackend(cfg K8sBackendConfig) (*K8sBackend, error) {
	w := k8spipeline.New(k8spipeline.Config{
		RuntimeID: localK8sRuntimeID,
		Context:   cfg.Context,
		PlanStep:  cfg.PlanStep,
		K8s: k8spipeline.K8sConfig{
			Client:               cfg.Client,
			Namespaces:           append([]string(nil), cfg.Namespaces...),
			AgentImage:           cfg.PipelineRunnerImage,
			AgentImagePullPolicy: cfg.ImagePullPolicy,
			TTLAfterFinished:     cfg.TTLAfterFinished,
		},
		ReportResult: cfg.Complete,
		LogClient:    cfg.LogClient,
	})
	if err := w.InitError(); err != nil {
		return nil, err
	}
	return &K8sBackend{Runtime: w, namespaces: append([]string(nil), cfg.Namespaces...)}, nil
}

var _ queue.ExecutionBackend = (*K8sBackend)(nil)
