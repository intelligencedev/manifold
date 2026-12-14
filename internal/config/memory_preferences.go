package config

// MemoryPreferences is the single desktop representation for the memory
// editor. The legacy top-level names are runtime projections, never separate
// editable copies. Inline keys cannot be set through JSON.
type MemoryPreferences struct {
	Memory  MemoryConfig  `json:"memory"`
	Transit TransitConfig `json:"transit"`
}

// ApplyMemory validates a detached copy, then updates every consumer together.
// It deliberately does not load defaults from files, environment or credentials.
func (c *Config) ApplyMemory(p MemoryPreferences) error {
	next := *c
	next.MemoryConfigured = true
	next.Memory = p.Memory
	next.Transit = p.Transit
	next.EvolvingMemory = p.Memory.Evolving
	next.BeliefMemory = p.Memory.Belief
	next.Magma = p.Memory.Magma
	syncUnifiedMemoryConfig(&next)
	if err := validateConfigMemory(&next); err != nil {
		return err
	}
	*c = next
	return nil
}
