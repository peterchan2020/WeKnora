package tools

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// The mastery quiz registers the answer key server-side; everything the
// learner can see — the live event stream, the persisted steps, the tool
// hint — must carry the question without the key.

func TestSanitizeMasteryCallArgsDropsAnswerKey(t *testing.T) {
	args := map[string]any{
		"knowledge_point_id": "kp1",
		"question":           "Which rate applies?",
		"question_type":      "choice",
		"expected_answer":    "12.5%",
		"explanation":        "because 0.125 is the rate",
		"difficulty":         "medium",
		"options": []any{
			map[string]any{"label": "A", "body": "1.25%"},
			map[string]any{"label": "B", "body": "12.5%"},
		},
		"visual": map[string]any{
			"expected_answer": "label 3", "sources": []any{map[string]any{"page": 2}},
		},
		"questions": []any{
			map[string]any{"question": "q2", "expected_answer": "x"},
		},
		// Not a parameter of the tool today — nor one added to it tomorrow.
		"accepted_answers": []any{"one eighth"},
	}
	out := SanitizeMasteryCallArgs(ToolMasteryQuiz, args)

	require.Nil(t, out["expected_answer"])
	require.Nil(t, out["explanation"])
	require.Nil(t, out["visual"])
	require.Nil(t, out["questions"])
	// Anything unlisted is withheld: the allowlist fails closed.
	require.NotContains(t, out, "accepted_answers")
	// Learner-visible fields survive: the card needs them.
	require.Equal(t, "kp1", out["knowledge_point_id"])
	require.Equal(t, "Which rate applies?", out["question"])
	require.Equal(t, "choice", out["question_type"])
	require.Equal(t, "medium", out["difficulty"])
	require.Len(t, out["options"], 2)
	require.Len(t, out, 5)
	// The caller's map is left alone: it is the execution copy.
	require.Equal(t, "12.5%", args["expected_answer"])
}

func TestSanitizeMasteryCallArgsKeepsOtherToolsUntouched(t *testing.T) {
	args := map[string]any{"expected_answer": "keep me", "query": "x"}
	require.Equal(t, args, SanitizeMasteryCallArgs(ToolSearchKnowledge, args))
	require.Equal(t, args, SanitizeMasteryCallArgs(ToolOpenPage, args))
	require.Nil(t, SanitizeMasteryCallArgs(ToolMasteryQuiz, nil))
}

// The engine keeps arguments it could not parse as the provider's raw text.
// Nothing can vouch for what a broken payload contains, so the learner never
// sees it; the model still retries from the tool error it was given.
func TestSanitizeMasteryCallArgsWithholdsUnparsablePayload(t *testing.T) {
	raw := `{"question": "Which rate applies?", "expected_answer": "12.5%`
	out := SanitizeMasteryCallArgs(ToolMasteryQuiz, map[string]any{rawCallArgsKey: raw})

	require.NotContains(t, out, rawCallArgsKey)
	require.Equal(t, true, out["_raw_redacted"])
	require.NotContains(t, fmt.Sprint(out), "12.5%")

	// Another tool's broken payload is the model's to read back unchanged.
	untouched := map[string]any{rawCallArgsKey: raw}
	require.Equal(t, untouched, SanitizeMasteryCallArgs(ToolSearchKnowledge, untouched))
}

// A differently spelled name only earns the model an unknown-tool failure,
// and a failed call's arguments are streamed and stored like any other's.
func TestMasteryQuizPolicyIgnoresCase(t *testing.T) {
	require.True(t, IsMasteryQuizTool("Mastery_Quiz"))
	require.True(t, IsTerminalCardTool("MASTERY_QUIZ"))
	require.False(t, IsMasteryQuizTool("mastery_quizzer"))

	out := SanitizeMasteryCallArgs("Mastery_Quiz", map[string]any{
		"question": "q", "expected_answer": "42",
	})
	require.Equal(t, "q", out["question"])
	require.Nil(t, out["expected_answer"])
}

// One helper for every site that publishes call arguments: the mastery key
// and sandbox write bodies are removed, everything else passes through.
func TestSanitizeToolCallArgsForClient(t *testing.T) {
	quiz := SanitizeToolCallArgsForClient(ToolMasteryQuiz, map[string]any{
		"question": "q", "expected_answer": "42",
	})
	require.Equal(t, "q", quiz["question"])
	require.Nil(t, quiz["expected_answer"])

	write := SanitizeToolCallArgsForClient(ToolWriteSandboxFile, map[string]any{
		"path": "notes.md", "content": "body",
	})
	require.Nil(t, write["content"])

	search := map[string]any{"query": "x"}
	require.Equal(t, search, SanitizeToolCallArgsForClient(ToolSearchKnowledge, search))
}

func TestIsTerminalCardTool(t *testing.T) {
	require.True(t, IsTerminalCardTool(ToolOpenPage))
	require.True(t, IsTerminalCardTool(ToolMasteryQuiz))
	// view_page reads a page back to the model: more work, not a terminal card.
	require.False(t, IsTerminalCardTool(ToolViewPage))
	require.False(t, IsTerminalCardTool(ToolSearchKnowledge))
}

func TestSanitizeAgentStepsForStorageRedactsMasteryAnswerKey(t *testing.T) {
	steps := []types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			Name: ToolMasteryQuiz,
			Args: map[string]any{
				"question":        "Which rate applies?",
				"expected_answer": "12.5%",
				"explanation":     "because 0.125 is the rate",
			},
		}},
	}}
	stored := SanitizeAgentStepsForStorage(steps)[0].ToolCalls[0]
	require.Equal(t, "Which rate applies?", stored.Args["question"])
	require.Nil(t, stored.Args["expected_answer"])
	require.Nil(t, stored.Args["explanation"])

	// A call that never produced a result still loses its key.
	pending := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			Name: ToolMasteryQuiz,
			Args: map[string]any{"expected_answer": "42"},
		}},
	}})[0].ToolCalls[0]
	require.Nil(t, pending.Args["expected_answer"])

	// A payload the engine could not parse is kept as raw text.
	refused := SanitizeAgentStepsForStorage([]types.AgentStep{{
		ToolCalls: []types.ToolCall{{
			Name: ToolMasteryQuiz,
			Args: map[string]any{rawCallArgsKey: `{"question":"q","expected_answer":"42"`},
		}},
	}})[0].ToolCalls[0]
	require.NotContains(t, refused.Args, rawCallArgsKey)
	require.NotContains(t, fmt.Sprint(refused.Args), "42")
}
