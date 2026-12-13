// Package browser owns the trusted, driver-independent browser policy boundary.
package browser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"
)

var (
	Denied      = errors.New("browser_access_denied")
	Invalid     = errors.New("invalid_browser_request")
	Stale       = errors.New("stale_browser_binding")
	Unknown     = errors.New("outcome_unknown")
	Unavailable = errors.New("capability_unavailable")
)

type Scope struct {
	User                      int64
	Chat, Project, Run, Agent string
}
type Binding struct {
	Scope
	ID, Origin string
	Write      bool
}
type Command struct {
	Tab      string   `json:"tab,omitempty"`
	Action   string   `json:"action"`
	URL      string   `json:"url,omitempty"`
	Document string   `json:"document,omitempty"`
	Ref      string   `json:"ref,omitempty"`
	Values   []string `json:"values,omitempty"`
}

// ChromeProgress contains only bounded navigation metadata. Text and
// references are still scoped to the current observation.
type ChromeProgress struct {
	Stop      bool   `json:"stop,omitempty"`
	Kind      string `json:"kind"`
	Count     int    `json:"count"`
	Y         int    `json:"y"`
	MoreBelow bool   `json:"moreBelow"`
	NextRef   string `json:"nextRef,omitempty"`
	Empty     bool   `json:"empty"`
	Unchanged bool   `json:"unchanged"`
}

type Observation struct {
	Progress    *ChromeProgress `json:"progress,omitempty"`
	Origin      string          `json:"origin,omitempty"`
	WaitMatched *bool           `json:"waitMatched,omitempty"`
	Tab         string          `json:"tab,omitempty"`
	Document    string          `json:"document,omitempty"`
	Text        string          `json:"text,omitempty"`
	Partial     bool            `json:"partial,omitempty"`
	Evidence    string          `json:"evidence,omitempty"`
	Verified    bool            `json:"verified,omitempty"`
}
type Output struct {
	Observation
	PNG []byte
}
type Driver interface {
	Execute(context.Context, Binding, Command, string) (Output, error)
	Verify(context.Context, Binding, string) (bool, error)
	Release(string)
}

func origin(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Hostname() == "" || u.Opaque != "" || strings.ContainsAny(raw, "\\\r\n\t") || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Scheme + "://" + strings.ToLower(u.Host)
}
func (c Command) valid() bool {
	if len(c.URL) > 4096 || len(c.Document) > 128 || len(c.Ref) > 128 || len(c.Values) > 32 {
		return false
	}
	for _, s := range c.Values {
		if len(s) > 4096 {
			return false
		}
	}
	switch c.Action {
	case "open":
		return origin(c.URL) != "" && c.Ref == "" && c.Document == "" && len(c.Values) == 0
	case "extract", "diagnostics":
		return c.URL == "" && c.Document != "" && c.Ref == "" && len(c.Values) == 0
	case "follow":
		return c.URL == "" && c.Document != "" && c.Ref != "" && len(c.Values) == 0
	case "scroll":
		return c.URL == "" && c.Document != "" && c.Ref == "" && len(c.Values) == 1 && (c.Values[0] == "up" || c.Values[0] == "down")
	case "observe", "capture":
		return c.URL == "" && c.Ref == "" && len(c.Values) == 0
	case "wait":
		return c.URL == "" && c.Ref == "" && len(c.Values) == 1 && strings.TrimSpace(c.Values[0]) != ""
	case "click", "submit", "fill", "select":
		return c.URL == "" && c.Document != "" && c.Ref != "" && (c.Action == "submit" || c.Action == "select" && len(c.Values) > 0 || c.Action == "fill" && len(c.Values) == 1 || c.Action == "click" && len(c.Values) == 0)
	}
	return false
}
func (c Command) write() bool {
	return c.Action == "submit" || c.Action == "fill" || c.Action == "click" || c.Action == "select"
}
func Decode(raw []byte) (Command, error) { return decodeAction(raw, "") }
func decodeAction(raw []byte, prefix string) (Command, error) {
	var c Command
	if len(raw) > 64<<10 || !utf8.Valid(raw) {
		return c, Invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return c, Invalid
	}
	fields := map[string]any{"action": &c.Action, "url": &c.URL, "document": &c.Document, "ref": &c.Ref, "values": &c.Values}
	if prefix == "chrome_" {
		fields["tab"] = &c.Tab
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil {
			return Command{}, Invalid
		}
		var val json.RawMessage
		if d.Decode(&val) != nil || bytes.Equal(val, []byte("null")) {
			return Command{}, Invalid
		}
		if key == "values" {
			var items []*string
			if json.Unmarshal(val, &items) != nil {
				return Command{}, Invalid
			}
			for _, v := range items {
				if v == nil {
					return Command{}, Invalid
				}
			}
		}
		if json.Unmarshal(val, fields[key]) != nil {
			return Command{}, Invalid
		}
		delete(fields, key)
	}
	if !strings.HasPrefix(c.Action, prefix) {
		return Command{}, Invalid
	}
	c.Action = strings.TrimPrefix(c.Action, prefix)
	if prefix == "chrome_" {
		if c.Document == "" && (c.Action == "extract" || c.Action == "scroll") {
			c.Document = "@current"
		}
		if c.Tab == "" {
			c.Tab = "t1"
		}
		if len(c.Tab) != 2 || c.Tab[0] != 't' || c.Tab[1] < '1' || c.Tab[1] > '8' {
			return Command{}, TabLimit
		}
	}
	if _, err = d.Token(); err != nil || d.Decode(new(any)) != io.EOF || !c.valid() {
		return Command{}, Invalid
	}
	return c, nil
}
func Schema() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"action"}, "properties": map[string]any{
		"action": map[string]any{"type": "string", "enum": []string{"open", "observe", "extract", "diagnostics", "wait", "scroll", "follow", "capture", "click", "fill", "select", "submit"}},
		"url":    map[string]any{"type": "string"}, "document": map[string]any{"type": "string"}, "ref": map[string]any{"type": "string"}, "values": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}}
}
func digest(v any) string                 { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (b Binding) Digest(c Command) string { return digest([]any{b, c}) }

// Stream accepts one bounded binary payload per operation. Any framing fault
// permanently closes it, including a duplicate final frame.
type Stream struct {
	Epoch, Operation string
	Size             int
	SHA256           [32]byte
	next             int
	data             []byte
	closed           bool
}

func (s *Stream) Push(version int, epoch, op string, index int, last bool, part []byte) ([]byte, error) {
	if s.closed || s.Size < 1 || s.Size > 12<<20 || len(s.data)+len(part) > s.Size || version != 1 || epoch == "" || op == "" || epoch != s.Epoch || op != s.Operation || index != s.next || len(part) == 0 || len(part) > 128<<10 {
		s.closed = true
		s.data = nil
		return nil, Invalid
	}
	s.next++
	s.data = append(s.data, part...)
	if last != (len(s.data) == s.Size) || last && sha256.Sum256(s.data) != s.SHA256 {
		s.closed = true
		s.data = nil
		return nil, Invalid
	}
	if !last {
		return nil, nil
	}
	out := s.data
	s.data = nil
	s.closed = true
	return out, nil
}
