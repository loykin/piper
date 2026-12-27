package logtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Kube returns a client of an API server that has objects, by the last two
// elements of their path ("pods/p-0", or "ns/pods" for a list), and log as every
// pod's log, which client-go's fake cannot serve.
func Kube(t *testing.T, objects map[string]any, log string) kubernetes.Interface {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dir, last := path.Split(r.URL.Path)
		if last == "log" {
			_, _ = io.WriteString(w, log)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		object, found := objects[path.Base(dir)+"/"+last]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			object = metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure, Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound,
			}
		}
		_ = json.NewEncoder(w).Encode(object)
	}))
	t.Cleanup(api.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}
