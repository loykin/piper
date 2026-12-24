package tunnelproxy

import (
	"net/http"
	"testing"
)

func TestRewriteLocationPrefix(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Location", "http://127.0.0.1:8888/lab?token=upstream&next=1")
	if err := RewriteLocationPrefix(resp, "/notebooks/jj/proxy", "token"); err != nil {
		t.Fatal(err)
	}
	if got, want := resp.Header.Get("Location"), "/notebooks/jj/proxy/lab?next=1"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}

	resp = &http.Response{Header: http.Header{}}
	resp.Header.Set("Location", "/notebooks/jj/proxy/lab/?token=upstream")
	if err := RewriteLocationPrefix(resp, "/notebooks/jj/proxy", "token"); err != nil {
		t.Fatal(err)
	}
	if got, want := resp.Header.Get("Location"), "/notebooks/jj/proxy/lab/"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
}
