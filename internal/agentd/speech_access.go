package agentd

import (
	"net/http"

	"manifold/internal/desktopauth"
)

// desktopSpeech admits only requests the desktop token middleware verified
// and refuses cross-site browser requests. Earlier releases also served
// external robot and LAN clients; that inbound access is unsupported.
func desktopSpeech(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Desktop access required", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}
