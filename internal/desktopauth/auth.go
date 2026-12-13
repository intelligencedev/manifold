package desktopauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
)

// HeaderName authenticates the desktop asset proxy and direct native UI streams
// to the in-process Manifold server.
const HeaderName = "X-Manifold-Desktop-Token"

// GenerateToken returns a cryptographically random, process-local access token.
func GenerateToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("desktop auth: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

type verifiedKey struct{}

// Verified reports whether the desktop token middleware authenticated this request.
func Verified(r *http.Request) bool { return r.Context().Value(verifiedKey{}) == true }

// Middleware requires the process-local token for desktop backend requests.
func Middleware(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		// Browser preflights contain header names, never the token itself. Only
		// the packaged Windows Wails origin may negotiate direct requests.
		if request.Method == http.MethodOptions && request.Header.Get("Origin") != "" && request.Header.Get("Access-Control-Request-Method") != "" {
			if !allowStreamPreflight(request) {
				http.Error(response, "forbidden", http.StatusForbidden)
				return
			}
			response.Header().Set("Access-Control-Allow-Origin", "http://wails.localhost")
			response.Header().Add("Vary", "Origin")
			response.Header().Set("Access-Control-Allow-Methods", "GET, POST")
			response.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, "+HeaderName)
			response.Header().Set("Cache-Control", "no-store")
			response.WriteHeader(http.StatusNoContent)
			return
		}
		if request.Header.Get("Origin") == "http://wails.localhost" {
			// Include CORS on authentication errors as well as successful streams.
			response.Header().Set("Access-Control-Allow-Origin", "http://wails.localhost")
			response.Header().Add("Vary", "Origin")
		}
		provided := request.Header.Get(HeaderName)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			response.Header().Set("Cache-Control", "no-store")
			http.Error(response, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(response, request.WithContext(context.WithValue(request.Context(), verifiedKey{}, true)))
	})
}

func allowStreamPreflight(request *http.Request) bool {
	if request.Header.Get("Origin") != "http://wails.localhost" {
		return false
	}
	method := request.Header.Get("Access-Control-Request-Method")
	if method != http.MethodGet && method != http.MethodPost {
		return false
	}
	hasToken := false
	for _, header := range strings.Split(request.Header.Get("Access-Control-Request-Headers"), ",") {
		switch strings.ToLower(strings.TrimSpace(header)) {
		case strings.ToLower(HeaderName):
			hasToken = true
		case "content-type", "accept":
		default:
			return false
		}
	}
	return hasToken
}
