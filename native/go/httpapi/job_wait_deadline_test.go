package httpapi

import (
	"testing"

	"github.com/AhmiDarrow/RemedyAI/native/go/tools"
)

// The longest jobs wait must end by itself: a deadline at or under it turns
// "still running" into a failed call.
func TestJobsDeadlineIsPastTheLongestWait(t *testing.T) {
	if got := deadlineForTool("jobs"); got <= tools.JobWaitMax {
		t.Fatalf("jobs deadline %s, longest wait %s", got, tools.JobWaitMax)
	}
}
