package mastery

// What an objective asks of the learner, as its route classified it — and
// what its gate, its tools and the next step make of that.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// requireKp is an objective with a requirement.
func requireKp(id string, kt KnowledgeType, requirement Requirement) *KnowledgePoint {
	kp := testKp(id, kt)
	kp.MasteryRequirement = requirement
	return kp
}

// requirementStore is a path holding these objectives, as the tools see it.
func requirementStore(kps ...*KnowledgePoint) replaySemanticStore {
	progress := policyProgress(kps...)
	ReplaceModules(progress, progress.Modules)
	return replaySemanticStore{store: &replayStore{
		progress: progress, now: 1_800_000_000.0,
		events: []replayEvent{{Type: "path.created", Payload: map[string]any{}}},
	}}
}

// scriptedSource poses questions with a fixed id and without a shuffle.
func scriptedSource() ToolSource {
	return ToolSource{
		NewQuestionID: func() string { return "00000000000000000000000000000001" },
		Randbelow:     func(int) int { return 0 },
	}
}

// An objective that says no requirement of itself asks for mastery: a route
// stored before requirements existed is not re-graded by a field it never had.
func TestUnstatedRequirementIsMastery(t *testing.T) {
	require.Equal(t, RequirementMaster, testKp("kp", KnowledgeMemory).Requirement())
	require.Equal(t, RequirementMaster, requireKp("kp", KnowledgeMemory, " ").Requirement())
	require.True(t, testKp("kp", KnowledgeMemory).IsExamined())
}

// A designed objective's requirement is read under either of its keys, in the
// field's values or the Chinese words a route is designed in. One left out is
// left out of the materialized point too — that stays upstream's — and the
// design reads the default in afterwards.
func TestDesignedRequirementIsRead(t *testing.T) {
	raw := []any{map[string]any{
		"name": "Overview", "knowledge_points": []any{
			map[string]any{"name": "Unstated", "type": "memory"},
			map[string]any{"name": "Core", "type": "procedure", "requirement": "Master"},
			map[string]any{"name": "Background", "type": "concept", "mastery_requirement": "了解"},
			map[string]any{"name": "Skipped", "type": "concept", "requirement": "不要求"},
		},
	}}
	modules, err := MaterializeModules("p", raw, MaterializeOptions{})
	require.NoError(t, err)
	points := modules[0].KnowledgePoints
	require.Equal(t, Requirement(""), points[0].MasteryRequirement,
		"an unstated objective is materialized as upstream materializes it")
	require.Equal(t, RequirementMaster, points[1].MasteryRequirement)
	require.Equal(t, RequirementFamiliar, points[2].MasteryRequirement)
	require.Equal(t, RequirementNone, points[3].MasteryRequirement)

	WithDefaultRequirements(modules)
	require.Equal(t, DefaultRequirement, points[0].MasteryRequirement)
	require.Equal(t, RequirementMaster, points[1].MasteryRequirement, "a stated one is kept")

	// A word that names no requirement is malformed: an error to a strict
	// reader, the default to a draft.
	invalid := []any{map[string]any{"name": "Overview", "knowledge_points": []any{
		map[string]any{"name": "Odd", "type": "memory", "requirement": "expert"},
	}}}
	_, err = MaterializeModules("p", invalid, MaterializeOptions{Strict: true})
	require.Error(t, err)
	modules, err = MaterializeModules("p", invalid, MaterializeOptions{})
	require.NoError(t, err)
	require.Equal(t, DefaultRequirement, modules[0].KnowledgePoints[0].MasteryRequirement)

	// A stored path round-trips what it asks for.
	points[1].MasteryRequirement = RequirementUnderstand
	progress := policyProgress(points[1])
	reloaded := &LearningProgress{}
	require.NoError(t, reloaded.UnmarshalJSON(mustJSON(progress)))
	require.Equal(t, RequirementUnderstand, reloaded.Modules[0].KnowledgePoints[0].Requirement())
}

