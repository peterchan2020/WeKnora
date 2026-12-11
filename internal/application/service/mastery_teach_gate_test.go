package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// A route is taught before it is quizzed, unless its learner asked to be
// tested. Nobody is asked how they want to be taught, and the diagnostic
// default opened every route on a question.
func TestMasteryServiceRouteIsTaughtBeforeItIsQuizzed(t *testing.T) {
	f := newMasteryServiceFixture(t)
	ctx := context.Background()
	next := func(pathID string) map[string]any {
		outcome, err := f.service.Status(ctx, 7, pathID, mastery.StatusOptions{Now: f.service.Now()})
		require.NoError(t, err)
		return payloadOf(t, outcome, "mastery_status")["next"].(map[string]any)
	}

	taught := f.create(ctx, "learner", "", "带我逐章读这本书")
	f.activate(ctx, taught.ID)
	step := next(taught.ID)
	require.Equal(t, "teach", step["action"])
	require.Contains(t, step["reason"], "teach before assessing")

	// A learner who asked to be tested, or to go over what they studied, is
	// probed first.
	for _, goal := range []string{"考考我线性代数", "Quiz me on linear algebra"} {
		probed := f.create(ctx, "learner", "", goal)
		f.activate(ctx, probed.ID)
		require.Equal(t, "probe", next(probed.ID)["action"], goal)
	}
}

// What a turn opens with names the objectives a question waits for the tutor
// to teach: every untouched one on a teach-first route, and one the learner
// has just missed.
func TestMasteryOpenTurnSaysWhatWaitsForTeaching(t *testing.T) {
	f := newJudgeFixture(t)
	f.bind("s1")

	opening, err := f.service.OpenTurn(f.ctx, 7, "s1", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"kp_mem": mastery.TeachUntouched, "kp_con": mastery.TeachUntouched},
		opening.TeachFirst, "nothing on this route has been taught yet")

	// The learner picks wrong on their card: the objective now waits for the
	// gap to be taught, whichever objective the tutor turns to next.
	f.pose(&mastery.PendingQuestion{
		QuestionID: "q-pick", KnowledgePointID: "kp_mem", ModuleID: "m1",
		Prompt: "What is 2 + 2?", QuestionType: "choice", ExpectedAnswer: "4",
		Options: []*mastery.PendingOption{{Label: "A", Body: "3"}, {Label: "B", Body: "4"}},
	})
	opening, err = f.service.OpenTurn(f.ctx, 7, "s1", "turn-2",
		&types.MasteryCardAnswer{QuestionID: "q-pick", Text: "A"}, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"kp_mem": mastery.TeachMissed, "kp_con": mastery.TeachUntouched},
		opening.TeachFirst)
	require.Empty(t, f.models.chat.requests, "a wrong pick is settled by the stored key")

	// A turn on no path, or one whose route cannot be read, opens with no such
	// map: a question refused there would be refused blind.
	off, err := f.service.OpenTurn(f.ctx, 7, "session-ordinary", "turn-1", nil, nil, types.MasteryModels{}, nil)
	require.NoError(t, err)
	require.Nil(t, off)
}
