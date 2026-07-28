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
