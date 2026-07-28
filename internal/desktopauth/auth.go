package desktopauth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
)

// HeaderName is the private header used between the desktop asset proxy and
// its in-process Manifold server.
const HeaderName = "X-Manifold-Desktop-Token"

// GenerateToken returns a cryptographically random, process-local access token.
func GenerateToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("desktop auth: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// Middleware requires the process-local token for desktop backend requests.
func Middleware(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		provided := request.Header.Get(HeaderName)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			response.Header().Set("Cache-Control", "no-store")
			http.Error(response, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(response, request)
	})
}
