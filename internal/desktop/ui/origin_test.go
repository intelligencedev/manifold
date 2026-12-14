package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAppOriginKeepsTheWailsV2Origin(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "wails://wails", AppOrigin("darwin"))
	assert.Equal(t, "http://wails.localhost", AppOrigin("windows"))
	assert.Equal(t, "wails://localhost", AppOrigin("linux"))
}

func TestRequireOrigin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		header map[string]string
		want   int
	}{
		{name: "no origin", want: http.StatusNoContent},
		{name: "app", header: map[string]string{"Origin": "wails://wails"}, want: http.StatusNoContent},
		{name: "app fetch", header: map[string]string{"Sec-Fetch-Site": "same-origin"}, want: http.StatusNoContent},
		{name: "website", header: map[string]string{"Origin": "https://example.com"}, want: http.StatusForbidden},
		{name: "sandboxed frame", header: map[string]string{"Origin": "null"}, want: http.StatusForbidden},
		{name: "similar host", header: map[string]string{"Origin": "wails://wails.example"}, want: http.StatusForbidden},
		{name: "cross-site without origin", header: map[string]string{"Sec-Fetch-Site": "cross-site"}, want: http.StatusForbidden},
		{name: "same-site without origin", header: map[string]string{"Sec-Fetch-Site": "same-site"}, want: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			handler := RequireOrigin("wails://wails")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			request := httptest.NewRequest(http.MethodPost, "/wails/runtime", nil)
			for name, value := range tt.header {
				request.Header.Set(name, value)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			assert.Equal(t, tt.want, response.Code)
		})
	}
}
