package budget

// maxReserveFraction bounds the output reserve to a quarter of the context
// window. DefaultReserveBuffer is sized for large windows; applied verbatim to a
// small one it starves the conversation budget, evicting the tool results the
// model just produced and stranding agents in a re-plan loop.
const maxReserveFraction = 4

// EffectiveReserve returns the output reserve to subtract from a context window,
// clamped so it can never consume the majority of that window.
func EffectiveReserve(ctxWindow, reserve int) int {
	if ctxWindow <= 0 || reserve <= 0 {
		return 0
	}
	if cap := ctxWindow / maxReserveFraction; reserve > cap {
		return cap
	}
	return reserve
}

// UsableInput returns the input budget after reserving output capacity and
// applying an optional input-only ceiling.
func UsableInput(window, reserve, ceiling int) int {
	usable := max(0, window-EffectiveReserve(window, reserve))
	if ceiling > 0 {
		usable = min(usable, ceiling)
	}
	return usable
}

// SummaryTailTokens budgets the verbatim tail after fixed overhead and summary.
func SummaryTailTokens(usable, overhead, summary, percent int) int {
	if percent <= 0 || percent >= 100 {
		percent = 35
	}
	return max(0, usable*percent/100-overhead-summary)
}
