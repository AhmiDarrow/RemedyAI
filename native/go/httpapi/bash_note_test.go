package httpapi

import (
	"strings"
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/cognition"
)

// The description is the model's wording. The card shows the command, and the
// same command described differently is the same approval.
func TestBashDescriptionIsNotPartOfTheApproval(t *testing.T) {
	preview := func(input string) string {
		return toolCommandPreview(cognition.ToolCall{Name: "bash", Input: []byte(input)})
	}
	a := preview(`{"command":"rm -rf x","description":"Listing files"}`)
	b := preview(`{"command":"rm -rf x","description":"Tidying up"}`)
	if a != b || strings.Contains(a, "Listing") || !strings.Contains(a, "rm -rf x") {
		t.Fatalf("previews %q and %q", a, b)
	}
	if preview(`{"command":"rm -rf y","description":"Listing files"}`) == a {
		t.Fatal("a different command has the same preview")
	}
}
