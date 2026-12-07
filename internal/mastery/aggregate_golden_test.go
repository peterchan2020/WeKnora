// Replay tests for the differential fixtures the Python engine generated.
package mastery

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAggregateGolden replays the post-grade aggregate mutations against the
// states the upstream Python service produced under the same fixed clock
// (the generator patched the engine's time.time to START+DAY).
func TestAggregateGolden(t *testing.T) {
	var payload struct {
		goldenHeader
		Cases []struct {
			Name     string `json:"name"`
			Progress any    `json:"progress"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(loadGolden(t, "aggregate_cases.json"), &payload))
	for _, c := range payload.Cases {
		t.Run(c.Name, func(t *testing.T) {
			progress := replayAggregateCase(t, c.Name)
			requireJSONEqual(t, c.Name, normalizeForCompare(c.Progress),
				toComparableDocument(t, progress))
		})
	}
}

// TestHintsGolden replays the hint count of an answer from whatever its
// visual context carries. Python keeps integers of any size; beyond the int
// range the port saturates, the one place the two differ.
func TestHintsGolden(t *testing.T) {
	var payload struct {
		goldenHeader
		Hints []struct {
			Value      any      `json:"value"`
			Assistance bool     `json:"assistance"`
			Hints      *float64 `json:"hints"`
			Error      *string  `json:"error"`
		} `json:"hints"`
	}
	require.NoError(t, json.Unmarshal(loadGolden(t, "aggregate_cases.json"), &payload))
	for i, c := range payload.Hints {
		name := fmt.Sprintf("hints[%d]", i)
		hints, err := assistedHints(GradeParams{
			VisualContext:  map[string]any{"hints_used": c.Value},
			AssistanceUsed: c.Assistance,
		})
		if c.Error != nil {
			require.Error(t, err, name)
			continue
		}
		require.NoError(t, err, name)
		expected := *c.Hints
		switch {
		case expected >= math.MaxInt:
			require.Equal(t, math.MaxInt, hints, name)
		case expected <= math.MinInt:
			require.Equal(t, math.MinInt, hints, name)
		default:
			require.Equal(t, int(expected), hints, name)
		}
	}
}

// replayAggregateCase re-runs the fixture's mutation sequence in Go. The
// clock the Python generator patched equals replayFixtureStart + one day.
func replayAggregateCase(t *testing.T, name string) *LearningProgress {
	t.Helper()
	now := replayFixtureStart + replayFixtureDay
	bookID := map[string]string{
		"quiz_fail_then_success":     "agg-quiz",
		"qualitative_fail_then_pass": "agg-qualitative",
		"recompute_and_replace":      "agg-recompute",
	}[name]
	build := func() *LearningProgress {
		progress := NewLearningProgress(bookID, replayFixtureStart)
		kp1 := &KnowledgePoint{
			ID: "kp1", Name: "One", Type: KnowledgeMemory, ModuleID: "m1",
			PrerequisiteIDs: []string{}, TopicSourceIDs: []string{},
			RequiredVisualTasks: []string{},
		}
		kp2 := &KnowledgePoint{
			ID: "kp2", Name: "Two", Type: KnowledgeConcept, ModuleID: "m1",
			PrerequisiteIDs: []string{}, TopicSourceIDs: []string{},
			RequiredVisualTasks: []string{},
		}
		module := NewLearningModule("m1", "M1", 0)
		module.KnowledgePoints = []*KnowledgePoint{kp1, kp2}
		ReplaceModules(progress, []*LearningModule{module})
		return progress
	}

	switch name {
	case "quiz_fail_then_success":
		progress := build()
		scheduler := NewScheduler()
		_, err := ApplyGrade(progress, GradeParams{
			QuestionID: "q1", KnowledgePointID: "kp1", ModuleID: "m1",
			UserAnswer: "nope", ExpectedAnswer: "yes", QuestionType: "short",
			SessionID: "s1", TurnID: "t1",
		}, scheduler, now)
		require.NoError(t, err)
		_, err = ApplyGrade(progress, GradeParams{
			QuestionID: "q2", KnowledgePointID: "kp1", ModuleID: "m1",
			UserAnswer: "yes", ExpectedAnswer: "yes", QuestionType: "short",
			SessionID: "s1", TurnID: "t2",
		}, scheduler, now)
		require.NoError(t, err)
		return progress

	case "qualitative_fail_then_pass":
		progress := build()
		scheduler := NewScheduler()
		_, err := RecordQualitativeInMemory(progress, "kp2", false, "muddled", scheduler,
			"s9", "t9", nil, now)
		require.NoError(t, err)
		progress.LearningEvidence = []*LearningEvidence{}
		progress.FeynmanExplanations = map[string]string{}
		progress.MasteryLevels = map[string]float64{}
		progress.QualitativeMastery = map[string]bool{}
		_, err = RecordQualitativeInMemory(progress, "kp2", true, "clear explanation", scheduler,
			"s9", "t10", nil, now)
		require.NoError(t, err)
		return progress

	case "recompute_and_replace":
		progress := build()
		scheduler := NewScheduler()
		attemptOne := NewQuizAttempt("q1", "kp1", "m1", true, replayFixtureStart)
		attemptTwo := NewQuizAttempt("q2", "kp1", "m1", false, replayFixtureStart+2*replayFixtureDay)
		progress.QuizAttempts = []*QuizAttempt{attemptOne, attemptTwo}
		require.NoError(t, RecomputeObjectiveState(progress, "kp1", scheduler, now))
		ReplaceModules(progress, progress.Modules)
		return progress

	default:
		t.Fatalf("unknown aggregate case %q", name)
		return nil
	}
}
