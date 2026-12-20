package agentd

import (
	"encoding/json"
	"manifold/internal/desktopauth"
	"net/http"

	"github.com/rs/zerolog/log"
)

type chatTransportOptions struct {
	MaxBodyBytes     int64
	DecodeErrorLabel string
}

func prepareChatTransport(w http.ResponseWriter, r *http.Request, opts chatTransportOptions) (chatRunRequest, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return chatRunRequest{}, false
	}

	if opts.MaxBodyBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, opts.MaxBodyBytes)
	}
	if r.Body != nil {
		defer r.Body.Close()
	}

	var req chatRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		if opts.DecodeErrorLabel != "" {
			log.Printf("%s: %v", opts.DecodeErrorLabel, err)
		}
		http.Error(w, "bad request", http.StatusBadRequest)
		return chatRunRequest{}, false
	}
	req.Normalize()
	req.DesktopLocal = desktopauth.Verified(r) && r.Header.Get("Sec-Fetch-Site") != "cross-site" && resolveChatDispatchTarget(r.URL.Query()).TeamName == ""
	if err := validateChromeOnly(req, resolveChatDispatchTarget(r.URL.Query()).TeamName); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return chatRunRequest{}, false
	}
	return req, true
}
