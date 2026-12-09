package tools

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Every tool whose call may ask a model hands the mastery service the models
// the tutoring agent holds: the tutor's chat model, and what the agent set
// over it. The service reads them; the tool decides nothing.
func TestMasteryToolsHandTheServiceTheAgentModels(t *testing.T) {
	models := types.MasteryModels{Chat: "model-tutor", Settings: &types.MasteryConfig{
		OutlineModelID: "model-outline", JudgeModelID: "model-ruler",
	}}
	call := func(name, args string) *fakeMasteryService {
		fake := newFakeMasteryService()
		result, err := NewMasteryTool(name, fake, models).Execute(
			masteryTurn("session-1", "turn-1", "because columns overflow", 7), json.RawMessage(args))
		require.NoError(t, err, name)
		require.True(t, result.Success, name)
		return fake
	}
	require.Equal(t, models, call(ToolMasteryGrade, `{"question_id":"q-carry","answer":"because columns overflow"}`).models)
	require.Equal(t, models, call(ToolMasteryAssess, `{"knowledge_point_id":"kp-con"}`).models)

	design := newFakeMasteryService()
	design.design = designedRoute
	_, err := NewMasteryTool(ToolMasteryDesignPath, design, models).Execute(
		routeTurn(routeMaterials), json.RawMessage(`{"goal":"Diagonalise a matrix"}`))
	require.NoError(t, err)
	require.Equal(t, models, design.request.Models)

	// The tools that never ask a model are handed nothing to hand on.
	require.Zero(t, call(ToolMasteryStatus, ``).models)
}
