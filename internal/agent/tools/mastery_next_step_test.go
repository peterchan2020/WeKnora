package tools

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// The route's next step is read off a ruling's own payload: the action it
// asks for, the objective it names and the gate that objective has to clear.
// Nothing is read from a failed call, from a result that carries no next, or
// from another tool's payload.
func TestNextStepOfReadsWhatARulingReports(t *testing.T) {
	graded := &types.ToolResult{Success: true, Data: MasteryToolData(ToolMasteryGrade, map[string]any{
		ToolMasteryGrade: map[string]any{
			"passed": true,
			"next": map[string]any{
				"action": "practice", "knowledge_point_id": "kp-1", "gate": "quantitative", "reason": "Below the gate.",
			},
		},
	})}
	action, objective, gate := NextStepOf(ToolMasteryGrade, graded)
	require.Equal(t, "practice", action)
	require.Equal(t, "kp-1", objective)
	require.Equal(t, "quantitative", gate)

	// A step that names no objective — a finished route — is still a step.
	complete := &types.ToolResult{Success: true, Data: MasteryToolData(ToolMasteryAssess, map[string]any{
		ToolMasteryAssess: map[string]any{"next": map[string]any{"action": "complete"}},
	})}
	action, objective, gate = NextStepOf(ToolMasteryAssess, complete)
	require.Equal(t, "complete", action)
	require.Empty(t, objective)
	require.Empty(t, gate)

	for name, result := range map[string]*types.ToolResult{
		"failed":     {Success: false, Error: "refused"},
		"no payload": {Success: true, Output: `{"mastery_grade":{"passed":true}}`},
	} {
		action, objective, gate = NextStepOf(ToolMasteryGrade, result)
		require.Empty(t, action, name)
		require.Empty(t, objective, name)
		require.Empty(t, gate, name)
	}
	// Another tool's payload is not this one's.
	action, objective, gate = NextStepOf(ToolMasteryQuiz, graded)
	require.Empty(t, action)
	require.Empty(t, objective)
	action, objective, gate = NextStepOf(ToolMasteryGrade, nil)
	require.Empty(t, action)
	require.Empty(t, objective)

	// A payload as it comes back through a JSON round trip reads the same.
	raw, err := json.Marshal(graded.Data)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	action, objective, gate = NextStepOf(ToolMasteryGrade, &types.ToolResult{Success: true, Data: decoded})
	require.Equal(t, "practice", action)
	require.Equal(t, "kp-1", objective)
	require.Equal(t, "quantitative", gate)
}
