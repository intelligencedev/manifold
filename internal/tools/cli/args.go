package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// runCLIExample is appended to argument errors so the model can correct the
// call instead of giving up or retrying the same malformed payload.
const runCLIExample = `expected {"command":"git","args":["status","--short"]}`

// runArgs is the decoded run_cli payload.
type runArgs struct {
	Command        string  `json:"command"`
	Args           cliArgs `json:"args"`
	TimeoutSeconds int     `json:"timeout_seconds"`
	Stdin          string  `json:"stdin"`
}

// cliArgs accepts args as a JSON array or, leniently, as a single string that
// is split into argv using shell-style quoting. No shell ever runs the command,
// so quotes only group words.
type cliArgs []string

func (a *cliArgs) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*a = nil
		return nil
	}
	switch b[0] {
	case '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("args: %w", err)
		}
		parts, err := splitArgs(s)
		if err != nil {
			return fmt.Errorf("args: %w", err)
		}
		*a = parts
		return nil
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(b, &items); err != nil {
			return fmt.Errorf("args: %w", err)
		}
		out := make([]string, 0, len(items))
		for i, item := range items {
			s, err := argString(item)
			if err != nil {
				return fmt.Errorf("args[%d]: %w", i, err)
			}
			out = append(out, s)
		}
		*a = out
		return nil
	default:
		return errors.New("args must be an array of strings")
	}
}

// argString converts one args element to a string. Numbers and booleans are
// kept verbatim (e.g. ["-n", 5]); objects, arrays and null are rejected.
func argString(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", errors.New("must be a string")
	}
	switch {
	case raw[0] == '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", err
		}
		return s, nil
	case bytes.Equal(raw, []byte("true")), bytes.Equal(raw, []byte("false")):
		return string(raw), nil
	case raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9'):
		var n json.Number
		if err := json.Unmarshal(raw, &n); err != nil {
			return "", errors.New("must be a string")
		}
		return n.String(), nil
	default:
		return "", errors.New("must be a string")
	}
}

// splitArgs splits s into argv words. Single quotes preserve everything
// literally; double quotes allow \" and \\ escapes; a backslash outside quotes
// escapes the next character. Unquoted shell operators and any expansion
// syntax are rejected because run_cli never invokes a shell.
func splitArgs(s string) ([]string, error) {
	var (
		out    []string
		cur    strings.Builder
		inWord bool
		quote  rune
	)
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch quote {
		case '\'':
			if r == '\'' {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			continue
		case '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				if i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
					i++
					cur.WriteRune(runes[i])
				} else {
					cur.WriteRune(r)
				}
			case '$', '`':
				return nil, shellSyntaxError(r)
			default:
				cur.WriteRune(r)
			}
			continue
		}
		switch r {
		case ' ', '\t':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		case '\'', '"':
			quote = r
			inWord = true
		case '\\':
			inWord = true
			if i+1 < len(runes) {
				i++
				cur.WriteRune(runes[i])
			}
		case '|', ';', '&', '<', '>', '`', '$', '\n', '\r':
			return nil, shellSyntaxError(r)
		default:
			inWord = true
			cur.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out, nil
}

func shellSyntaxError(r rune) error {
	return fmt.Errorf("shell syntax %q is not supported: run_cli executes one binary without a shell; pass each argument as a separate array element", r)
}

// decodeRunArgs parses a run_cli payload, turning decode failures into
// messages that tell the model how to fix the call.
func decodeRunArgs(raw json.RawMessage) (runArgs, error) {
	var args runArgs
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, fmt.Errorf("empty arguments: command is required; %s", runCLIExample)
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, fmt.Errorf("invalid arguments: %s; %s", describeDecodeError(err), runCLIExample)
	}
	if filepath.Base(strings.TrimSpace(args.Command)) == "osascript" && strings.TrimSpace(args.Stdin) == "" && strings.TrimSpace(strings.Join(args.Args, " ")) == "" {
		return args, errors.New("osascript needs a script in args (an array of strings) or stdin. timeout_seconds is only a deadline.")
	}
	return args, nil
}

func describeDecodeError(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return fmt.Sprintf("%s must be of type %s, got %s", typeErr.Field, jsonTypeName(typeErr.Type.Kind().String()), typeErr.Value)
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return "arguments are not valid JSON: " + syntaxErr.Error()
	}
	return err.Error()
}

func jsonTypeName(kind string) string {
	switch kind {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64":
		return "integer"
	case "string":
		return "string"
	case "bool":
		return "boolean"
	case "slice", "array":
		return "array"
	case "struct", "map":
		return "object"
	default:
		return kind
	}
}
