package mastery

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestVerdictGolden replays the upstream verdict model: the documents its
// field rules accept, with the receipt each one renders, then those it
// rejects.
func TestVerdictGolden(t *testing.T) {
	var payload struct {
		goldenHeader
		Cases []struct {
			Input   json.RawMessage `json:"input"`
			Verdict map[string]any  `json:"verdict"`
			Receipt map[string]any  `json:"receipt"`
		} `json:"cases"`
		Rejected []struct {
			Input json.RawMessage `json:"input"`
			Error *string         `json:"error"`
		} `json:"rejected"`
	}
	require.NoError(t, json.Unmarshal(loadGolden(t, "verdict_cases.json"), &payload))
	for i, c := range payload.Cases {
		var verdict Verdict
		require.NoError(t, json.Unmarshal(c.Input, &verdict), "verdict %d", i)
		name := fmt.Sprintf("verdict[%d]", i)
		requireJSONEqual(t, name, normalizeForCompare(c.Verdict),
			toComparableDocument(t, verdict))
		requireJSONEqual(t, name+".receipt", normalizeForCompare(c.Receipt),
			toComparableDocument(t, verdict.Receipt()))
	}
	for i, c := range payload.Rejected {
		var verdict Verdict
		err := json.Unmarshal(c.Input, &verdict)
		if c.Error == nil {
			require.NoError(t, err, "rejected verdict %d", i)
			continue
		}
		require.Error(t, err, "rejected verdict %d: %s", i, c.Input)
	}
}
