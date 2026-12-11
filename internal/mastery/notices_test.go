package mastery

// What a mastery_assess call came to, and the line the turn's answer ends
// with: the outcomes DeepTutor's _assessment_outcome reports, as its
// MasteryAssessTool reports them, and the notices of its mastery_loop pack.

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// noticeStore is a path with one concept objective, the kind mastery_assess
// is the gate of.
func noticeStore() replaySemanticStore {
	now := 1_800_000_000.0
	progress := NewLearningProgress("path-1", now)
	point := KnowledgePoint{
		ID: "kp-1", Name: "photosynthesis", Type: KnowledgeConcept, ModuleID: "m-1",
		PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{},
	}
	module := NewLearningModule("m-1", "Plants", 1)
	module.KnowledgePoints = []*KnowledgePoint{&point}
	ReplaceModules(progress, []*LearningModule{module})
	progress.KnowledgeTypes["kp-1"] = point.Type
	return replaySemanticStore{store: &replayStore{
		progress: progress, now: now,
		events: []replayEvent{{Type: "path.created", Payload: map[string]any{}}},
	}}
}

// noticeJudge rules every explanation alike, with the given result.
func noticeJudge(result VerdictResult) Judge {
	return func(_ context.Context, items []JudgeItem) (map[string]*Verdict, error) {
		out := map[string]*Verdict{}
		for _, item := range items {
			out[fmt.Sprint(item["question_id"])] = &Verdict{
				Result: result, Confidence: 0.9, Feedback: "Ruled.",
			}
		}
		return out, nil
	}
}

func assessOutcome(t *testing.T, args ToolArgs, result VerdictResult) *ToolOutcome {
	t.Helper()
	outcome, err := AssessTool(context.Background(), noticeStore(), args, noticeJudge(result))
	require.NoError(t, err)
	return outcome
}

// An explanation kept for its follow-up is "needs clarification" in a session
// and merely "not recorded" without one; a final verdict is "recorded"; an
// explanation nothing of which reached the gate is "not recorded". Each as
// upstream's MasteryAssessTool reports it.
func TestAssessToolReportsWhatItCameTo(t *testing.T) {
	explained := ToolArgs{"knowledge_point_id": "kp-1", "_learner_message": "Light makes sugar"}
	withSession := ToolArgs{
		"knowledge_point_id": "kp-1", "_learner_message": "Light makes sugar",
		"_session_id": "s-1", "_turn_id": "t-1",
	}

	kept := assessOutcome(t, withSession, VerdictUngraded)
	require.True(t, kept.Success)
	require.Equal(t, AssessmentNeedsClarification, kept.AssessmentOutcome)

	dropped := assessOutcome(t, explained, VerdictUngraded)
	require.True(t, dropped.Success)
	require.Equal(t, AssessmentNotRecorded, dropped.AssessmentOutcome)

	final := assessOutcome(t, withSession, VerdictCorrect)
	require.True(t, final.Success)
	require.Equal(t, AssessmentRecorded, final.AssessmentOutcome)

	nothing := assessOutcome(t, ToolArgs{"knowledge_point_id": "kp-1"}, VerdictCorrect)
	require.False(t, nothing.Success, "an explanation that is not there is refused")
	require.Equal(t, AssessmentNotRecorded, nothing.AssessmentOutcome)

	// Refused before any explanation was submitted, the call reports nothing:
	// an earlier assessment of the turn still stands.
	unknown := assessOutcome(t, ToolArgs{
		"knowledge_point_id": "kp-nope", "_learner_message": "Light makes sugar",
	}, VerdictCorrect)
	require.False(t, unknown.Success)
	require.Empty(t, unknown.AssessmentOutcome)
	require.False(t, ReportsAssessmentOutcome(unknown.AssessmentOutcome))
	require.True(t, ReportsAssessmentOutcome(AssessmentRecorded))
}

// The notices are DeepTutor's, in the learner's language; nothing is said of
// a verdict that was recorded or of an outcome that is not one.
func TestAssessmentNoticeIsSaidInTheLearnersLanguage(t *testing.T) {
	require.Equal(t, assessmentNotRecordedZH, AssessmentNotice(AssessmentNotRecorded, "zh-CN"))
	require.Equal(t, assessmentNeedsClarificationZH, AssessmentNotice(AssessmentNeedsClarification, "zh-TW"))
	require.Equal(t, assessmentNotRecordedEN, AssessmentNotice(AssessmentNotRecorded, "en"))
	require.Equal(t, assessmentNeedsClarificationEN, AssessmentNotice(AssessmentNeedsClarification, "ja-JP"))
	require.Empty(t, AssessmentNotice(AssessmentRecorded, "zh-CN"))
	require.Empty(t, AssessmentNotice("", "zh-CN"))
	require.Empty(t, AssessmentNotice("coverage_gap", "zh-CN"),
		"the coverage notices belong to evidence packets this build does not prepare")

	require.Contains(t, assessmentNotRecordedZH, "没有被记录为本学习目标的评估")
	require.Contains(t, assessmentNeedsClarificationZH, "尚未评分")
}

// The notice closes what the tutor wrote, stands alone over a card the turn
// ended on, and is never the whole of an answer that says nothing and shows
// no card: a notice does not end work still in progress. The chunk is what a
// stream that already showed the answer adds.
func TestWithAssessmentNoticeClosesTheAnswer(t *testing.T) {
	const notice = "Assessment status: not graded yet."
	const blank = "  \n"

	require.Equal(t, "Well tried.\n\n"+notice, WithAssessmentNotice(notice, "Well tried.", false))
	require.Equal(t, notice, WithAssessmentNotice(notice, "", true), "over a card, alone")
	require.Equal(t, "One more point.\n\n"+notice, WithAssessmentNotice(notice, "One more point.", true))
	require.Equal(t, blank, WithAssessmentNotice(notice, blank, false),
		"no answer, no card: a notice does not end work still in progress")
	require.Equal(t, "Well tried.", WithAssessmentNotice("", "Well tried.", false))

	require.Equal(t, "\n\n"+notice, AssessmentNoticeChunk(notice, "Well tried."))
	require.Equal(t, notice, AssessmentNoticeChunk(notice, ""))
	require.Empty(t, AssessmentNoticeChunk("", "Well tried."))
}
