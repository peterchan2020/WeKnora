package mastery

// Ports of the status-identity tests of
// deeptutor/learning/tests/test_mastery_mode.py at DeepTutor commit a3bbcc70b
// (v1.7.5): what mastery_status tells the tutor about the goal it is standing
// in. They are driven through the tool, as upstream drives them, over the
// guided stub store (see guided_mastery_updates_test.go); the identity is the
// one the service hands the tool from the path's row, where upstream reads it
// from the topic. Inputs and assertions are the upstream ones.
//
// The rest of that upstream file is not ported, because what it tests is not
// in this build:
//
//   - test_changing_the_map_belongs_to_outline_alone,
//     test_examining_belongs_to_study_and_review,
//     test_everything_else_is_shared_by_every_mode,
//     test_a_conversation_that_never_recorded_a_mode_is_not_restricted,
//     test_an_outline_mode_conversation_cannot_examine_the_learner,
//     test_a_study_mode_conversation_cannot_replace_the_agreed_outline,
//     test_review_refuses_a_knowledge_point_that_is_not_mastered_yet,
//     test_review_may_re_examine_something_already_mastered_even_when_not_due,
//     test_switching_mode_rebinds_the_live_turn_and_returns_the_new_framing,
//     test_a_tool_refused_for_the_wrong_mode_works_after_switching,
//     test_studying_a_goal_with_no_outline_is_the_one_refused_switch,
//     test_switching_to_review_is_never_refused,
//     test_revising_is_reachable_from_a_lesson_by_switching:
//     the outline / study / review mode table, its call-time enforcement and
//     mastery_mode. This build mounts the study mode only (see the head of
//     tools_pipeline.go); there is no mode to record, enforce or switch.
//   - test_a_freshly_created_goal_is_never_reported_as_belonging_nowhere and
//     test_a_scratch_conversation_still_offers_the_goals_built_elsewhere:
//     both read goals out of the status message — the goal the learner just
//     created, or the ones built elsewhere with mastery_switch to continue
//     one. An empty path here names its goal in the payload's path_name and
//     goal; its message carries neither invitation to wander, but names no
//     goal and no tool. And this build has no mastery_paths /
//     mastery_switch: a turn on no path is told so by NoPathMessage.
//   - test_study_never_offers_to_do_the_reviewing_itself,
//     test_naming_an_activity_is_documented_as_a_mode_request: rules for
//     modes, in upstream's mastery_loop.yaml prompt pack.
//   - test_the_outline_metaphor_is_gone_from_learner_facing_copy: reads the
//     same prompt pack; this build's tutor prompt is another file, in
//     config/prompt_templates/agent_system_prompt.yaml.

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// guidedSemantics is the stub store as the tool pipelines see it.
type guidedSemantics struct{ store *guidedStore }

func (s guidedSemantics) Mutate(fn func(tx InteractionTx) error) error {
	return s.store.replayStore.mutate(fn)
}

// guidedCreateGoal is the upstream _create_goal: a path named, with a stated goal,
// and deliberately without an outline. The service reads both off the path's
// row and hands them to the tool as its identity.
func guidedCreateGoal(pathID, goal string) *guidedStore {
	return &guidedStore{
		replayStore: &replayStore{
			progress: NewLearningProgress(pathID, guidedNow),
			events:   []replayEvent{{Type: "path.created", Payload: map[string]any{}}},
			now:      guidedNow,
		},
		identity: StatusIdentity{PathID: pathID, PathName: "中国近代史", Goal: goal},
	}
}

// guidedBuild is the upstream _build: the outline that agrees on one module, with
// the ids materialize_modules gives it.
func guidedBuild(store *guidedStore) {
	module := NewLearningModule("test_path_m0", "前向过程", 0)
	module.Objective = "说清楚噪声是怎么一步步加上去的"
	module.KnowledgePoints = []*KnowledgePoint{
		{ID: "test_path_m0_kp0", Name: "加噪调度", Type: KnowledgeConcept, ModuleID: module.ID},
		{ID: "test_path_m0_kp1", Name: "重参数化技巧", Type: KnowledgeConcept, ModuleID: module.ID},
	}
	store.progress.Modules = []*LearningModule{module}
	store.progress.CurrentModuleID = module.ID
	for _, point := range module.KnowledgePoints {
		store.progress.KnowledgeTypes[point.ID] = point.Type
	}
}

// guidedStatus is what MasteryStatusTool.execute returns, decoded.
func guidedStatus(t *testing.T, store *guidedStore) map[string]any {
	t.Helper()
	outcome, err := StatusTool(guidedSemantics{store}, store.identity,
		StatusOptions{Now: store.now})
	require.NoError(t, err)
	require.True(t, outcome.Success, outcome.Content)
	payload := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(outcome.Content), &payload))
	return payload
}

// The tutor could not see the sentence the learner wrote when they created
// the goal — the map carries a name, and the goal lived only in the dashboard.
// A conversation inside a brand-new goal therefore read as a conversation
// standing nowhere.
func TestStatusNamesTheGoalItIsStandingIn(t *testing.T) {
	store := guidedCreateGoal("test_path", "我想学习中国近代史")

	payload := guidedStatus(t, store)

	require.Equal(t, "empty", payload["status"])
	require.Equal(t, "test_path", payload["path_id"])
	require.Equal(t, "中国近代史", payload["path_name"])
	require.Equal(t, "我想学习中国近代史", payload["goal"])
}

// Not only the empty case: the tutor should know which goal it is teaching
// on every round, not just before there is an outline.
func TestABuiltGoalReportsItsIdentityToo(t *testing.T) {
	store := guidedCreateGoal("test_path", "我想学习中国近代史")
	guidedBuild(store)

	payload := guidedStatus(t, store)

	require.Equal(t, "active", payload["status"])
	require.Equal(t, "我想学习中国近代史", payload["goal"])
	require.Equal(t, "test_path", payload["path_id"])
}
