package mastery

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPolicyGolden replays gate, next-step, map summary, and per-objective
// report decisions over the progress states the upstream engine generated.
func TestPolicyGolden(t *testing.T) {
	var payload struct {
		goldenHeader
		Cases []struct {
			Name             string          `json:"name"`
			Progress         json.RawMessage `json:"progress"`
			NextStep         any             `json:"next_step"`
			MapSummary       any             `json:"map_summary"`
			ObjectiveReports map[string]any  `json:"objective_reports"`
			Now              float64         `json:"now"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(loadGolden(t, "policy_cases.json"), &payload))

	for _, c := range payload.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var progress LearningProgress
			require.NoError(t, json.Unmarshal(c.Progress, &progress))
			progress.EnsureMaps()
			now := c.Now

			step := NextObjective(&progress, now, "")
			// Compared on its own, the step is not under a next key the
			// comparison reads this build's additions off.
			requireJSONEqual(t, "next_step", c.NextStep, withoutMethod(toComparableDocument(t, step.ToDict())))

			summary := MapSummary(&progress, now)
			requireJSONEqual(t, "map_summary", c.MapSummary, toComparableDocument(t, summary))

			if c.ObjectiveReports != nil {
				for _, kpID := range []string{"kp_mem", "kp_con", "kp_proc", "kp_des"} {
					expected, has := c.ObjectiveReports[kpID]
					report := ObjectiveReport(&progress, kpID, now)
					if !has {
						require.Nil(t, report, "unexpected report for %s", kpID)
						continue
					}
					requireJSONEqual(t, "report_"+kpID, expected, toComparableDocument(t, report))
				}
			}
		})
	}
}