// The gate of an objective that asks only to be understood is one right
// answer; one that asks for mastery still takes three.
func TestUnderstandClearsOnOneRightAnswer(t *testing.T) {
	grade := func(progress *LearningProgress, questionID string, right bool) {
		t.Helper()
		answer := "wrong"
		if right {
			answer = "right"
		}
		expected := "right"
		_, err := ApplyGrade(progress, GradeParams{
			QuestionID: questionID, KnowledgePointID: "kp", ModuleID: "m1",
			UserAnswer: answer, ExpectedAnswer: expected, QuestionType: "short",
		}, SchedulerForProgress(progress), 1)
		require.NoError(t, err)
	}

	understood := policyProgress(requireKp("kp", KnowledgeMemory, RequirementUnderstand))
	require.False(t, IsMastered(understood, understood.Modules[0].KnowledgePoints[0]))
	grade(understood, "q1", true)
	require.True(t, IsMastered(understood, understood.Modules[0].KnowledgePoints[0]),
		"one right answer is what understanding asks for")
	require.Equal(t, 0.5, ObjectiveThreshold(understood.Modules[0].KnowledgePoints[0]))

	// Understanding can lapse: a wrong answer after the right one puts it back
	// below its bar until it is shown again.
	grade(understood, "q2", false)
	require.False(t, IsMastered(understood, understood.Modules[0].KnowledgePoints[0]))

	mastered := policyProgress(testKp("kp", KnowledgeMemory))
	grade(mastered, "q1", true)
	require.False(t, IsMastered(mastered, mastered.Modules[0].KnowledgePoints[0]),
		"mastery is not had on one right answer")

	// A concept objective asks no less than a passing explanation, whatever
	// its requirement: one explanation was already the lightest gate it had.
	idea := requireKp("kp", KnowledgeConcept, RequirementUnderstand)
	progress := policyProgress(idea)
	_, err := RecordQualitativeInMemory(progress, "kp", true, "in my words", nil, "s", "t", nil, 1)
	require.NoError(t, err)
	require.True(t, IsMastered(progress, idea))
	require.Equal(t, GateThreshold(KnowledgeConcept), ObjectiveThreshold(idea))
}

// An objective the learner only needs to be familiar with is one to teach,
// on any route and whatever its type: no question is posed or assessed on it,
// and the lesson itself is what clears it.
func TestFamiliarIsClearedByItsLesson(t *testing.T) {
	overview := requireKp("kp", KnowledgeMemory, RequirementFamiliar)

	// Taught first, as every familiar objective is — even on a route that
	// probes everything else.
	probing := policyProgress(overview, testKp("core", KnowledgeMemory))
	next := NextObjective(probing, 0, "")
	require.Equal(t, "teach", next.Action)
	require.Equal(t, RequirementFamiliar, next.Requirement)
	require.Equal(t, "taught", next.Gate)
	require.Contains(t, next.Reason, "No question is asked on it")
	require.Empty(t, TeachBeforeQuestion(probing),
		"a familiar objective has no question to hold back for teaching")
	require.False(t, IsMastered(probing, overview))

	store := requirementStore(overview)
	posed, err := QuizTool(store, ToolArgs{
		"knowledge_point_id": "kp", "question": "Which part holds the appendices?",
		"expected_answer": "Part V", "_session_id": "s", "_turn_id": "t",
	}, scriptedSource())
	require.NoError(t, err)
	require.False(t, posed.Success)
	require.Contains(t, posed.Content, "No question is asked on")
	require.Contains(t, posed.Content, "being taught is all its gate asks")
	require.Nil(t, store.store.progress.PendingQuestion, "nothing was posed")

	concept := requireKp("idea", KnowledgeConcept, RequirementFamiliar)
	store = requirementStore(concept)
	assessed, err := AssessTool(context.Background(), store,
		ToolArgs{"knowledge_point_id": "idea", "_learner_message": "in my words"}, noticeJudge(VerdictCorrect))
	require.NoError(t, err)
	require.False(t, assessed.Success)
	require.Empty(t, assessed.AssessmentOutcome, "nothing of it reached a gate")
	require.False(t, IsMastered(store.store.progress, concept))

	// The lesson is the record. It is written once, and it is what the next
	// step and the map read.
	RecordTaught(probing, "kp", "s-1", "t-1", 2)
	require.True(t, IsTaught(probing, "kp"))
	require.True(t, IsMastered(probing, overview))
	require.Equal(t, 1.0, DisplayMastery(probing, overview))
	require.Equal(t, "core", NextObjective(probing, 0, "").KnowledgePointID,
		"a taught objective is out of the way of the next one")
	RecordTaught(probing, "kp", "s-2", "t-2", 3)
	require.Equal(t, "t-1", probing.ExplainedObjectives["kp"]["delivery"].(map[string]any)["turn_id"],
		"a second lesson does not rewrite the first")

	// A design that replaces its objectives takes the record of the old ones.
	ReplaceModules(probing, []*LearningModule{NewLearningModule("m2", "New", 0)})
	require.Empty(t, probing.ExplainedObjectives)
}

