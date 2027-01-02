// Package folderserver is the contract of the drivers that run a program over a
// stored folder: a model for serving, event files for a TensorBoard. A driver knows the folder and not what is in
// it. Each component that runs such servers has its own instance of the driver, made
// with the names that keep its servers apart, and its own rows.
package folderserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/loykin/piper/internal/history"
	"github.com/loykin/piper/internal/manifest"
	"github.com/loykin/piper/internal/process"
	"github.com/loykin/piper/internal/proto"
	"github.com/loykin/piper/internal/workloadlog"
)

// The states a driver reports.
const (
	StatusStarting = "starting"
	StatusRunning  = "running"
	StatusStopped  = history.StatusStopped
	StatusFailed   = history.StatusFailed
)

// StartLimit is how long a server has from its start, Spec.Prepare included, to answer
// its health path.
const StartLimit = 10 * time.Minute

// Report is how a driver tells the state of a deployment. ErrNotFound answers one
// about a deployment that has no row; the driver drops it.
type Report func(s Server, status, reason string) error

// ErrNotFound: there is no row of that server.
var ErrNotFound = errors.New("server not found")

// Folder is how a workload gets the folder. It is built only by internal/access
// (HostFolders, FetchFolders) for the installation's runtime; exactly one field is set.
type Folder struct {
	// HostDir is the folder on the Piper host: a process reads it there, docker
	// bind-mounts it read-only at Spec.MountPath.
	HostDir string
	// Fetch is set for k8s: an init container downloads Key through
	// Access (the installation's /store and the project token).
	Fetch *Fetch
}

// Fetch names the folder a k8s workload downloads and the store access
// it downloads it with.
type Fetch struct {
	Access proto.Access
	Key    string
}

// Spec is one server to run.
type Spec struct {
	ProjectID string
	Name      string
	// Deployment is the id of this run of the server, which its workload carries
	// and every report names. Empty where a name has only one at a time.
	Deployment string

	Folder    Folder
	FolderEnv string // the variable that tells the program where the folder is
	MountPath string // where a container has the folder

	Prepare    [][]string // run before Command, in the same place and environment
	Command    []string
	Port       int    // zero: the driver chooses
	HealthPath string // empty: "/"

	Options manifest.SpecOptions
	Driver  manifest.ServiceDriverSpec
}

// Argv is what the workload runs: the command, or a shell that runs prepare first and
// becomes the command. $NAME in all of it is replaced from env, what the program gets.
func (s Spec) Argv(env map[string]string) []string {
	command := process.ExpandArgs(s.Command, env)
	if len(s.Prepare) == 0 {
		return command // the image need not have a shell
	}
	prepare := make([][]string, len(s.Prepare))
	for i, words := range s.Prepare {
		prepare[i] = process.ExpandArgs(words, env)
	}
	return append([]string{"sh", "-c"}, process.LaunchArgs(nil, prepare, command)...)
}

// Env is what every runtime gives the program, before the user's options.env: the
// folder at dir, the server's name, and the port it must listen on.
func (s Spec) Env(dir string, port int) map[string]string {
	return map[string]string{
		s.FolderEnv:          dir,
		"PIPER_SERVICE_NAME": s.Name,
		"PIPER_SERVICE_PORT": strconv.Itoa(port),
	}
}

// Placement is where a driver put a server.
type Placement struct {
	Endpoint  string
	Namespace string // k8s only
}

// Server is a deployed server, with the YAML it was deployed from.
type Server struct {
	ProjectID  string
	Name       string
	Deployment string // Spec.Deployment
	YAML       string
}

// Blocks reads spec.options and spec.driver, which every manifest has, of the stored
// YAML. It does not validate: a rule that is newer than the server must not keep it
// from being stopped, or hide its log.
func (s Server) Blocks() (manifest.SpecOptions, manifest.ServiceDriverSpec, error) {
	var stored struct {
		Spec struct {
			Options manifest.SpecOptions       `yaml:"options"`
			Driver  manifest.ServiceDriverSpec `yaml:"driver"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(s.YAML), &stored); err != nil {
		return manifest.SpecOptions{}, manifest.ServiceDriverSpec{}, fmt.Errorf("read the stored YAML: %w", err)
	}
	return stored.Spec.Options, stored.Spec.Driver, nil
}

// Driver runs servers on the installation's runtime. Piper calls it in-process;
// implementations talk directly to Kubernetes, Docker, or the local process
// supervisor.
type Driver interface {
	// ValidateSpec is the runtime's only gate: it rejects a spec this runtime
	// cannot run before the caller touches any record, so the user gets a 400
	// instead of a failed server. Every implementation checks placement.runtime
	// against its own runtime and what it needs from its driver block (docker: an
	// image; k8s: an image and a namespace in runtime.namespaces). Spec.Folder may
	// be empty.
	ValidateSpec(spec Spec) error
	// Deploy runs spec in place of replaces, the other deployments of its name.
	// The driver alone decides when those end, and reports each one stopped with
	// history.ReasonReplaced then. Deploy returns before the server runs; its
	// states are reported from then on. After an error those not reported still run.
	Deploy(ctx context.Context, spec Spec, replaces []Server) (Placement, error)
	// Stop ends the deployments, all that a name has, and reports each one stopped
	// before returning nil. That is the driver's last report about them.
	Stop(ctx context.Context, deployments []Server) error
	// Logs reads the log the runtime keeps of s as workloadlog.Read does,
	// with the values of its env masked.
	Logs(ctx context.Context, s Server, cursor string, follow bool, emit func(workloadlog.Line) error) error
	// RemoveLog deletes what the runtime still keeps of a stopped server's log.
	RemoveLog(ctx context.Context, s Server) error
}
