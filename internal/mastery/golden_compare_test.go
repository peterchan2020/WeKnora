package mastery

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Differential replay compares parsed JSON documents (never bytes), with a
// 1e-9 relative tolerance on floats because Go and CPython may differ by one
// ulp in exp/log.

// replayFixtureStart mirrors the fixed start timestamp used by
// testdata/generate_cases.py.
var (
	replayFixtureStart = 1_700_000_000.0
	replayFixtureDay   = 86400.0
)

// parseFixtureJSON decodes raw JSON into generic documents.
func parseFixtureJSON(t *testing.T, data []byte) any {
	t.Helper()
	var decoded any
	require.NoError(t, json.Unmarshal(data, &decoded))
	return normalizeForCompare(decoded)
}

// toComparableDocument marshals a Go value and decodes it back generically,
// so both sides of a comparison have the same shape.
func toComparableDocument(t *testing.T, value any) any {
	t.Helper()
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, json.Unmarshal(data, &decoded))
	return normalizeForCompare(decoded)
}

// normalizeForCompare blanks fields that are random by design (error-record
// ids are uuid4 on both sides) so the deterministic payload is what matters,
// and leaves out what this build adds on its own: upstream has neither, so a
// comparison reads neither.
func normalizeForCompare(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = normalizeForCompare(item)
		}
		// The question each objective was asked last (LearningProgress.LastQuestion).
		delete(out, "last_question")
		// The way the objective of a next step is taught and checked (NextStep.Method).
		for _, key := range []string{"next", "next_step"} {
			if step, ok := out[key].(map[string]any); ok {
				delete(step, "method")
			}
		}
		if records, ok := out["error_records"].([]any); ok {
			normalized := make([]any, len(records))
			for i, record := range records {
				entry, _ := record.(map[string]any)
				clone := make(map[string]any, len(entry))
				for k, v := range entry {
					clone[k] = v
				}
				clone["id"] = ""
				normalized[i] = clone
			}
			out["error_records"] = normalized
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = normalizeForCompare(item)
		}
		return out
	default:
		return value
	}
}

// withoutMethod is a next step compared on its own, as upstream recorded it:
// without this build's way of teaching and checking the objective.
func withoutMethod(value any) any {
	step, _ := value.(map[string]any)
	if step != nil {
		delete(step, "method")
	}
	return value
}

// requireJSONEqual asserts two documents are equal under the replay
// tolerance, reporting the first differing path.
func requireJSONEqual(t *testing.T, name string, expected, actual any) {
	t.Helper()
	if mismatches := compareValues(name, expected, actual); len(mismatches) > 0 {
		t.Fatalf("differential mismatch:\n%s", strings.Join(mismatches, "\n"))
	}
}

func compareValues(path string, expected, actual any) []string {
	switch typedExpected := expected.(type) {
	case map[string]any:
		typedActual, ok := actual.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: expected object, got %T", path, actual)}
		}
		var problems []string
		for key, expectedValue := range typedExpected {
			actualValue, present := typedActual[key]
			if !present {
				problems = append(problems, fmt.Sprintf("%s.%s: missing in actual", path, key))
				continue
			}
			problems = append(problems, compareValues(path+"."+key, expectedValue, actualValue)...)
		}
		for key := range typedActual {
			if _, present := typedExpected[key]; !present {
				problems = append(problems, fmt.Sprintf("%s.%s: unexpected in actual", path, key))
			}
		}
		return problems
	case []any:
		typedActual, ok := actual.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: expected array, got %T", path, actual)}
		}
		if len(typedExpected) != len(typedActual) {
			return []string{fmt.Sprintf("%s: array length %d != %d",
				path, len(typedExpected), len(typedActual))}
		}
		var problems []string
		for i := range typedExpected {
			problems = append(problems, compareValues(
				fmt.Sprintf("%s[%d]", path, i), typedExpected[i], typedActual[i])...)
		}
		return problems
	case string:
		typedActual, ok := actual.(string)
		if !ok || typedExpected != typedActual {
			return []string{fmt.Sprintf("%s: %q != %v", path, typedExpected, actual)}
		}
		return nil
	case bool:
		typedActual, ok := actual.(bool)
		if !ok || typedExpected != typedActual {
			return []string{fmt.Sprintf("%s: %v != %v", path, typedExpected, actual)}
		}
		return nil
	case nil:
		if actual != nil {
			return []string{fmt.Sprintf("%s: expected null, got %v", path, actual)}
		}
		return nil
	case float64:
		typedActual, ok := actual.(float64)
		if !ok {
			return []string{fmt.Sprintf("%s: expected number %v, got %v", path, typedExpected, actual)}
		}
		if !floatEqual(typedExpected, typedActual) {
			return []string{fmt.Sprintf("%s: %v != %v", path, typedExpected, typedActual)}
		}
		return nil
	default:
		return []string{fmt.Sprintf("%s: unexpected fixture type %T", path, expected)}
	}
}
