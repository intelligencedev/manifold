package openai

import (
	"strings"

	sdk "github.com/openai/openai-go/v3"

	"manifold/internal/llm"
)

// AdaptSchemas converts internal llm.ToolSchema definitions into OpenAI SDK tool params.
func AdaptSchemas(schemas []llm.ToolSchema) []sdk.ChatCompletionToolUnionParam {
	out := make([]sdk.ChatCompletionToolUnionParam, 0, len(schemas))
	for _, s := range schemas {
		if isNativeWebSearchSchema(s.Name) {
			continue
		}
		def := sdk.FunctionDefinitionParam{
			Name:        s.Name,
			Description: sdk.String(s.Description),
			Parameters:  s.Parameters,
		}
		out = append(out, sdk.ChatCompletionFunctionTool(def))
	}
	return out
}

func isNativeWebSearchSchema(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "web_search")
}

func hasNativeWebSearchSchema(schemas []llm.ToolSchema) bool {
	for _, schema := range schemas {
		if isNativeWebSearchSchema(schema.Name) {
			return true
		}
	}
	return false
}

func nativeWebSearchSchema() llm.ToolSchema {
	return llm.ToolSchema{
		Name:        "web_search",
		Description: "Search the web for relevant sources.",
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func appendNativeWebSearchSchema(schemas []llm.ToolSchema) []llm.ToolSchema {
	if hasNativeWebSearchSchema(schemas) {
		return schemas
	}
	out := make([]llm.ToolSchema, 0, len(schemas)+1)
	out = append(out, schemas...)
	out = append(out, nativeWebSearchSchema())
	return out
}

// isGemini3Model detects Gemini 3 model identifiers in both bare and provider-prefixed forms.
// Examples that should match:
//
//	gemini-3-pro-preview
//	google/gemini-3-pro-preview
//	GOOGLE/GEMINI-3.5-FLASH (future variants)
//
// It intentionally looks for the substring "gemini-3" to be resilient to prefixes and suffixes.
// We avoid a broader "gemini" match to keep 2.5 series excluded from strict thought signature logic.
func isGemini3Model(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "gemini-3")
}

// AdaptMessages converts portable llm.Message history to OpenAI SDK message params.
func AdaptMessages(model string, msgs []llm.Message) []sdk.ChatCompletionMessageParamUnion {
	return adaptMessagesWithUserImages(model, msgs, nil)
}

func adaptMessagesWithUserImages(model string, msgs []llm.Message, images []ImageAttachment) []sdk.ChatCompletionMessageParamUnion {
	out := make([]sdk.ChatCompletionMessageParamUnion, 0, len(msgs))
	// Note: Gemini 3 thought_signature injection is NOT handled here
	// because the SDK doesn't preserve extra_content fields. For Gemini models,
	// use AdaptMessagesRaw to build the raw JSON payload.
	var pending []sdk.ChatCompletionContentPartUnionParam
	lastUser := lastResponsesUserIndex(msgs)
	for i, m := range msgs {
		switch m.Role {
		case "system":
			// Ensure system messages always have content
			content := m.Content
			if content == "" {
				content = "You are a helpful assistant." // Default system message
			}
			out = append(out, sdk.SystemMessage(content))
		case "user":
			// Ensure user messages always have content
			content := m.Content
			if content == "" {
				content = " " // Use a space instead of empty string
			}
			user := sdk.UserMessage(content)
			var userImages []ImageAttachment
			if i == lastUser {
				userImages = append(userImages, images...)
			}
			for _, img := range m.Images {
				userImages = append(userImages, inlineImageAttachment(img))
			}
			if len(userImages) > 0 {
				user = sdk.UserMessage(imageChatContentParts(user.OfUser, userImages))
			}
			out = append(out, user)
		case "assistant":
			if len(m.ToolCalls) == 0 {
				// Ensure assistant messages always have content, even if empty
				content := m.Content
				if content == "" {
					content = " " // Use a space instead of empty string to avoid template errors
				}
				out = append(out, sdk.AssistantMessage(content))
			} else {
				// Always set content for assistant messages with tool calls
				content := m.Content
				if content == "" {
					content = " " // Use a space instead of empty string to avoid template errors
				}
				unionMsg := sdk.AssistantMessage(content)
				asst := unionMsg.OfAssistant

				for _, tc := range m.ToolCalls {
					fn := sdk.ChatCompletionMessageFunctionToolCallParam{
						ID: tc.ID,
						Function: sdk.ChatCompletionMessageFunctionToolCallFunctionParam{
							Arguments: string(tc.Args),
							Name:      tc.Name,
						},
					}
					asst.ToolCalls = append(asst.ToolCalls, sdk.ChatCompletionMessageToolCallUnionParam{OfFunction: &fn})
				}
				out = append(out, unionMsg)
			}
		case "tool":
			// Ensure tool messages always have valid content
			content := m.Content
			if content == "" {
				content = `{"error": "empty tool response"}` // Provide a default JSON response
			}
			out = append(out, sdk.ToolMessage(content, m.ToolID))
			if len(m.Images) > 0 {
				pending = append(pending, sdk.TextContentPart("Images from tool call "+m.ToolID))
				for _, img := range m.Images {
					part, ok := imageChatContentPart(inlineImageAttachment(img))
					if ok {
						pending = append(pending, part)
					}
				}
			}
			// Keep the reply to every parallel tool call before the synthetic user turn.
			if len(pending) > 0 && (i+1 == len(msgs) || msgs[i+1].Role != "tool") {
				out = append(out, sdk.UserMessage(pending))
				pending = nil
			}
		}
	}
	return out
}
