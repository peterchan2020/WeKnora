package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// routeFixture is an active path of these objectives, with a chat session on
// it, and a learner who asked to be taken through the material.
func routeFixture(t *testing.T, points ...*mastery.KnowledgePoint) *masteryServiceFixture {
	t.Helper()
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	path := f.create(ctx, "learner", "", "带我逐章读这本书")
	require.NoError(t, f.service.Mutate(ctx, 7, path.ID, func(tx interfaces.MasteryPathTx) error {
		tx.Progress().Modules = []*mastery.LearningModule{{
			ID: "m1", Name: "Preface", PassThreshold: 0.7, KnowledgePoints: points,
		}}
		for _, point := range points {
			tx.Progress().KnowledgeTypes[point.ID] = point.Type
		}
		tx.Touch()
		return nil
	}))
	_, err := f.service.ActivatePath(ctx, 7, "learner", path.ID)
	require.NoError(t, err)
	require.NoError(t, f.service.(*masteryService).paths.BindSession(ctx, &types.MasteryPathSession{
		SessionID: "s1", TenantID: 7, UserID: "learner", PathID: path.ID,
	}))
	return f
}

func routePoint(id string, kind mastery.KnowledgeType, requirement mastery.Requirement,
) *mastery.KnowledgePoint {
	return &mastery.KnowledgePoint{
		ID: id, Name: id, Type: kind, ModuleID: "m1", MasteryRequirement: requirement,
		PrerequisiteIDs: []string{}, TopicSourceIDs: []string{}, RequiredVisualTasks: []string{},
	}
}

// nextObjective is what the path's status says to work on now.
func nextObjective(t *testing.T, f *masteryServiceFixture, pathID string) map[string]any {
	t.Helper()
	outcome, err := f.service.Status(context.Background(), 7, pathID,
		mastery.StatusOptions{Now: f.service.Now()})
	require.NoError(t, err)
	return payloadOf(t, outcome, "mastery_status")["next"].(map[string]any)
}

// A turn that opens on an objective only to be taught names it, and its
// lesson is what records it: no tool of the tutor's does, and without the
// record the tutor would have taught the overview again every turn.
func TestMasteryTurnRecordsTheLessonOfAnObjectiveOnlyToBeTaught(t *testing.T) {
	overview := routePoint("kp-overview", mastery.KnowledgeMemory, mastery.RequirementFamiliar)
	core := routePoint("kp-core", mastery.KnowledgeProcedure, mastery.RequirementMaster)
	f := routeFixture(t, overview, core)
	ctx, pathID := context.Background(), f.path(t).ID

	opening, err := f.service.OpenTurn(ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, "kp-overview", opening.TeachOnly)
	// The learner opened this turn with a message of their own: a route may
	// be designed on what they wrote.
	require.False(t, opening.FromCard)
	// No question is asked on the objective to teach; the core objective
	// behind it is one a question waits for the tutor to teach.
	require.NotContains(t, opening.TeachFirst, "kp-overview")
	require.Equal(t, mastery.TeachUntouched, opening.TeachFirst["kp-core"])

	// A turn that taught nothing records nothing: the objective is still next.
	require.NoError(t, f.service.RecordLesson(ctx, 7, opening.TeachOnly, "s1", "turn-1", false))
	require.Equal(t, "kp-overview", nextObjective(t, f, pathID)["knowledge_point_id"])

	// The lesson clears it, and the next objective is the goal's core.
	require.NoError(t, f.service.RecordLesson(ctx, 7, opening.TeachOnly, "s1", "turn-1", true))
	next := nextObjective(t, f, pathID)
	require.Equal(t, "kp-core", next["knowledge_point_id"])
	require.Equal(t, "teach", next["action"], "a probing learner's route still teaches its core first")

	// An examined objective is opened by its answers, never by a lesson.
	require.NoError(t, f.service.RecordLesson(ctx, 7, "kp-core", "s1", "turn-2", true))
	next = nextObjective(t, f, pathID)
	require.Equal(t, "kp-core", next["knowledge_point_id"])
	require.Equal(t, 0.0, next["mastery"])

	// And nothing is named to teach where the next objective is examined.
	opening, err = f.service.OpenTurn(ctx, 7, "s1", "turn-3", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Empty(t, opening.TeachOnly)

	// The route's card says what each objective asks, and nothing of mastery.
	view, err := f.service.DescribePath(ctx, 7, "learner", pathID)
	require.NoError(t, err)
	require.Equal(t, "familiar", view.Modules[0].KnowledgePoints[0].Requirement)
	require.Empty(t, view.Modules[0].KnowledgePoints[1].Requirement)
}

// The learner declining a question on its card sets the objective aside: the
// turn opens on the next objective, and the tutor is told not to ask again
// on the skipped one at once.
func TestMasteryCardSkipSetsTheObjectiveAside(t *testing.T) {
	facts := routePoint("kp-mem", mastery.KnowledgeMemory, mastery.RequirementMaster)
	idea := routePoint("kp-con", mastery.KnowledgeConcept, mastery.RequirementMaster)
	f := routeFixture(t, facts, idea)
	pathID := f.path(t).ID
	require.NoError(t, f.service.Mutate(context.Background(), 7, pathID, func(tx interfaces.MasteryPathTx) error {
		_, _, err := mastery.RegisterQuestion(tx, &mastery.PendingQuestion{
			QuestionID: "q-pick", KnowledgePointID: "kp-mem", ModuleID: "m1",
			Prompt: "What is 2 + 2?", QuestionType: "choice", ExpectedAnswer: "4",
			Options: []*mastery.PendingOption{{Label: "A", Body: "3"}, {Label: "B", Body: "4"}},
		}, mastery.RegisterParams{SessionID: "s1", TurnID: "t1"})
		if err != nil {
			return err
		}
		_, err = mastery.MarkQuestionAwaiting(tx, "q-pick", "s1", "t1")
		return err
	}))

	opening, err := f.service.OpenTurn(context.Background(), 7, "s1", "turn-2", nil,
		&types.MasteryCardSkip{QuestionID: "q-pick"}, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, mastery.SkipSeed, opening.Seed)
	require.Contains(t, opening.Seed, "do not pose another question on that objective now")
	require.Len(t, opening.Steps, 1)
	skip := opening.Steps[0].ToolCalls[0].Result.Data["mastery_skip_question"].(map[string]any)
	require.Equal(t, true, skip["objective_deferred"])
	require.Equal(t, "kp-con", skip["next"].(map[string]any)["knowledge_point_id"],
		"the next objective is not the one just declined")

	// It comes back once nothing else is left.
	next := nextObjective(t, f, pathID)
	require.Equal(t, "kp-con", next["knowledge_point_id"])
	require.NoError(t, f.service.Mutate(context.Background(), 7, pathID, func(tx interfaces.MasteryPathTx) error {
		mastery.RecordQualitativeInMemory(tx.Progress(), "kp-con", true, "in my words", nil, "s1", "t3", nil, 1)
		tx.Touch()
		return nil
	}))
	next = nextObjective(t, f, pathID)
	require.Equal(t, "kp-mem", next["knowledge_point_id"])
	require.Equal(t, 0.0, next["mastery"], "declining a question earns nothing")
}

// f.path is the learner's one path.
func (f *masteryServiceFixture) path(t *testing.T) *types.MasteryPath {
	t.Helper()
	paths, err := f.service.ListPaths(context.Background(), 7, "learner")
	require.NoError(t, err)
	require.Len(t, paths, 1)
	return paths[0]
}
