package tools

import (
	"encoding/json"
	"strings"
)

// AppendDiscoveryCatalog adds the tool catalog an agent needs when deferred
// tool discovery is active. Selected tools carry their complete definition;
// every remaining discoverable tool is represented by its name alone.
//
// An empty selected list is the "allow any" policy. In that mode all local
// and workflow tools are selected, while MCP tools stay discoverable by name.
func AppendDiscoveryCatalog(systemPrompt string, registry Registry, selected []string) string {
	if registry == nil {
		return systemPrompt
	}

	selectedNames := make(map[string]bool, len(selected))
	for _, name := range selected {
		selectedNames[normalizeToolName(name)] = true
	}
	allowAny := len(selectedNames) == 0

	details := make([]string, 0)
	names := make([]string, 0)
	for _, schema := range registry.Schemas() {
		if strings.TrimSpace(schema.Name) == "" {
			continue
		}
		isSelected := selectedNames[schema.Name] || (allowAny && Origin(registry, schema.Name) != ToolOriginMCP)
		if !isSelected {
			names = append(names, schema.Name)
			continue
		}
		parameters, err := json.Marshal(schema.Parameters)
		if err != nil {
			parameters = []byte("{}")
		}
		details = append(details, "name: "+schema.Name+"\ndescription: "+schema.Description+"\nschema: "+string(parameters))
	}

	parts := make([]string, 0, 2)
	if len(details) > 0 {
		parts = append(parts, strings.Join(details, "\n\n"))
	}
	if len(names) > 0 {
		parts = append(parts, strings.Join(names, ", "))
	}
	if len(parts) == 0 {
		return systemPrompt
	}
	base := strings.TrimSpace(systemPrompt)
	if base == "" {
		return strings.Join(parts, "\n\n")
	}
	return base + "\n\n" + strings.Join(parts, "\n\n")
}
