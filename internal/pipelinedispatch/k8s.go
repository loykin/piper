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
	// PrepareStep is access.PrepareStep, called right before an attempt starts.
	PrepareStep func(ctx context.Context, task *proto.Task) (access.StepPlan, error)
	LogStore    logsink.Store
	Complete    func(proto.TaskResult) error
}

// K8sBackend is the Kubernetes pipeline runtime.
type K8sBackend struct {
	*k8spipeline.Runtime
	namespaces []string
}

func NewK8sBackend(cfg K8sBackendConfig) (*K8sBackend, error) {
	w, err := k8spipeline.New(k8spipeline.Config{
		RuntimeID:   localK8sRuntimeID,
		Context:     cfg.Context,
		PrepareStep: cfg.PrepareStep,
		K8s: k8spipeline.K8sConfig{
			Client:               cfg.Client,
			Namespaces:           append([]string(nil), cfg.Namespaces...),
			AgentImage:           cfg.PipelineRunnerImage,
			AgentImagePullPolicy: cfg.ImagePullPolicy,
			TTLAfterFinished:     cfg.TTLAfterFinished,
		},
		ReportResult: cfg.Complete,
		LogStore:     cfg.LogStore,
	})
	if err != nil {
		return nil, err
	}
	return &K8sBackend{Runtime: w, namespaces: append([]string(nil), cfg.Namespaces...)}, nil
}

var _ queue.ExecutionBackend = (*K8sBackend)(nil)