// An objective the route does not require never stands in the learner's way:
// it is cleared from the start, never next, and in no count of what is owed.
func TestUnrequiredIsNeverNext(t *testing.T) {
	skipped, core := requireKp("skipped", KnowledgeConcept, RequirementNone), testKp("core", KnowledgeMemory)
	progress := policyProgress(skipped, core)
	require.True(t, IsMastered(progress, skipped))
	require.Equal(t, "none", GateKind(skipped))
	require.Equal(t, "core", NextObjective(progress, 0, "").KnowledgePointID)

	overview := MapSummary(progress, 0)
	counts := overview["counts"].(map[string]int)
	require.Equal(t, map[string]int{"mastered": 0, "learning": 0, "new": 1, "total": 1, "not_required": 1}, counts)
	require.False(t, overview["complete"].(bool))
	point := overview["modules"].([]any)[0].(map[string]any)["knowledge_points"].([]any)[0].(map[string]any)
	require.Equal(t, "not_required", point["status"])
	require.Equal(t, "none", point["requirement"])

	// A route of nothing but unrequired objectives is whole from the start.
	only := policyProgress(skipped)
	require.True(t, MapSummary(only, 0)["complete"].(bool))
}

// A learner's message asks for the lesson — "继续", "好，开始", "下一项" — or
// for something else; a long one says too much to be only "go on".
func TestContinuesLesson(t *testing.T) {
	for _, query := range []string{"", "  ", "继续", "好，继续。", "下一项", "开始", "嗯，开始学习吧", "继续翻译下一段", "go on", "Next one please"} {
		require.True(t, ContinuesLesson(query), query)
	}
	for _, query := range []string{
		"看一下学习进度", "今天先学什么？", "全书结构是什么", "直接出一道选择题考我", "现在的进度如何",
		"Show me my progress", strings.Repeat("继续", 20),
	} {
		require.False(t, ContinuesLesson(query), query)
	}
}

// What an objective asks is said where it is not mastery, on the next step,
// on the map and in its report — so every objective of a route designed
// before requirements existed reads exactly as it did.
func TestRequirementIsSaidWhereItIsNotMastery(t *testing.T) {
	legacy, core := testKp("legacy", KnowledgeMemory), requireKp("core", KnowledgeMemory, RequirementUnderstand)
	progress := policyProgress(legacy, core)
	next := NextObjective(progress, 0, "").ToDict()
	require.NotContains(t, next, "requirement")
	report := ObjectiveReport(progress, "legacy", 0)
	require.NotContains(t, report, "requirement")
	point := MapSummary(progress, 0)["modules"].([]any)[0].(map[string]any)["knowledge_points"].([]any)[0].(map[string]any)
	require.NotContains(t, point, "requirement")

	// One right answer clears the understood objective, and the next step
	// that follows it is the legacy one, asked for mastery.
	_, err := ApplyGrade(progress, GradeParams{
		QuestionID: "q1", KnowledgePointID: "core", ModuleID: "m1",
		UserAnswer: "right", ExpectedAnswer: "right", QuestionType: "short",
	}, SchedulerForProgress(progress), 1)
	require.NoError(t, err)
	next = NextObjective(progress, 0, "").ToDict()
	require.Equal(t, "legacy", next["knowledge_point_id"])
	require.Equal(t, 0.9, next["threshold"])
	require.NotContains(t, next, "requirement")

	understood := policyProgress(requireKp("core", KnowledgeMemory, RequirementUnderstand))
	step := NextObjective(understood, 0, "")
	require.Equal(t, "probe", step.Action, "an understood objective is probed like any other")
	_, err = ApplyGrade(understood, GradeParams{
		QuestionID: "q1", KnowledgePointID: "core", ModuleID: "m1",
		UserAnswer: "wrong", ExpectedAnswer: "right", QuestionType: "short",
	}, SchedulerForProgress(understood), 1)
	require.NoError(t, err)
	step = NextObjective(understood, 0, "")
	require.Equal(t, "practice", step.Action)
	require.Equal(t, 0.5, step.Threshold)
	require.Contains(t, step.Reason, "one right answer clears it")
}

func mustJSON(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}
