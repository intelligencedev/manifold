package openai

import (
	"encoding/json"
	"strings"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	rs "github.com/openai/openai-go/v3/responses"

	"manifold/internal/llm"
)

func adaptResponsesTools(schemas []llm.ToolSchema) []rs.ToolUnionParam {
	return adaptResponsesToolsWithHostedWebSearch(schemas, true)
}

func adaptCodexAccountResponsesTools(schemas []llm.ToolSchema) []rs.ToolUnionParam {
	return adaptResponsesToolsWithHostedWebSearch(schemas, false)
}

func adaptResponsesToolsWithHostedWebSearch(schemas []llm.ToolSchema, hostedWebSearch bool) []rs.ToolUnionParam {
	out := make([]rs.ToolUnionParam, 0, len(schemas))
	for _, s := range schemas {
		if hostedWebSearch && isNativeWebSearchSchema(s.Name) {
			out = append(out, rs.ToolParamOfWebSearch(rs.WebSearchToolTypeWebSearch))
			continue
		}
		params := s.Parameters
		if params != nil {
			params = ensureStrictJSONSchema(params).(map[string]any)
		}
		fn := rs.FunctionToolParam{
			Name:        s.Name,
			Parameters:  params,
			Strict:      sdk.Bool(false),
			Description: sdk.String(s.Description),
		}
		out = append(out, rs.ToolUnionParam{OfFunction: &fn})
	}
	return out
}

func adaptResponsesInputWithLimit(msgs []llm.Message, toolOutputMaxChars int) (items rs.ResponseInputParam, instructions string) {
	toolCallNames := llm.ToolCallNames(msgs)
	items = make([]rs.ResponseInputItemUnionParam, 0, len(msgs))
	var sys []string
	for _, m := range msgs {
		if m.Compaction != nil {
			items = appendResponseCompaction(items, *m.Compaction)
			continue
		}
		items, sys = appendResponsesInputMessage(items, sys, m, false, nil, toolCallNames, toolOutputMaxChars)
	}
	if len(sys) > 0 {
		instructions = strings.Join(sys, "\n\n")
	}
	return items, instructions
}

func adaptResponsesInputWithImagesAndLimit(msgs []llm.Message, images []ImageAttachment, toolOutputMaxChars int) (items rs.ResponseInputParam, instructions string) {
	if len(images) == 0 {
		return adaptResponsesInputWithLimit(msgs, toolOutputMaxChars)
	}
	toolCallNames := llm.ToolCallNames(msgs)
	lastUserIdx := lastResponsesUserIndex(msgs)
	items = make([]rs.ResponseInputItemUnionParam, 0, len(msgs))
	var sys []string
	for i, m := range msgs {
		if m.Compaction != nil {
			items = appendResponseCompaction(items, *m.Compaction)
			continue
		}
		items, sys = appendResponsesInputMessage(items, sys, m, i == lastUserIdx, images, toolCallNames, toolOutputMaxChars)
	}
	if len(sys) > 0 {
		instructions = strings.Join(sys, "\n\n")
	}
	return items, instructions
}

func lastResponsesUserIndex(msgs []llm.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return i
		}
	}
	return -1
}

func appendResponsesInputMessage(
	items []rs.ResponseInputItemUnionParam,
	sys []string,
	m llm.Message,
	withImages bool,
	images []ImageAttachment,
	toolCallNames map[string]string,
	toolOutputMaxChars int,
) ([]rs.ResponseInputItemUnionParam, []string) {
	switch m.Role {
	case "system":
		if strings.TrimSpace(m.Content) != "" {
			sys = append(sys, m.Content)
		}
	case "user":
		items = append(items, responsesUserInputMessage(m, withImages, images))
	case "assistant":
		items = appendResponsesAssistantCalls(items, m)
	case "tool":
		items = appendResponsesToolOutput(items, m, toolCallNames, toolOutputMaxChars)
	}
	return items, sys
}

func responsesUserInputMessage(m llm.Message, withImages bool, images []ImageAttachment) rs.ResponseInputItemUnionParam {
	content := strings.TrimSpace(m.Content)
	if content == "" {
		content = " "
	}
	parts := rs.ResponseInputMessageContentListParam{rs.ResponseInputContentParamOfInputText(content)}
	if withImages {
		parts = responsesImageContentParts(content, images)
	}
	for _, img := range m.Images {
		parts = append(parts, responseInputImageContentParam(inlineImageAttachment(img).dataURL()))
	}
	return rs.ResponseInputItemUnionParam{OfInputMessage: &rs.ResponseInputItemMessageParam{
		Content: parts,
		Role:    "user",
	}}
}

