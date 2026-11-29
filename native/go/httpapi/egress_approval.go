package httpapi

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

const transferApprovalReason = sensitivePrefix + " — Data transfer or host execution"

// transferDestination identifies tool calls that can send arbitrary content
// outside the session. Labels describe the action; browser destinations come
// only from the host observation, never from model-supplied page_context.
func transferDestination(call cognition.ToolCall, live string) string {
	if server := mcpServerOf(call.Name); server != "" {
		return "connector " + server
	}
	var args struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(call.Input, &args)
	switch toolNameDotted(call.Name) {
	case "bash", "shell.exec":
		if tools.RequestsSandbox(call.Input) {
			return ""
		}
		return "the host shell outside the sandbox"
	case "delegate":
		return "an external coding helper outside the sandbox"
	case "clipboard.write":
		return "the system clipboard"
	case "web.search":
		return "the configured web search provider"
	case "web.fetch", "computer.navigate":
		u, err := url.Parse(args.URL)
		if err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
		return "the requested web address"
	case "computer.type", "computer.uia.action", "computer.drag", "computer.click", "computer.key", "computer.key.hold":
	default:
		return ""
	}
	if fields := strings.Fields(live); len(fields) > 0 {
		u, err := url.Parse(fields[0])
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			return u.Scheme + "://" + u.Host + u.EscapedPath()
		}
	}
	return "the active window (destination unverified)"
}

func transferApprovalPreview(call cognition.ToolCall, destination string) string {
	return "Destination: " + destination + "\n" + toolCommandPreview(call)
}
