package config

import (
	"encoding/json"

	"gopkg.in/yaml.v3"
)

// UnmarshalJSON accepts legacy "specialists" alongside "agents" so existing
// saved settings.json files continue to load cleanly.
func (c *Config) UnmarshalJSON(data []byte) error {
	type alias Config
	aux := struct {
		*alias
		LegacyAgents []AgentConfig `json:"specialists"`
	}{alias: (*alias)(c)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if len(c.Agents) == 0 && len(aux.LegacyAgents) > 0 {
		c.Agents = aux.LegacyAgents
	}
	return nil
}

// UnmarshalYAML accepts legacy "specialists" alongside "agents" so existing
// config.yaml files continue to load cleanly without clobbering pre-populated defaults.
func (c *Config) UnmarshalYAML(value *yaml.Node) error {
	type alias Config
	aux := struct {
		alias        `yaml:",inline"`
		LegacyAgents []AgentConfig `yaml:"specialists"`
	}{alias: alias(*c)}
	if err := value.Decode(&aux); err != nil {
		return err
	}
	*c = Config(aux.alias)
	if len(c.Agents) == 0 && len(aux.LegacyAgents) > 0 {
		c.Agents = aux.LegacyAgents
	}
	return nil
}

// UnmarshalJSON accepts legacy "specialists" alongside "agents" inside memory config.
func (m *MemoryConfig) UnmarshalJSON(data []byte) error {
	type alias MemoryConfig
	aux := struct {
		*alias
		LegacyAgents *MemoryAgentsConfig `json:"specialists"`
	}{alias: (*alias)(m)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if m.Agents == (MemoryAgentsConfig{}) && aux.LegacyAgents != nil {
		m.Agents = *aux.LegacyAgents
	}
	return nil
}

// UnmarshalYAML accepts legacy "specialists" alongside "agents" inside memory config
// without clobbering pre-populated defaults.
func (m *MemoryConfig) UnmarshalYAML(value *yaml.Node) error {
	type alias MemoryConfig
	aux := struct {
		alias        `yaml:",inline"`
		LegacyAgents *MemoryAgentsConfig `yaml:"specialists"`
	}{alias: alias(*m)}
	if err := value.Decode(&aux); err != nil {
		return err
	}
	*m = MemoryConfig(aux.alias)
	if m.Agents == (MemoryAgentsConfig{}) && aux.LegacyAgents != nil {
		m.Agents = *aux.LegacyAgents
	}
	return nil
}
