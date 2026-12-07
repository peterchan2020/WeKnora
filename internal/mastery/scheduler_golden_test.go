package mastery

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSchedulerGolden replays the upstream scheduler over scripted evidence
// sequences: the live transition, the replayed transition, and the projected
// review queue must match what the Python engine produced at the recorded
// commit.
func TestSchedulerGolden(t *testing.T) {
	var payload struct {
		goldenHeader
		Cases []struct {
			Name             string   `json:"name"`
			KnowledgeType    string   `json:"knowledge_type"`
			DesiredRetention *float64 `json:"desired_retention"`
			InitialNow       float64  `json:"initial_now"`
			Events           []struct {
				Ts             float64  `json:"ts"`
				Result         string   `json:"result"`
				Quality        *float64 `json:"quality"`
				AssessmentType string   `json:"assessment_type"`
				Source         string   `json:"source"`
				Hints          int      `json:"hints"`
				Attempts       int      `json:"attempts"`
			} `json:"events"`
			QueueNow      float64 `json:"queue_now"`
			LiveState     any     `json:"live_state"`
			ReplayedState any     `json:"replayed_state"`
			ReviewQueue   []any   `json:"review_queue"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(loadGolden(t, "scheduler_cases.json"), &payload))

	for _, c := range payload.Cases {
		t.Run(c.Name, func(t *testing.T) {
			knowledgeType, err := ParseKnowledgeType(c.KnowledgeType)
			require.NoError(t, err)
			desired := defaultDesiredRetention
			if c.DesiredRetention != nil {
				desired = *c.DesiredRetention
			}
			scheduler, err := NewSchedulerWithOptions(SchedulerOptions{DesiredRetention: desired})
			require.NoError(t, err)

			evidence := make([]*LearningEvidence, 0, len(c.Events))
			for _, raw := range c.Events {
				event := NewLearningEvidence("kp1")
				event.Timestamp = raw.Ts
				event.AssessmentType = raw.AssessmentType
				event.Result = raw.Result
				event.Quality = raw.Quality
				event.HintsUsed = raw.Hints
				event.AttemptCount = raw.Attempts
				event.Source = raw.Source
				evidence = append(evidence, event)
			}

			live, err := scheduler.GetInitialState(knowledgeType, c.InitialNow, desired)
			require.NoError(t, err)
			for _, event := range evidence {
				scheduler.ScheduleReview(live, knowledgeType, event, event.Timestamp)
			}
			requireJSONEqual(t, "live_state", c.LiveState,
				toComparableDocument(t, live))

			replayed, err := scheduler.Replay(knowledgeType, evidence, ReplayOptions{
				Now:              &c.InitialNow,
				DesiredRetention: &desired,
			})
			require.NoError(t, err)
			requireJSONEqual(t, "replayed_state", c.ReplayedState,
				toComparableDocument(t, replayed))

			progress := NewLearningProgress("fixture", replayFixtureStart)
			progress.KnowledgeTypes["kp1"] = knowledgeType
			progress.RepetitionStates.Set("kp1", live)
			queue := scheduler.BuildReviewQueue(progress, c.QueueNow)
			requireJSONEqual(t, "review_queue", c.ReviewQueue,
				toComparableDocument(t, queue))
		})
	}
}
