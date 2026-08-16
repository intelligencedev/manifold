package timing

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// TimeSignature sets the meter from a bar onward.
type TimeSignature struct {
	Bar         int `json:"bar"`
	Numerator   int `json:"numerator"`
	Denominator int `json:"denominator"`
}

// Position is a musical position as a musician reads it: bar 1, beat 1, tick 0
// is the start of the song. Bars and beats are 1-based because that is how they
// appear in every DAW transport and in conversation; converting at the boundary
// keeps the off-by-one in one place instead of at every call site.
type Position struct {
	Bar  int `json:"bar"`
	Beat int `json:"beat"`
	Tick int `json:"tick"`
}

// MeterMap converts between ticks and bar:beat:tick.
type MeterMap struct {
	signatures []TimeSignature
	// startTicks[i] is the tick at which signatures[i].Bar begins.
	startTicks []int
}

// NewMeterMap builds a meter map. Like NewTempoMap it copies, sorts and repairs
// its input so callers cannot corrupt it and need not pre-sort.
func NewMeterMap(signatures []TimeSignature) *MeterMap {
	cleaned := make([]TimeSignature, 0, len(signatures))
	for _, sig := range signatures {
		if sig.Numerator > 0 && sig.Denominator > 0 && sig.Bar >= 1 {
			cleaned = append(cleaned, sig)
		}
	}
	if len(cleaned) == 0 {
		cleaned = []TimeSignature{{Bar: 1, Numerator: 4, Denominator: 4}}
	}
	sort.SliceStable(cleaned, func(i, j int) bool { return cleaned[i].Bar < cleaned[j].Bar })
	if cleaned[0].Bar != 1 {
		cleaned = append([]TimeSignature{{Bar: 1, Numerator: 4, Denominator: 4}}, cleaned...)
	}

	m := &MeterMap{signatures: cleaned, startTicks: make([]int, len(cleaned))}
	for i := 1; i < len(cleaned); i++ {
		bars := cleaned[i].Bar - cleaned[i-1].Bar
		m.startTicks[i] = m.startTicks[i-1] + bars*barTicks(cleaned[i-1])
	}
	return m
}

// Signatures returns a copy of the normalized signature list.
func (m *MeterMap) Signatures() []TimeSignature {
	out := make([]TimeSignature, len(m.signatures))
	copy(out, m.signatures)
	return out
}

// barTicks is the length of one bar in ticks. A denominator of 4 means the beat
// is a quarter note (PPQ ticks); 8 means an eighth (PPQ/2), and so on.
func barTicks(sig TimeSignature) int {
	return sig.Numerator * beatTicks(sig)
}

func beatTicks(sig TimeSignature) int {
	return PPQ * 4 / sig.Denominator
}

// SignatureAt returns the signature governing a tick.
func (m *MeterMap) SignatureAt(tick int) TimeSignature {
	return m.signatures[m.indexAt(tick)]
}

func (m *MeterMap) indexAt(tick int) int {
	i := sort.Search(len(m.startTicks), func(k int) bool {
		return m.startTicks[k] > tick
	}) - 1
	if i < 0 {
		return 0
	}
	return i
}

// PositionAt converts a tick to bar:beat:tick.
func (m *MeterMap) PositionAt(tick int) Position {
	if tick < 0 {
		tick = 0
	}
	i := m.indexAt(tick)
	sig := m.signatures[i]
	offset := tick - m.startTicks[i]

	bt := barTicks(sig)
	bar := sig.Bar + offset/bt
	inBar := offset % bt

	beatLen := beatTicks(sig)
	return Position{
		Bar:  bar,
		Beat: inBar/beatLen + 1,
		Tick: inBar % beatLen,
	}
}

// TickAtPosition is the inverse of PositionAt.
func (m *MeterMap) TickAtPosition(p Position) int {
	if p.Bar < 1 {
		p.Bar = 1
	}
	// Find the signature governing this bar.
	i := 0
	for k := range m.signatures {
		if m.signatures[k].Bar <= p.Bar {
			i = k
		}
	}
	sig := m.signatures[i]
	tick := m.startTicks[i] + (p.Bar-sig.Bar)*barTicks(sig)
	tick += (p.Beat - 1) * beatTicks(sig)
	return tick + p.Tick
}

// BarStartTick returns the tick at which a bar begins.
func (m *MeterMap) BarStartTick(bar int) int {
	return m.TickAtPosition(Position{Bar: bar, Beat: 1, Tick: 0})
}

// Format renders a position as "bar.beat.tick" with the tick zero-padded to
// three digits, the convention transports use so the field width does not jump
// as the value changes.
func (p Position) Format() string {
	return fmt.Sprintf("%d.%d.%03d", p.Bar, p.Beat, p.Tick)
}

// ParsePosition parses "bar", "bar.beat" or "bar.beat.tick". Missing components
// default to the start of their parent, so "5" means bar 5, beat 1, tick 0 —
// which is what a user typing a bar number into a transport means.
func ParsePosition(s string) (Position, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) == 0 || len(parts) > 3 || parts[0] == "" {
		return Position{}, fmt.Errorf("invalid position %q", s)
	}
	out := Position{Bar: 1, Beat: 1}
	for i, part := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return Position{}, fmt.Errorf("invalid position %q: %w", s, err)
		}
		switch i {
		case 0:
			if v < 1 {
				return Position{}, fmt.Errorf("invalid position %q: bar must be >= 1", s)
			}
			out.Bar = v
		case 1:
			if v < 1 {
				return Position{}, fmt.Errorf("invalid position %q: beat must be >= 1", s)
			}
			out.Beat = v
		case 2:
			if v < 0 {
				return Position{}, fmt.Errorf("invalid position %q: tick must be >= 0", s)
			}
			out.Tick = v
		}
	}
	return out, nil
}
