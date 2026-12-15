package databases

import (
	"encoding/json"
	"fmt"
	"strings"

	"manifold/internal/persistence"
)

// hasAccess reports whether userID may read a record owned by owner. A nil
// userID is the single local user, who may read everything.
func hasAccess(userID *int64, owner *int64) bool {
	if userID == nil {
		return true
	}
	if owner == nil {
		return false
	}
	return *userID == *owner
}

func normalizeSessionKind(kind string) string {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return persistence.ChatSessionKindChat
	}
	return kind
}

type ChunkSearchRow struct {
	ID       string
	DocID    string
	Index    int
	Text     string
	Metadata map[string]string
	Lang     string
}

func toVectorLiteral(v []float32) string {
	if len(v) == 0 {
		return "[]"
	}
	b := strings.Builder{}
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		// Use %g to avoid trailing zeros; Postgres accepts decimal
		b.WriteString(fmt.Sprintf("%g", x))
	}
	b.WriteByte(']')
	return b.String()
}

func stringProp(props map[string]any, key string) string {
	if value, ok := props[key].(string); ok {
		return value
	}
	return ""
}

func jsonProp(props map[string]any, key, fallback string) any {
	raw, ok := props[key]
	if !ok || raw == nil {
		return json.RawMessage(fallback)
	}
	switch value := raw.(type) {
	case string:
		if strings.TrimSpace(value) == "" {
			return json.RawMessage(fallback)
		}
		return json.RawMessage(value)
	case []byte:
		if len(value) == 0 {
			return json.RawMessage(fallback)
		}
		return json.RawMessage(value)
	default:
		return raw
	}
}

func intProp(props map[string]any, key string) int {
	switch value := props[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case json.Number:
		i, _ := value.Int64()
		return int(i)
	default:
		return 0
	}
}

func floatProp(props map[string]any, key string) *float64 {
	switch value := props[key].(type) {
	case float64:
		return &value
	case float32:
		out := float64(value)
		return &out
	case int:
		out := float64(value)
		return &out
	case int64:
		out := float64(value)
		return &out
	case json.Number:
		if out, err := value.Float64(); err == nil {
			return &out
		}
	}
	return nil
}
