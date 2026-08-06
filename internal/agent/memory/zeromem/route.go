package zeromem

// Route selects the primary evidence view (paper eq 7). Both views always
// run; routing only sets their relative fusion weights.
type Route int

const (
	// RouteRelational gives the entity-context graph primary weight.
	RouteRelational Route = iota
	// RouteLocal gives the temporal hierarchy primary weight.
	RouteLocal
)

func (r Route) String() string {
	if r == RouteRelational {
		return "relational"
	}
	return "local"
}

// RouteQuery decides the primary view from deterministic query-structure
// signals: temporal or boundary requirements denote hierarchy priority,
// subject anchors denote graph priority.
func RouteQuery(profile *QueryProfile) Route {
	temporal := len(profile.Temporal.Ranges) > 0 ||
		len(profile.Temporal.Mentions) > 0 ||
		profile.AnswerType == AnswerTime
	stateLike := profile.Boundary != nil || temporal

	if stateLike && !profile.Aggregation {
		return RouteLocal
	}
	if len(profile.Subjects) > 0 {
		return RouteRelational
	}
	return RouteLocal
}

// ViewWeights returns (graph weight, hierarchy weight) given the shared
// coefficient rho (paper eq 13).
func ViewWeights(route Route, rho float32) (float32, float32) {
	if route == RouteRelational {
		return rho, 1 - rho
	}
	return 1 - rho, rho
}
