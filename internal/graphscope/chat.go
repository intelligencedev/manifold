// Package graphscope defines the storage namespace for graph memory in a chat.
package graphscope

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
)

type key struct{}

func Tenant(user int64, project, session string) string {
	kind, id := "project", strings.TrimSpace(project)
	if id == "" || id == "default" {
		kind, id = "session", strings.TrimSpace(session)
	}
	if id == "" {
		return ""
	}
	return fmt.Sprintf("chat:%d:%s:%s", user, kind, hex.EncodeToString([]byte(id)))
}
func WithTenant(ctx context.Context, tenant string) context.Context {
	return context.WithValue(ctx, key{}, tenant)
}
func FromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(key{}).(string)
	return v, ok
}
