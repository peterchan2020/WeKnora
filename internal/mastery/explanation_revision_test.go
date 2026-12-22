package mastery

// A later explanation of an explanation: the judge is shown what the learner
// said about the objective before, so that a reply which says the earlier
// claim does not hold is read as the correction it is, and only what is still
// missing is asked for.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// explanationJudge records the items it was asked to rule on, and passes
// every explanation.
func explanationJudge(asked *[]JudgeItem) Judge {
	return func(_ context.Context, items []JudgeItem) (map[string]*Verdict, error) {
		*asked = items
		return map[string]*Verdict{"kp-1": {
			Result: VerdictCorrect, Confidence: 0.9, Feedback: "Clear.",
			ReferenceAnswer: "A complete explanation of the objective.",
		}}, nil
	}
}

func TestTheJudgeIsShownWhatTheLearnerSaidBefore(t *testing.T) {
	const revised = "A failed statement does not roll back by itself; the application does."
	assess := func(t *testing.T, store replaySemanticStore, turnID string, asked *[]JudgeItem) {
		t.Helper()
		outcome, err := AssessTool(context.Background(), store, ToolArgs{
			"knowledge_point_id": "kp-1", "_learner_message": revised,
			"_session_id": "s-1", "_turn_id": turnID,
		}, explanationJudge(asked))
		require.NoError(t, err)
		require.True(t, outcome.Success, outcome.Content)
	}

	var asked []JudgeItem
	store := noticeStore()
	assess(t, store, "t-2", &asked)
	require.Len(t, asked, 1)
	require.NotContains(t, asked[0], "prior_explanation", "a first explanation is graded as it stands")
	require.NotContains(t, JudgeInstruction(PublicJudgeItems(asked)), "prior_explanation")

	// The same objective again, after an explanation was recorded on it.
	asked = nil
	store.store.progress.FeynmanExplanations["kp-1"] = "Any failed statement rolls the whole thing back."
	assess(t, store, "t-3", &asked)
	require.Len(t, asked, 1)
	require.Equal(t, "Any failed statement rolls the whole thing back.", asked[0]["prior_explanation"])
	instruction := JudgeInstruction(PublicJudgeItems(asked))
	require.Contains(t, instruction, "prior_explanation")
	require.Contains(t, instruction, "explicitly negates the earlier mistake")
	require.Contains(t, instruction, "do not ask for the rest again")
}
