package mastery

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLoadGolden replays loading stored paths: the decoder accepts exactly the
// documents the upstream model accepts, and what it builds from them
// serializes back to the same document.
func TestLoadGolden(t *testing.T) {
	var payload struct {
		goldenHeader
		Cases []struct {
			Name   string          `json:"name"`
			Doc    string          `json:"doc"`
			Error  *string         `json:"error"`
			Loaded json.RawMessage `json:"loaded"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(loadGolden(t, "load_cases.json"), &payload))
	for _, c := range payload.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var progress LearningProgress
			err := json.Unmarshal([]byte(c.Doc), &progress)
			if c.Error != nil {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			requireJSONEqual(t, c.Name, withoutStamps(parseFixtureJSON(t, c.Loaded)),
				withoutStamps(toComparableDocument(t, progress)))
		})
	}
}

// withoutStamps drops the timestamps the upstream model defaults to its clock
// on load — the aggregate's created_at and updated_at, the profile's
// updated_at — where this port leaves them zero for the caller to stamp on
// save. Every other record in the fixtures carries its timestamp.
func withoutStamps(value any) any {
	if document, ok := value.(map[string]any); ok {
		delete(document, "created_at")
		delete(document, "updated_at")
		if profile, ok := document["learner_profile"].(map[string]any); ok {
			delete(profile, "updated_at")
		}
	}
	return value
}

// TestLoadRejectsLeavesTheAggregateUntouched pins the error contract of the
// decoder: a rejected document changes nothing.
func TestLoadRejectsLeavesTheAggregateUntouched(t *testing.T) {
	progress := NewLearningProgress("b1", 0)
	before := toJSON(t, progress)

	err := json.Unmarshal([]byte(`{"book_id": "b2", "modules": [null]}`), progress)
	require.ErrorContains(t, err, "modules[0]: null is not a module")
	require.JSONEq(t, before, toJSON(t, progress))
}

// TestRecordsMarshalCollectionsNotEmpty pins the other half of the same
// contract: a record built by hand serializes like model_dump, with every
// collection an object or an array, so the Python engine can load it back.
func TestRecordsMarshalCollectionsNotEmpty(t *testing.T) {
	require.JSONEq(t, `{"id":"kp1","name":"One","type":"memory","module_id":"m1",
		"prerequisite_ids":[],"topic_source_ids":[],"required_visual_tasks":[]}`,
		toJSON(t, &KnowledgePoint{ID: "kp1", Name: "One", Type: KnowledgeMemory, ModuleID: "m1"}))
	require.JSONEq(t, `{"id":"m1","name":"M","order":0,"pass_threshold":0,"objective":"",
		"knowledge_points":[]}`,
		toJSON(t, &LearningModule{ID: "m1", Name: "M"}))
	require.JSONEq(t, `{"total_questions":0,"correct_count":0,"module_mastery":{}}`,
		toJSON(t, &DiagnosticResult{}))
	require.JSONEq(t, `{"question_id":"q","knowledge_point_id":"kp1","module_id":"",
		"is_correct":false,"result":null,"user_answer":null,"error_type":null,
		"self_attribution":"","mastery_estimate":0,"timestamp":0,"voided":false,
		"void_reason":"","independent":false,"visual_context":{}}`,
		toJSON(t, &QuizAttempt{QuestionID: "q", KnowledgePointID: "kp1"}))
	require.JSONEq(t, `{"id":"e","question_id":"q","knowledge_point_id":"kp1","module_id":"m1",
		"error_type":"application","self_attribution":"","ai_confirmation":"",
		"retry_history":[],"status":"","created_at":0}`,
		toJSON(t, &ErrorRecord{
			ID: "e", QuestionID: "q", KnowledgePointID: "kp1",
			ModuleID: "m1", ErrorType: ErrorApplication,
		}))
	require.JSONEq(t, `{"evidence_id":"","question_id":"","knowledge_point_id":"kp1",
		"timestamp":0,"source":"","assessment_type":"","result":"","quality":null,
		"hints_used":0,"attempt_count":0,"confidence":null,"learner_answer":"",
		"feedback":"","reference_answer":"","missing":"","assessment_scope":"",
		"response_time":null,"session_id":"","turn_id":"","visual_context":{}}`,
		toJSON(t, &LearningEvidence{KnowledgePointID: "kp1"}))
	require.JSONEq(t, `{"prior_knowledge":"","target_level":"","time_budget":"","preferences":"",
		"teaching_strategy":"","notes":"","teaching_preferences":{},
		"teaching_observations":{},"updated_at":0}`,
		toJSON(t, &LearnerProfile{}))
	require.JSONEq(t, `{"question_id":"q","knowledge_point_id":"kp1","module_id":"",
		"prompt":"","question_type":"","expected_answer":"","options":[],
		"explanation":"","difficulty":"","source_evidence":{},"assistance_used":false,
		"assistance_context":{},"created_at":0,"visual_context":{},
		"accepted_answers":[],"questions":[]}`,
		toJSON(t, &PendingQuestion{QuestionID: "q", KnowledgePointID: "kp1"}))
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return string(data)
}
