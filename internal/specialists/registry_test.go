package specialists

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// fakeRoundTripper records headers passed in requests and returns a fixed response.
type fakeRoundTripper struct{ last http.Header }

func (f *fakeRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	f.last = r.Header.Clone()
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}
	return resp, nil
}

func TestHeaderTransport(t *testing.T) {
	base := &fakeRoundTripper{}
	tx := &headerTransport{base: base, headers: map[string]string{"X-Test": "v"}}
	req, _ := http.NewRequestWithContext(context.Background(), "GET", "http://example/", nil)
	_, err := tx.RoundTrip(req)
	if err != nil {
		t.Fatalf("roundtrip failed: %v", err)
	}
	if base.last.Get("X-Test") != "v" {
		t.Fatalf("header missing: %#v", base.last)
	}
}
