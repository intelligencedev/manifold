package timing

import "math"

// GridTicks returns the tick length of a grid division.
//
// division is the note denominator (4 = quarter, 8 = eighth, 16 = sixteenth).
// Triplets divide the beat into three, dotted lengthen it by half.
func GridTicks(division int, triplet, dotted bool) int {
	if division <= 0 {
		division = 4
	}
	ticks := PPQ * 4 / division
	if triplet {
		ticks = ticks * 2 / 3
	}
	if dotted {
		ticks = ticks * 3 / 2
	}
	if ticks < 1 {
		return 1
	}
	return ticks
}

// SnapTick rounds a tick to the nearest grid line.
func SnapTick(tick, grid int) int {
	if grid <= 0 {
		return tick
	}
	return int(math.Round(float64(tick)/float64(grid))) * grid
}

// SnapTickDown rounds a tick down to the grid line at or before it. Drawing a
// clip or note uses this rather than nearest, because a user clicking inside a
// grid cell means that cell, not the nearer boundary.
func SnapTickDown(tick, grid int) int {
	if grid <= 0 {
		return tick
	}
	q := tick / grid
	if tick < 0 && tick%grid != 0 {
		q--
	}
	return q * grid
}

// Quantize moves a tick toward the grid by `strength` (0 = unchanged, 1 = fully
// snapped), then applies `swing`.
//
// Partial strength exists because fully quantized MIDI sounds mechanical; 0.5
// halves the timing error while keeping the performance's feel. Swing delays
// every second grid position, which is what turns straight eighths into a
// shuffle.
//
// swing is -1..1: 0 is straight, positive delays the off-beat, negative pushes
// it early. At 1.0 the off-beat lands two-thirds of the way through the pair,
// the conventional triplet feel.
func Quantize(tick, grid int, strength, swing float64) int {
	if grid <= 0 {
		return tick
	}
	strength = clamp01(strength)
	swing = clampRange(swing, -1, 1)

	snapped := SnapTick(tick, grid)
	if swing != 0 {
		// Offset only the odd grid positions: those are the off-beats of each
		// pair, and swinging the down-beats too would just shift the whole part.
		index := snapped / grid
		if index%2 != 0 {
			snapped += int(math.Round(float64(grid) * swing / 3.0))
		}
	}

	moved := float64(tick) + (float64(snapped)-float64(tick))*strength
	return int(math.Round(moved))
}

// Humanize returns a deterministic timing offset in ticks for a note, given a
// seeded random source. It is deliberately not a method on a global RNG: the
// engine's golden renders require the same document and seed to produce the
// same output, so randomness must be injected rather than ambient.
func Humanize(rng func() float64, amountTicks int) int {
	if amountTicks <= 0 {
		return 0
	}
	// rng returns [0,1); map to [-1,1].
	return int(math.Round((rng()*2 - 1) * float64(amountTicks)))
}

func clamp01(v float64) float64 { return clampRange(v, 0, 1) }

func clampRange(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
