package agent

import (
	"testing"

	"manifold/internal/llm"

	"github.com/stretchr/testify/assert"
)

func TestPromptTextsStripsPromptAnnotations(t *testing.T) {
	t.Parallel()
	history := []llm.Message{
		{Role: "system", Content: "Conversation summary: earlier chat."},
		{Role: "user", Content: "I moved to Jersey City."},
		{Role: "assistant", Content: "Congratulations on the move!"},
		{Role: "tool", Content: "weather: sunny", ToolID: "t1"},
	}
	msgs := BuildInitialLLMMessages("sys", "Where do I live?", history)
	msgs = AddRuntimeContextToCurrentUserMessage(msgs, "## Beliefs\n- none")

	tests := []struct {
		name      string
		userInput string
		msgs      []llm.Message
		want      []string
	}{
		{
			name:      "annotated history and current request",
			userInput: "Where do I live?",
			msgs:      msgs,
			want:      []string{"Where do I live?", "I moved to Jersey City.", "Congratulations on the move!", "weather: sunny"},
		},
		{
			name:      "no history",
			userInput: "  hello  ",
			msgs:      BuildInitialLLMMessages("sys", "hello", nil),
			want:      []string{"hello"},
		},
		{
			name: "empty",
			want: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, promptTexts(tt.userInput, tt.msgs))
		})
	}
}
