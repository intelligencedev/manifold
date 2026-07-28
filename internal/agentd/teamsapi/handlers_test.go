package teamsapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteDisablesCaching(t *testing.T) {
	recorder := httptest.NewRecorder()

	write(recorder, http.StatusOK, map[string]string{"name": "content"})

	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}
