package computeruse

import "strings"

// InputCounts says how much input the system has seen, by kind. It holds no
// keys, positions or contents. Pointer motion is left out, because alone it
// cannot enter text or activate a control.
type InputCounts struct {
	Key, Click, Drag, Scroll uint64
}

// Since names the kinds of input that arrived after earlier, or "" for none.
func (c InputCounts) Since(earlier InputCounts) string {
	var kinds []string
	for _, k := range []struct {
		name     string
		now, was uint64
	}{
		{"key", c.Key, earlier.Key},
		{"click", c.Click, earlier.Click},
		{"drag", c.Drag, earlier.Drag},
		{"scroll", c.Scroll, earlier.Scroll},
	} {
		if k.now != k.was {
			kinds = append(kinds, k.name)
		}
	}
	return strings.Join(kinds, "+")
}