func responsesImageContentParts(content string, images []ImageAttachment) rs.ResponseInputMessageContentListParam {
	parts := make(rs.ResponseInputMessageContentListParam, 0, 1+len(images))
	if strings.TrimSpace(content) != "" {
		parts = append(parts, rs.ResponseInputContentParamOfInputText(content))
	}
	for _, img := range images {
		if strings.TrimSpace(img.MimeType) == "" || strings.TrimSpace(img.Base64Data) == "" {
			continue
		}
		parts = append(parts, responseInputImageContentParam(img.dataURL()))
	}
	if len(parts) == 0 {
		parts = append(parts, rs.ResponseInputContentParamOfInputText(" "))
	}
	return parts
}

func appendResponsesAssistantCalls(items []rs.ResponseInputItemUnionParam, m llm.Message) []rs.ResponseInputItemUnionParam {
	if reasoning, ok := responsesReasoningInputItem(m.ThoughtSignature); ok {
		items = append(items, reasoning)
	}
	for _, tc := range m.ToolCalls {
		items = append(items, rs.ResponseInputItemParamOfFunctionCall(string(tc.Args), tc.ID, tc.Name))
	}
	return items
}

func responsesReasoningInputItem(signature string) (rs.ResponseInputItemUnionParam, bool) {
	signature = strings.TrimSpace(signature)
	if signature == "" {
		return rs.ResponseInputItemUnionParam{}, false
	}
	var marker struct {
		Type             string `json:"type"`
		ID               string `json:"id"`
		EncryptedContent string `json:"encrypted_content"`
	}
	if err := json.Unmarshal([]byte(signature), &marker); err != nil ||
		marker.Type != "reasoning" ||
		strings.TrimSpace(marker.ID) == "" ||
		strings.TrimSpace(marker.EncryptedContent) == "" {
		return rs.ResponseInputItemUnionParam{}, false
	}
	var reasoning rs.ResponseReasoningItem
	if err := json.Unmarshal([]byte(signature), &reasoning); err != nil {
		return rs.ResponseInputItemUnionParam{}, false
	}
	param := reasoning.ToParam()
	return rs.ResponseInputItemUnionParam{OfReasoning: &param}, true
}

func appendResponsesToolOutput(
	items []rs.ResponseInputItemUnionParam,
	m llm.Message,
	toolCallNames map[string]string,
	toolOutputMaxChars int,
) []rs.ResponseInputItemUnionParam {
	toolID := strings.TrimSpace(m.ToolID)
	if toolID == "" {
		return items
	}
	toolName, ok := toolCallNames[toolID]
	if !ok {
		return items
	}
	out := responsesToolOutput(m.Content, toolName, toolOutputMaxChars)
	if len(m.Images) == 0 {
		return append(items, rs.ResponseInputItemParamOfFunctionCallOutput(toolID, out))
	}
	parts := rs.ResponseFunctionCallOutputItemListParam{rs.ResponseFunctionCallOutputItemParamOfInputText(out)}
	for _, img := range m.Images {
		url := inlineImageAttachment(img).dataURL()
		parts = append(parts, rs.ResponseFunctionCallOutputItemUnionParam{OfInputImage: &rs.ResponseInputImageContentParam{ImageURL: param.NewOpt(url), Detail: "auto"}})
	}
	return append(items, rs.ResponseInputItemParamOfFunctionCallOutput(toolID, parts))
}

func responseInputImageContentParam(dataURL string) rs.ResponseInputContentUnionParam {
	return rs.ResponseInputContentUnionParam{
		OfInputImage: &rs.ResponseInputImageParam{
			Detail:   rs.ResponseInputImageDetailAuto,
			ImageURL: param.NewOpt(dataURL),
		},
	}
}

func appendResponseCompaction(items []rs.ResponseInputItemUnionParam, item llm.CompactionItem) []rs.ResponseInputItemUnionParam {
	if len(item.OutputItems) == 0 {
		return append(items, responseCompactionItemParam(item))
	}
	for _, raw := range item.OutputItems {
		items = append(items, param.Override[rs.ResponseInputItemUnionParam](raw))
	}
	return items
}

func responseCompactionItemParam(item llm.CompactionItem) rs.ResponseInputItemUnionParam {
	compaction := rs.ResponseCompactionItemParam{EncryptedContent: item.EncryptedContent}
	if strings.TrimSpace(item.ID) != "" {
		compaction.ID = param.NewOpt(item.ID)
	}
	return rs.ResponseInputItemUnionParam{OfCompaction: &compaction}
}
