package agent

import (
	"encoding/json"

	"manifold/internal/llm"
)

// Extract the screenshot before text budgeting. Direct tool consumers and the
// activity stream still receive the original web_screenshot response.
func splitToolImages(name string, payload []byte) ([]byte, []llm.GeneratedImage) {
	switch name {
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
	case "multi_tool_use_parallel":
		var fields map[string]json.RawMessage
		var results []map[string]json.RawMessage
		if json.Unmarshal(payload, &fields) != nil || json.Unmarshal(fields["results"], &results) != nil {
			return payload, nil
		}
		var images []llm.GeneratedImage
		for _, child := range results {
			var tool string
			if json.Unmarshal(child["tool_name"], &tool) != nil || tool != "web_screenshot" {
				continue
			}
			metadata, childImages := splitToolImages(tool, child["payload"])
			if len(childImages) > 0 {
				child["payload"] = metadata
				child["image_index"], _ = json.Marshal(len(images))
				images = append(images, childImages...)
			}
		}
		if len(images) > 0 {
			fields["results"], _ = json.Marshal(results)
			metadata, _ := json.Marshal(fields)
			return metadata, images
		}
	}
	return payload, nil
}
