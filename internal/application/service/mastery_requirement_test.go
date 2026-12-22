package service

import (
	"context"
	"encoding/json"
	"errors"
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
	require.NoError(t, f.service.RecordLessons(ctx, 7, "", "", "", "s1", "turn-1", types.MasteryModels{}))
	require.Equal(t, "kp-overview", nextObjective(t, f, pathID)["knowledge_point_id"])

	// The lesson clears it, and the next objective is the goal's core.
	require.NoError(t, f.service.RecordLessons(ctx, 7, "全书分成五个部分，第 1 章属于 Part I。",
		opening.TeachOnly, "", "s1", "turn-1", types.MasteryModels{}))
	next := nextObjective(t, f, pathID)
	require.Equal(t, "kp-core", next["knowledge_point_id"])
	require.Equal(t, "teach", next["action"], "a probing learner's route still teaches its core first")

	// An examined objective is opened by its answers, never by a lesson.
	require.NoError(t, f.service.RecordLessons(ctx, 7, "全书分成五个部分，第 1 章属于 Part I。",
		"kp-core", "", "s1", "turn-2", types.MasteryModels{}))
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

// What a turn settled beyond the objective the learner asked for is read by
// the judge, from the reply and from the learner's own message. A turn that
// went on to the next objective in the same reply taught it; one that only
// announced it did not; what the learner stated in their own words, with the
// reply not correcting them, is settled by it; a judge that cannot be reached
// records nothing, and the next turn teaches it again.
func TestMasteryTurnRecordsWhatTheReplyWentOnToTeach(t *testing.T) {
	atomicity := routePoint("kp-atomicity", mastery.KnowledgeConcept, mastery.RequirementFamiliar)
	atomicity.Name = "事务的原子性含义与引擎支持前提"
	engine := routePoint("kp-engine", mastery.KnowledgeConcept, mastery.RequirementFamiliar)
	engine.Name = "存储引擎对显式事务的支持"
	core := routePoint("kp-core", mastery.KnowledgeProcedure, mastery.RequirementMaster)
	core.Name = "按语句执行顺序推演余额"
	const reply = "事务的原子性要求成批操作要么全部执行、要么完全不执行；存储引擎对显式事务的支持是前提，" +
		"InnoDB 支持而 MyISAM 不支持。下一项是按语句执行顺序推演余额。"
	lessonOf := func(f *masteryServiceFixture, asked, turn string) {
		f.t.Helper()
		require.NoError(f.t, f.service.RecordLessons(context.Background(), 7, reply, asked, "", "s1", turn,
			types.MasteryModels{}))
	}
	shownToJudge := func(f *masteryServiceFixture) (shown, learner string, ids []string) {
		f.t.Helper()
		require.Len(f.t, f.models.chat.requests, 1)
		var payload struct {
			Reply      string `json:"reply"`
			Learner    string `json:"learner"`
			Objectives []struct {
				ID string `json:"id"`
			} `json:"objectives"`
		}
		require.NoError(f.t, json.Unmarshal([]byte(f.models.chat.requests[0].messages[1].Content), &payload))
		for _, objective := range payload.Objectives {
			ids = append(ids, objective.ID)
		}
		return payload.Reply, payload.Learner, ids
	}
	askedObjectives := func(f *masteryServiceFixture, reply string) []string {
		f.t.Helper()
		shown, _, ids := shownToJudge(f)
		require.Equal(f.t, reply, shown)
		return ids
	}

	// A turn that opened on something else, and taught the objective the
	// route names next in the same reply: no objective was asked for, and the
	// judge is asked about the whole run the reply may have taught.
	f := routeFixture(t, atomicity, engine, core)
	f.models.chat = &fakeMasteryChat{replies: []string{`{"taught":["kp-atomicity"]}`}}
	lessonOf(f, "", "turn-1")
	require.Equal(t, []string{"kp-atomicity", "kp-engine"}, askedObjectives(f, reply))
	next := nextObjective(t, f, f.path(t).ID)
	require.Equal(t, "kp-engine", next["knowledge_point_id"], "the one the judge named is taught")
	require.Equal(t, "teach", next["action"])

	// The one the learner asked for is taught by the reply itself, and the
	// judge is asked only about the rest of the run.
	f = routeFixture(t, atomicity, engine, core)
	f.models.chat = &fakeMasteryChat{replies: []string{`{"taught":["kp-engine","kp-core"]}`}}
	lessonOf(f, "kp-atomicity", "turn-1")
	require.Equal(t, []string{"kp-engine"}, askedObjectives(f, reply))
	next = nextObjective(t, f, f.path(t).ID)
	require.Equal(t, "kp-core", next["knowledge_point_id"], "an objective the judge was not asked about is not taught")

	// An objective the route has not come to is taught as soon as a reply
	// explains it: a learner who asks for the rest of the background is given
	// it in one reply, and an examined objective is not in its way.
	savepoint := routePoint("kp-savepoint", mastery.KnowledgeConcept, mastery.RequirementFamiliar)
	savepoint.Name = "保留点的用法与释放时机"
	const rest = reply + "保留点的用法与释放时机：SAVEPOINT 在事务里立一个标记，ROLLBACK TO 回到它，事务照常继续。"
	f = routeFixture(t, atomicity, engine, core, savepoint)
	f.models.chat = &fakeMasteryChat{replies: []string{`{"taught":["kp-savepoint"]}`}}
	require.NoError(t, f.service.RecordLessons(context.Background(), 7, rest, "", "", "s1", "turn-1",
		types.MasteryModels{}))
	require.Equal(t, []string{"kp-atomicity", "kp-engine", "kp-savepoint"}, askedObjectives(f, rest))
	left, loadErr := f.service.LoadState(context.Background(), 7, f.path(t).ID)
	require.NoError(t, loadErr)
	require.True(t, mastery.IsTaught(left, "kp-savepoint"))
	require.False(t, mastery.IsTaught(left, "kp-atomicity"), "only what the judge named is taught")

	// What the learner states in their own words, with the reply not
	// correcting them, is settled by the message they wrote: a reply that
	// only says it is right records what the learner showed.
	f = routeFixture(t, atomicity, engine, core)
	f.models.chat = &fakeMasteryChat{replies: []string{`{"taught":["kp-engine"]}`}}
	const own = "存储引擎对显式事务的支持是前提：InnoDB 支持事务，MyISAM 不支持，所以只有 InnoDB 能显式回滚。"
	const right = "对，你说的没错。"
	require.NoError(t, f.service.RecordLessons(context.Background(), 7, right, "", own, "s1", "turn-1",
		types.MasteryModels{}))
	shown, learner, ids := shownToJudge(f)
	require.Equal(t, right, shown)
	require.Equal(t, own, learner, "the judge reads what the learner wrote")
	require.Contains(t, ids, "kp-engine")
	stated, loadErr := f.service.LoadState(context.Background(), 7, f.path(t).ID)
	require.NoError(t, loadErr)
	require.True(t, mastery.IsTaught(stated, "kp-engine"), "what the learner stated is kept")
	require.False(t, mastery.IsTaught(stated, "kp-atomicity"), "only what the judge named is taught")

	// A reply that only announces an objective does not teach it.
	f = routeFixture(t, atomicity, engine, core)
	f.models.chat = &fakeMasteryChat{replies: []string{`{"taught":[]}`}}
	lessonOf(f, "", "turn-1")
	require.Equal(t, "kp-atomicity", nextObjective(t, f, f.path(t).ID)["knowledge_point_id"])

	// A judge that cannot be reached records nothing of what it was to read.
	f = routeFixture(t, atomicity, engine, core)
	f.models.chat = &fakeMasteryChat{fail: errors.New("the provider is down")}
	lessonOf(f, "", "turn-1")
	require.Equal(t, "kp-atomicity", nextObjective(t, f, f.path(t).ID)["knowledge_point_id"])

	// An objective the reply never speaks of is not worth a ruling.
	const quiet = "事务的原子性要求成批操作要么全部执行、要么完全不执行，别的以后再说。"
	f = routeFixture(t, atomicity, engine, core)
	f.models.chat = &fakeMasteryChat{replies: []string{`{"taught":["kp-atomicity"]}`}}
	require.NoError(t, f.service.RecordLessons(context.Background(), 7, quiet, "", "", "s1", "turn-1",
		types.MasteryModels{}))
	require.Equal(t, []string{"kp-atomicity"}, askedObjectives(f, quiet))

	// And what the reply taught is kept with the turn that taught it.
	progress, err := f.service.LoadState(context.Background(), 7, f.path(t).ID)
	require.NoError(t, err)
	require.True(t, mastery.IsTaught(progress, "kp-atomicity"))
	require.False(t, mastery.IsTaught(progress, "kp-engine"))
	delivery := progress.ExplainedObjectives["kp-atomicity"]["delivery"].(map[string]any)
	require.Equal(t, "turn-1", delivery["turn_id"])
	require.Equal(t, "s1", delivery["session_id"])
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
