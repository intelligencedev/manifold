package externalapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
)

type errorEnvelope struct {
	Error struct {
		Code          control.ErrorCode `json:"code"`
		Message       string            `json:"message"`
		CorrelationID string            `json:"correlation_id,omitempty"`
	} `json:"error"`
}

func writeControlError(w http.ResponseWriter, r *http.Request, ce *control.Error) {
	if ce == nil {
		ce = control.NewError(control.CodeServiceUnavailable, "operation failed", nil)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(ce.HTTPStatus())
	var env errorEnvelope
	env.Error.Code = ce.Code
	env.Error.Message = ce.Message
	env.Error.CorrelationID = externalaccess.CorrelationIDFromContext(r.Context())
	_ = json.NewEncoder(w).Encode(env)
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// hostAndOriginGuard enforces exact loopback Host authority (preventing DNS rebinding)
// and rejects all browser Origin headers (including "null"), preventing cross-origin probes.
func hostAndOriginGuard(expectedAuthority func() string, store *externalaccess.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		corrID := uuid.NewString()
		r = r.WithContext(externalaccess.WithCorrelationID(r.Context(), corrID))
		w.Header().Set("X-Manifold-Correlation-Id", corrID)
		w.Header().Set("Cache-Control", "no-store")

		// Reject any browser Origin header (including "null") and preflight requests.
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			recordGuardDenial(r.Context(), store, "guard.origin", corrID)
			writeControlError(w, r, control.NewError(control.CodePermissionDenied, "cross-origin browser requests are not allowed", nil))
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		// Require exact expected Host authority (127.0.0.1:<port>) to prevent DNS rebinding.
		want := expectedAuthority()
		if want != "" && !strings.EqualFold(strings.TrimSpace(r.Host), want) {
			recordGuardDenial(r.Context(), store, "guard.host", corrID)
			writeControlError(w, r, control.NewError(control.CodePermissionDenied, "invalid Host header", nil))
			return
		}

		next.ServeHTTP(w, r)
	})
}

func globalRateGuard(limiter *externalaccess.RateLimiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limiter != nil && !limiter.AllowGlobal() {
			writeControlError(w, r, control.NewError(control.CodeRateLimited, "rate limit exceeded", nil))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerAuthMiddleware(store *externalaccess.Store, limiter *externalaccess.RateLimiter, next http.Handler) http.Handler {
	verifier := func(ctx context.Context, rawToken string, r *http.Request) (*auth.TokenInfo, error) {
		verified, err := store.VerifyToken(ctx, rawToken)
		if err != nil {
			recordGuardDenial(ctx, store, "auth.bearer", externalaccess.CorrelationIDFromContext(ctx))
			return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
		}
		return &auth.TokenInfo{
			UserID:     verified.Principal.ID,
			Expiration: verified.ExpiresAt,
			Scopes:     verified.Principal.PermissionStrings(),
			Extra: map[string]any{
				"principal": &verified.Principal,
			},
		}, nil
	}

	requireBearer := auth.RequireBearerToken(verifier, nil)

	return requireBearer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := auth.TokenInfoFromContext(r.Context())
		if info == nil {
			writeControlError(w, r, control.NewError(control.CodeUnauthenticated, "missing authentication context", nil))
			return
		}
		p, _ := info.Extra["principal"].(*externalaccess.Principal)
		if p == nil {
			writeControlError(w, r, control.NewError(control.CodeUnauthenticated, "invalid principal context", nil))
			return
		}
		if limiter != nil && !limiter.AllowPrincipal(p.ID) {
			_ = store.RecordAudit(r.Context(), externalaccess.AuditEvent{
				PrincipalID:    p.ID,
				PrincipalLabel: p.Label,
				Operation:      "guard.rate_limit",
				Transport:      transportForPath(r.URL.Path),
				Decision:       "deny",
				ResultCode:     string(control.CodeRateLimited),
				CorrelationID:  externalaccess.CorrelationIDFromContext(r.Context()),
			})
			writeControlError(w, r, control.NewError(control.CodeRateLimited, "principal rate limit exceeded", nil))
			return
		}
		// Never sets desktopauth.Verified — external identity stays strictly separate.
		next.ServeHTTP(w, r.WithContext(externalaccess.WithPrincipal(r.Context(), p)))
	}))
}

func recordGuardDenial(ctx context.Context, store *externalaccess.Store, op, corrID string) {
	if store == nil {
		return
	}
	_ = store.RecordAudit(ctx, externalaccess.AuditEvent{
		Operation:     op,
		Transport:     "http",
		Decision:      "deny",
		ResultCode:    "rejected",
		CorrelationID: corrID,
		OccurredAt:    time.Now().UTC(),
	})
}

func transportForPath(path string) string {
	if path == "/mcp" || strings.HasPrefix(path, "/mcp/") {
		return "mcp"
	}
	return "http"
}
