package notebook

import "testing"

func TestResponseHelpers(t *testing.T) {
	r := ReadyResponse([]string{"a.py"}, false)
	if r.State != FSAccessReady {
		t.Fatalf("state = %s", r.State)
	}

	u := UnavailableResponse("PVC lost")
	if u.State != FSAccessUnavailable {
		t.Fatalf("state = %s", u.State)
	}
}
