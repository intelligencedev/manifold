package chat

import (
	"net/http"
	"strings"
)

// DetailHandlerDeps is the explicit dependency slice for chat-session detail
// routing. Concrete session operations remain injected so this package never
// reaches into the agentd composition root. The profile has one local
// owner, so operations receive no owner filter.
type DetailHandlerDeps struct {
	Activities   func(http.ResponseWriter, *http.Request, *int64, string)
	Messages     func(http.ResponseWriter, *http.Request, *int64, string, string)
	LLMRequests  func(http.ResponseWriter, *http.Request, *int64, string, string)
	Runs         func(http.ResponseWriter, *http.Request, *int64, string)
	Title        func(http.ResponseWriter, *http.Request, *int64, string)
	ClearContext func(http.ResponseWriter, *http.Request, *int64, string)
	ClearPulse   func(http.ResponseWriter, *http.Request, *int64, string)
	Compact      func(http.ResponseWriter, *http.Request, *int64, string)
	Session      func(http.ResponseWriter, *http.Request, *int64, string)
}

// DetailHandler returns the router for a chat session and its subresources.
func DetailHandler(deps DetailHandlerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var userID *int64
		id, subresource, subresourceID, ok := ParseDetailPath(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		switch subresource {
		case "activities":
			deps.Activities(w, r, userID, id)
		case "messages":
			deps.Messages(w, r, userID, id, subresourceID)
		case "llm-requests":
			deps.LLMRequests(w, r, userID, id, subresourceID)
		case "runs":
			deps.Runs(w, r, userID, id)
		case "title":
			deps.Title(w, r, userID, id)
		case "clear-context":
			if deps.ClearContext == nil {
				http.NotFound(w, r)
				return
			}
			deps.ClearContext(w, r, userID, id)
		case "clear-pulse":
			if deps.ClearPulse == nil {
				http.NotFound(w, r)
				return
			}
			deps.ClearPulse(w, r, userID, id)
		case "compact":
			if deps.Compact == nil {
				http.Error(w, "chat compact unavailable", http.StatusServiceUnavailable)
				return
			}
			deps.Compact(w, r, userID, id)
		default:
			deps.Session(w, r, userID, id)
		}
	}
}

// ParseDetailPath extracts the session id and optional subresource from the
// stable chat detail route.
func ParseDetailPath(r *http.Request) (string, string, string, bool) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/chat/sessions/")
	// The router sees decoded paths. An escaped slash in a session ID must
	// never turn a session operation into an operation on its messages.
	if !ok || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		return "", "", "", false
	}
	parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", "", "", false
		}
	}
	switch len(parts) {
	case 1:
		return parts[0], "", "", true
	case 2:
		switch parts[1] {
		case "activities", "messages", "runs", "title", "compact", "clear-pulse", "clear-context":
			return parts[0], parts[1], "", true
		}
	case 3:
		if parts[1] == "messages" || parts[1] == "llm-requests" {
			return parts[0], parts[1], parts[2], true
		}
	}
	return "", "", "", false
}
