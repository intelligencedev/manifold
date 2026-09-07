package skillstate

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/llm"
)

func stepCall(payload string) llm.Message {
	return llm.Message{
		Role:      "assistant",
		ToolCalls: []llm.ToolCall{{Name: StepToolName, ID: "call_1", Args: json.RawMessage(payload)}},
	}
}

func TestDecodeStepFromToolCall(t *testing.T) {
	t.Parallel()

	step, err := DecodeStep(stepCall(`{
		"reasoning": "shelf 42 shipped",
		"state_patch": {"inventory": {"shelf_42": null}, "cursor": 7},
		"action": {"tool": "bash", "args": {"cmd": "ls"}}
	}`))
	require.NoError(t, err)

	require.Equal(t, "shelf 42 shipped", step.Reasoning)
	require.Equal(t, map[string]any{"shelf_42": nil}, step.Patch["inventory"])
	require.Equal(t, 7.0, step.Patch["cursor"], "numbers normalize to float64 so patches compare with decoded state")
	require.NotNil(t, step.Action)
	require.Equal(t, "bash", step.Action.Tool)
	require.JSONEq(t, `{"cmd":"ls"}`, string(step.Action.Args))
	require.False(t, step.Done)
}

func TestDecodeStepDoneWithoutAction(t *testing.T) {
	t.Parallel()

	step, err := DecodeStep(stepCall(`{"reasoning":"found it","state_patch":{},"done":true,"result":"flag{x}"}`))
	require.NoError(t, err)

	require.True(t, step.Done)
	require.Equal(t, "flag{x}", step.Result)
	require.Nil(t, step.Action)
}

func TestDecodeStepDropsBlankAction(t *testing.T) {
	t.Parallel()

	step, err := DecodeStep(stepCall(`{"reasoning":"x","state_patch":{},"action":{"tool":"  "}}`))
	require.NoError(t, err)
	require.Nil(t, step.Action)
}

func TestDecodeStepFromFencedJSON(t *testing.T) {
	t.Parallel()

	msg := llm.Message{
		Role: "assistant",
		Content: "First I check the shelf.\n\nThen I record it.\n\n" +
			"```json\n{\"reasoning\":\"noted\",\"state_patch\":{\"a\":1},\"action\":{\"tool\":\"wait\"}}\n```\n",
	}

	step, err := DecodeStep(msg)
	require.NoError(t, err)
	require.Equal(t, 1.0, step.Patch["a"])
	require.Equal(t, "wait", step.Action.Tool)
}

func TestDecodeStepPrefersLastFencedBlock(t *testing.T) {
	t.Parallel()

	msg := llm.Message{
		Role: "assistant",
		Content: "Considered this shape:\n```json\n{\"state_patch\":{\"a\":1}}\n```\n" +
			"but settled on:\n```json\n{\"state_patch\":{\"b\":2}}\n```",
	}

	step, err := DecodeStep(msg)
	require.NoError(t, err)
	require.NotContains(t, step.Patch, "a")
	require.Equal(t, 2.0, step.Patch["b"])
}

func TestDecodeStepFromBareObject(t *testing.T) {
	t.Parallel()

	step, err := DecodeStep(llm.Message{Role: "assistant", Content: `{"state_patch":{"a":"1"}}`})
	require.NoError(t, err)
	require.Equal(t, "1", step.Patch["a"])
}

func TestDecodeStepErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		msg  llm.Message
	}{
		{name: "no step at all", msg: llm.Message{Role: "assistant", Content: "I'll go look at the shelf."}},
		{
			name: "wrong tool called",
			msg: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
				{Name: "bash", ID: "c1", Args: json.RawMessage(`{"cmd":"ls"}`)},
			}},
		},
		{name: "malformed arguments", msg: stepCall(`{"state_patch": {`)},
		{name: "patch is not an object", msg: stepCall(`{"state_patch": "everything is fine"}`)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeStep(tt.msg)
			require.Error(t, err)
		})
	}
}

func TestStepToolSchema(t *testing.T) {
	t.Parallel()

	schema := StepToolSchema(ctfSpec())
	require.Equal(t, StepToolName, schema.Name)

	properties := schema.Parameters["properties"].(map[string]any)
	require.Contains(t, properties, "reasoning")
	require.Contains(t, properties, "state_patch")
	require.Equal(t, []any{"reasoning", "state_patch"}, schema.Parameters["required"])

	action := properties["action"].(map[string]any)["properties"].(map[string]any)
	require.Equal(t, []any{"bash", "submit"}, action["tool"].(map[string]any)["enum"])
}

// An empty enum is not valid JSON Schema, so a spec with no declared actions
// must omit it rather than emit an empty list.
func TestStepToolSchemaOmitsEmptyActionEnum(t *testing.T) {
	t.Parallel()

	schema := StepToolSchema(Spec{})
	properties := schema.Parameters["properties"].(map[string]any)
	action := properties["action"].(map[string]any)["properties"].(map[string]any)

	require.NotContains(t, action["tool"].(map[string]any), "enum")
}
