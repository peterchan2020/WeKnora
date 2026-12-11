package mastery

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The guide fills its placeholders with the fixed guidance the snapshot leaves
// out, and adds nothing of its own: what a request carries beyond the template
// is stated by whoever puts it there.
func TestStatusGuideFillsTheSnapshotGuidance(t *testing.T) {
	template := "Read the snapshot.\n{working_brief}\n{open_question}\n{group_reply}"
	require.Equal(t, "Read the snapshot.\n"+WorkingBriefInstruction+"\n"+
		OpenQuestionInstruction+"\n"+GroupReplyInstruction, StatusGuide(template))
	require.Equal(t, "Guide.", StatusGuide("Guide."))
}

// A reference is written the one way the notice says to read it.
func TestStateReferenceNoticeMatchesWhatIsShared(t *testing.T) {
	for _, phrase := range []string{
		`{"$mastery_same_value": {"tool_call_id": "...", "pointer": "/..."}}`,
		"EXACTLY the same JSON value", "in the named tool result's full payload",
		"not external memory", "Historical status is not current progress.",
	} {
		require.Contains(t, StateReferenceNotice, phrase)
	}
	require.NotContains(t, StateReferenceNotice, "snapshot",
		"a snapshot is kept whole with the turn that read it, never referenced")
}
