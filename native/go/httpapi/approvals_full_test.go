package httpapi

import (
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

// The mode button passes through ask and auto on its way to full. A command that
// asked in between waited 25 minutes with full on.
func TestEnteringFullReleasesWaitingCommandsButNoOwnerMoment(t *testing.T) {
	q := newApprovalQueue()
	_ = q.SetMode("ask")
	ask := func(tool, input, origin string) string {
		call := cognition.ToolCall{Name: tool, Input: []byte(input)}
		sid := "s1"
		preview := transferApprovalPreview(call, transferDestination(call, ""))
		return q.EnqueueOrigin(tool, preview, transferApprovalReason, &sid, "", origin).ID
	}
	want := map[string]string{
		ask("bash", `{"command":"cargo test"}`, ""):            "approved",
		ask("bash", `{"command":"cat ~/.ssh/id_ed25519"}`, ""): "pending",
		ask("bash", `{"command":"curl x --amount=5"}`, ""):     "pending",
		ask("bash", `{"command":"ls"}`, "telegram:42"):         "pending",
		ask("delegate", `{"mission":"tidy the repo"}`, ""):     "pending",
		ask("clipboard.write", `{"text":"hello"}`, ""):         "pending",
	}
	_ = q.SetMode("auto")
	for id := range want {
		if got := q.items[id].Status; got != "pending" {
			t.Fatalf("auto released %s", q.items[id].Command)
		}
	}
	_ = q.SetMode("full")
	for id, status := range want {
		if got := q.items[id].Status; got != status {
			t.Errorf("%s: %s, want %s", q.items[id].Command, got, status)
		}
	}
}
