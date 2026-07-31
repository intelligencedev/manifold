package defaultprompt

import _ "embed"

const (
	Name = "manifold"
	// Version identifies the prompt template in the playground registry; bump
	// it whenever manifold.txt changes so onboarding seeds the new text
	// instead of matching the stored copy of the old version.
	//
	// 1.1: deduplicated against the composable instruction blocks. Workspace
	// and command rules, web research, HTML rendering mechanics, request_info
	// policy, and tool discovery now come solely from the [rules],
	// [web_search], [html_rendering], [request_info], and [tool_discovery]
	// blocks that compose around this prompt, and the capabilities list is
	// gone because the tool array and [available_tools] carry it. This file
	// holds only what is unique to the orchestrator role.
	Version = "1.1"
)

// Content is the default playground and specialist system prompt installed at onboarding.
//
//go:embed manifold.txt
var Content string
