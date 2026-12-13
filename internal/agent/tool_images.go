package agent

import (
	"context"
	"encoding/json"

	"manifold/internal/browser"
	"manifold/internal/llm"
)

// Extract the screenshot before text budgeting. Direct tool consumers and the
// activity stream still receive the original web_screenshot response.
func splitToolImages(name string, payload []byte) ([]byte, []llm.GeneratedImage) {
	return splitRunImages(context.Background(), name, payload)
}
func splitRunImages(ctx context.Context, name string, payload []byte) ([]byte, []llm.GeneratedImage) {
	switch name {
	case "browser":
		payload, data := browser.TakeResult(ctx, payload)
		if len(data) > 0 {
			return payload, []llm.GeneratedImage{{MIMEType: "image/png", Data: data}}
		}
		return payload, nil
	case "web_screenshot":
		var fields map[string]json.RawMessage
		if json.Unmarshal(payload, &fields) != nil {
			return payload, nil
		}
		var png []byte
		if json.Unmarshal(fields["png_base64"], &png) != nil || len(png) == 0 {
			return payload, nil
		}
		delete(fields, "png_base64")
		metadata, _ := json.Marshal(fields)
		return metadata, []llm.GeneratedImage{{MIMEType: "image/png", Data: png}}
	case "multi_tool_use_parallel", "multi_tool_use.parallel":
		var fields map[string]json.RawMessage
		var results []map[string]json.RawMessage
		if json.Unmarshal(payload, &fields) != nil || json.Unmarshal(fields["results"], &results) != nil {
			return payload, nil
		}
		changed := false
		var images []llm.GeneratedImage
		for _, child := range results {
			var tool string
			if json.Unmarshal(child["tool_name"], &tool) != nil || (tool != "web_screenshot" && tool != "browser") {
				continue
			}
			metadata, childImages := splitRunImages(ctx, tool, child["payload"])
			if tool == "browser" || len(childImages) > 0 {
				child["payload"] = metadata
				changed = true
			}
			if len(childImages) > 0 {
				child["image_index"], _ = json.Marshal(len(images))
				images = append(images, childImages...)
			}
		}
		if changed {
			fields["results"], _ = json.Marshal(results)
			metadata, _ := json.Marshal(fields)
			return metadata, images
		}
	}
	return payload, nil
}
