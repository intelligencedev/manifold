package runindex

import (
	"net/http"
	"strconv"
	"strings"
)

// Prefix is where the index is served.
const Prefix = "/api/runs/index"

// Deps is what the app lends the routes.
type Deps struct {
	Index      Index
	Authorize  func(http.ResponseWriter, *http.Request) (int64, bool)
	WriteJSON  func(http.ResponseWriter, int, any)
	WriteError func(http.ResponseWriter, error)
}

// Handler serves the list at Prefix and one run at Prefix/{id}.
func Handler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		userID, ok := deps.Authorize(w, r)
		if !ok {
			return
		}
		if id := strings.Trim(strings.TrimPrefix(r.URL.Path, Prefix), "/"); id != "" {
			run, found, err := deps.Index.Get(r.Context(), userID, id)
			switch {
			case err != nil:
				deps.WriteError(w, err)
			case !found:
				http.Error(w, "run not found", http.StatusNotFound)
			default:
				deps.WriteJSON(w, http.StatusOK, run)
			}
			return
		}
		query := r.URL.Query()
		state, ok := ParseState(query.Get("state"))
		limit, err := strconv.Atoi(first(query.Get("limit"), "0"))
		if !ok || err != nil || limit < 0 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		page, err := deps.Index.List(r.Context(), userID, Filter{
			State: state, Origin: Origin(query.Get("origin")), Limit: limit,
			SessionID: query.Get("session"), ScheduleID: query.Get("schedule"),
		})
		if err != nil {
			deps.WriteError(w, err)
			return
		}
		deps.WriteJSON(w, http.StatusOK, page)
	}
}
