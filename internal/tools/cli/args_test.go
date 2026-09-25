package cli

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"manifold/internal/config"
)

func TestSplitArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		in      string
		want    []string
		wantErr string
	}{
		{name: "empty", in: "", want: nil},
		{name: "whitespace only", in: "  \t ", want: nil},
		{name: "plain words", in: "status --short", want: []string{"status", "--short"}},
		{name: "collapses whitespace", in: "  a \t b  ", want: []string{"a", "b"}},
		{name: "double quotes group", in: `commit -m "fix the bug"`, want: []string{"commit", "-m", "fix the bug"}},
		{name: "single quotes literal", in: `grep 'a|b $x'`, want: []string{"grep", "a|b $x"}},
		{name: "empty quoted arg", in: `a "" b`, want: []string{"a", "", "b"}},
		{name: "adjacent quotes join", in: `--msg="hello world"`, want: []string{"--msg=hello world"}},
		{name: "escaped quote in double quotes", in: `"say \"hi\""`, want: []string{`say "hi"`}},
		{name: "other backslash kept in double quotes", in: `"a\nb"`, want: []string{`a\nb`}},
		{name: "backslash escapes space", in: `my\ file.txt`, want: []string{"my file.txt"}},
		{name: "operators inside quotes allowed", in: `"a;b" 'c&d' "x>y"`, want: []string{"a;b", "c&d", "x>y"}},
		{name: "unterminated double", in: `"abc`, wantErr: "unterminated \" quote"},
		{name: "unterminated single", in: `'abc`, wantErr: "unterminated ' quote"},
		{name: "pipe rejected", in: "log | head", wantErr: "shell syntax '|'"},
		{name: "semicolon rejected", in: "a; b", wantErr: "shell syntax ';'"},
		{name: "and rejected", in: "a && b", wantErr: "shell syntax '&'"},
		{name: "redirect rejected", in: "a > out.txt", wantErr: "shell syntax '>'"},
		{name: "variable rejected", in: "$HOME", wantErr: "shell syntax '$'"},
		{name: "variable in double quotes rejected", in: `"$HOME"`, wantErr: "shell syntax '$'"},
		{name: "backtick rejected", in: "`pwd`", wantErr: "shell syntax '`'"},
		{name: "newline rejected", in: "a\nb", wantErr: `shell syntax '\n'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := splitArgs(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("splitArgs(%q) error = %v, want containing %q", tt.in, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("splitArgs(%q) unexpected error: %v", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("splitArgs(%q) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestCLIArgsUnmarshalJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		in      string
		want    cliArgs
		wantErr string
	}{
		{name: "array", in: `["status","--short"]`, want: cliArgs{"status", "--short"}},
		{name: "empty array", in: `[]`, want: cliArgs{}},
		{name: "null", in: `null`, want: nil},
		{name: "string", in: `"status --short"`, want: cliArgs{"status", "--short"}},
		{name: "string with quotes", in: `"commit -m \"fix bug\""`, want: cliArgs{"commit", "-m", "fix bug"}},
		{name: "empty string", in: `""`, want: nil},
		{name: "scalars stringified", in: `["-n", 5, 1.5, -2, true]`, want: cliArgs{"-n", "5", "1.5", "-2", "true"}},
		{name: "string with pipe", in: `"log | head"`, wantErr: "args: shell syntax '|'"},
		{name: "object element", in: `["a", {"b":1}]`, wantErr: "args[1]: must be a string"},
		{name: "null element", in: `["a", null]`, wantErr: "args[1]: must be a string"},
		{name: "nested array element", in: `[["a"]]`, wantErr: "args[0]: must be a string"},
		{name: "number", in: `5`, wantErr: "args must be an array of strings"},
		{name: "object", in: `{"a":"b"}`, wantErr: "args must be an array of strings"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got cliArgs
			err := json.Unmarshal([]byte(tt.in), &got)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Unmarshal(%s) error = %v, want containing %q", tt.in, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Unmarshal(%s) unexpected error: %v", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Unmarshal(%s) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestDecodeRunArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		in       string
		want     runArgs
		wantErrs []string
	}{
		{
			name: "canonical",
			in:   `{"command":"git","args":["status"],"timeout_seconds":10,"stdin":"x"}`,
			want: runArgs{Command: "git", Args: cliArgs{"status"}, TimeoutSeconds: 10, Stdin: "x"},
		},
		{
			name: "string args",
			in:   `{"command":"git","args":"status --short"}`,
			want: runArgs{Command: "git", Args: cliArgs{"status", "--short"}},
		},
		{
			name: "no args",
			in:   `{"command":"ls"}`,
			want: runArgs{Command: "ls"},
		},
		{
			name:     "empty payload",
			in:       ``,
			wantErrs: []string{"empty arguments", runCLIExample},
		},
		{
			name:     "whitespace payload",
			in:       "  ",
			wantErrs: []string{"empty arguments", runCLIExample},
		},
		{
			name:     "invalid json",
			in:       `{"command":`,
			wantErrs: []string{"invalid arguments: arguments are not valid JSON", runCLIExample},
		},
		{
			name:     "wrong command type",
			in:       `{"command":["git"]}`,
			wantErrs: []string{"invalid arguments: command must be of type string, got array", runCLIExample},
		},
		{
			name:     "wrong timeout type",
			in:       `{"command":"go","timeout_seconds":"30"}`,
			wantErrs: []string{"invalid arguments: timeout_seconds must be of type integer, got string", runCLIExample},
		},
		{
			name:     "shell syntax in string args",
			in:       `{"command":"git","args":"log | head"}`,
			wantErrs: []string{"invalid arguments: args: shell syntax '|'", runCLIExample},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := decodeRunArgs(json.RawMessage(tt.in))
			if len(tt.wantErrs) > 0 {
				if err == nil {
					t.Fatalf("decodeRunArgs(%s) expected error", tt.in)
				}
				for _, want := range tt.wantErrs {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("decodeRunArgs(%s) error = %q, want containing %q", tt.in, err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeRunArgs(%s) unexpected error: %v", tt.in, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("decodeRunArgs(%s) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestRunCLIToolAcceptsStringArgs(t *testing.T) {
	t.Parallel()

	exec := NewExecutor(testExecConfig(config.ExecCommandRule{ID: "allow-printf", Decision: "allow", Pattern: []string{"printf"}}), t.TempDir(), 0)
	payload, err := NewTool(exec).Call(context.Background(), json.RawMessage(`{"command":"printf","args":"'%s-%s' \"a b\" c"}`))
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	res, ok := payload.(ExecResult)
	if !ok {
		t.Fatalf("payload type = %T, want ExecResult", payload)
	}
	if !res.OK || res.Stdout != "a b-c" {
		t.Fatalf("unexpected result: %#v", res)
	}
}

func TestRunCLIToolSchemaDescribesArgs(t *testing.T) {
	t.Parallel()

	schema := NewTool(NewExecutor(testExecConfig(), t.TempDir(), 0)).JSONSchema()
	params := schema["parameters"].(map[string]any)
	props := params["properties"].(map[string]any)
	argsProp := props["args"].(map[string]any)
	if argsProp["type"] != "array" {
		t.Fatalf("args type = %v, want array", argsProp["type"])
	}
	desc, _ := argsProp["description"].(string)
	if !strings.Contains(desc, "array") {
		t.Fatalf("args description = %q, want guidance about arrays", desc)
	}
}
