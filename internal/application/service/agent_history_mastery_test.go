package service

import (
	"context"
	"testing"

	agenttoken "github.com/Tencent/WeKnora/internal/agent/token"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withOpenings gives each stored turn the mastery opening the engine kept with
// it: turn i gets snapshots[i-1] and rulings[i-1], on a step of its own.
func withOpenings(rows []*types.Message, snapshots, rulings []string) []*types.Message {
	for i := 1; i < len(rows); i += 2 {
		rows[i].AgentSteps = append(types.AgentSteps{{
			Opening: &types.TurnOpening{Snapshot: snapshots[(i-1)/2], Ruling: rulings[(i-1)/2]},
		}}, rows[i].AgentSteps...)
	}
	return rows
}

func turnIDs(msgs []chat.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.TurnID
	}
	return out
}

// A turn on a mastery path opens on the path's status and on whatever the
// engine had already ruled. The next turn replays what each earlier turn
// opened on: the ruling every time, the snapshot only when it changed, as
// DeepTutor's tutor appends a snapshot when the status moved.
func TestLoadAgentHistoryReplaysTheTurnOpenings(t *testing.T) {
	rows := withOpenings(storedTurns(3),
		[]string{"status A", "status A", "status B"},
		[]string{"ruling one", "ruling two", "ruling three"})

	got, _, err := LoadAgentHistory(context.Background(), &historyRepo{rows: rows}, "s1", unlimitedBudget, false)
	require.NoError(t, err)

	require.Equal(t, []string{
		`<mastery scope="this_turn">
  <status_snapshot>
    status A
  </status_snapshot>
  <engine_ruling>
    ruling one
  </engine_ruling>
</mastery>`, "question 1", "answer 1",
		// The path did not move: the second turn repeats no snapshot, but its
		// ruling is its own.
		`<mastery scope="this_turn">
  <engine_ruling>
    ruling two
  </engine_ruling>
</mastery>`, "question 2", "answer 2",
		`<mastery scope="this_turn">
  <status_snapshot>
    status B
  </status_snapshot>
  <engine_ruling>
    ruling three
  </engine_ruling>
</mastery>`, "question 3", "answer 3",
	}, contents(got))
	assert.Equal(t, "user", got[0].Role, "an opening is read, not asked")
	assert.Equal(t, []string{"a1", "a1", "a1", "a2", "a2", "a2", "a3", "a3", "a3"}, turnIDs(got),
		"each opening belongs to the turn that read it")
}

// The opening sits on the turn's first step even when that step is the
// engine's ruling, and the ruling is still not handed back as a call.
func TestLoadAgentHistoryReplaysTheOpeningOfARuledTurn(t *testing.T) {
	rows := storedTurns(1)
	rows[1].AgentSteps = types.AgentSteps{{
		Opening: &types.TurnOpening{Snapshot: "status", Ruling: "graded: correct"},
		ToolCalls: []types.ToolCall{{
			ID:     types.MasteryToolCallIDPrefix + "grade-u1-q-sum",
			Name:   "mastery_grade",
			Result: &types.ToolResult{Success: true, Output: `{"is_correct":true}`},
		}},
	}, {
		Thought: "One more check.",
		ToolCalls: []types.ToolCall{{
			ID:     "call-1",
			Name:   "search_knowledge",
			Result: &types.ToolResult{Success: true, Output: "found"},
		}},
	}}

	got, _, err := LoadAgentHistory(context.Background(), &historyRepo{rows: rows}, "s1", unlimitedBudget, false)
	require.NoError(t, err)

	require.Len(t, got, 5)
	assert.Contains(t, got[0].Content, "status\n")
	assert.Contains(t, got[0].Content, "graded: correct")
	assert.Equal(t, "question 1", got[1].Content)
	assert.Equal(t, "call-1", got[2].ToolCalls[0].ID)
	assert.Equal(t, "tool", got[3].Role)
	assert.Equal(t, "call-1", got[3].ToolCallID)
	assert.Equal(t, "answer 1", got[4].Content)
}

// A turn is priced with its opening, snapshot included. Turns are kept newest
// first, before it is known whether one repeats the snapshot before it, and an
// opening left out of the price would be sent for free.
func TestLoadAgentHistoryPricesTheOpeningWithItsTurn(t *testing.T) {
	const snapshot = "word word word word word word word word word word word word word word word word"
	rows := withOpenings(storedTurnsOfSize(3, 100),
		[]string{"", snapshot, ""}, []string{"", "ruling", ""})
	repo := &historyRepo{rows: rows}
	est, err := agenttoken.NewEstimator()
	require.NoError(t, err)

	all, _, err := LoadAgentHistory(context.Background(), repo, "s1", unlimitedBudget, false)
	require.NoError(t, err)
	require.Len(t, all, 7)
	// all: question 1, answer 1, opening, question 2, answer 2, question 3, answer 3
	costOf := func(msgs ...chat.Message) int { return est.EstimateMessages(msgs) }
	newest := costOf(all[5], all[6])
	second := costOf(all[3], all[4])
	opening := costOf(all[2])
	require.Greater(t, opening, 0)

	// The second turn fits on its own and does not fit with its opening.
	got, _, err := LoadAgentHistory(context.Background(), repo, "s1", newest+second+opening/2, false)
	require.NoError(t, err)
	assert.Equal(t, []string{"question 3"}, questions(got))
}
