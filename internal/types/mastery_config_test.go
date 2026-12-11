package types

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// A mastery tutor's settings pass as stored — absent, empty, or left as
// shipped — and refuse what no model call could be made with, naming the
// setting at fault.
func TestMasteryConfigValidate(t *testing.T) {
	var absent *MasteryConfig
	require.NoError(t, absent.Validate())
	require.NoError(t, (&MasteryConfig{}).Validate())

	zero, edge := 0.0, 2.0
	require.NoError(t, (&MasteryConfig{
		OutlineModelID: "model-outline", JudgeModelID: "model-judge",
		OutlineTemperature: &zero, JudgeTemperature: &edge,
		OutlineMaxTokens: MasteryMinCallTokens, JudgeMaxTokens: MasteryMaxCallTokens,
	}).Validate())

	below, beyond := -0.1, 2.1
	notANumber := math.NaN()
	for _, tc := range []struct {
		name   string
		config *MasteryConfig
	}{
		{"outline_temperature", &MasteryConfig{OutlineTemperature: &beyond}},
		{"judge_temperature", &MasteryConfig{JudgeTemperature: &below}},
		{"image_temperature", &MasteryConfig{ImageTemperature: &notANumber}},
		{"outline_max_tokens", &MasteryConfig{OutlineMaxTokens: MasteryMinCallTokens - 1}},
		{"judge_max_tokens", &MasteryConfig{JudgeMaxTokens: MasteryMaxCallTokens + 1}},
		{"image_max_tokens", &MasteryConfig{ImageMaxTokens: -1}},
	} {
		require.ErrorContains(t, tc.config.Validate(), tc.name)
	}
}

// An agent's mastery settings are part of what makes its config valid.
func TestCustomAgentConfigValidatesTheMasterySettings(t *testing.T) {
	beyond := 3.0
	config := CustomAgentConfig{Mastery: &MasteryConfig{ImageTemperature: &beyond}}
	require.ErrorContains(t, config.Validate(), "image_temperature")
	config.Mastery.ImageTemperature = nil
	require.NoError(t, config.Validate())
}

// The settings travel with the agent's config as it is stored, and an agent
// saved before they existed reads back holding none.
func TestMasteryConfigTravelsWithTheAgentConfig(t *testing.T) {
	steady := 1.5
	encoded, err := json.Marshal(&CustomAgentConfig{
		ModelID: "model-tutor",
		Mastery: &MasteryConfig{OutlineModelID: "model-outline", JudgeTemperature: &steady},
	})
	require.NoError(t, err)
	var stored map[string]any
	require.NoError(t, json.Unmarshal(encoded, &stored))
	require.Equal(t, map[string]any{
		"outline_model_id": "model-outline", "judge_temperature": steady,
	}, stored["mastery"], "what is unset is not stored")

	var read CustomAgentConfig
	require.NoError(t, json.Unmarshal(encoded, &read))
	require.Equal(t, &MasteryConfig{OutlineModelID: "model-outline", JudgeTemperature: &steady}, read.Mastery)

	before, err := json.Marshal(&CustomAgentConfig{ModelID: "model-tutor"})
	require.NoError(t, err)
	require.NotContains(t, string(before), `"mastery"`, "an agent that set nothing stores no section")
	var asShipped CustomAgentConfig
	require.NoError(t, json.Unmarshal(before, &asShipped))
	require.Nil(t, asShipped.Mastery)
}

// A side call follows the model tutoring the turn unless the agent chose one
// of its own; one blank as stored is no choice.
func TestMasteryModelsFollowTheTutorUnlessTheAgentChose(t *testing.T) {
	tutor := MasteryModels{Chat: "model-tutor"}
	require.Equal(t, "model-tutor", tutor.Outline())
	require.Equal(t, "model-tutor", tutor.Judge())

	chosen := MasteryModels{Chat: "model-tutor", Settings: &MasteryConfig{
		OutlineModelID: " model-outline ", JudgeModelID: " ",
	}}
	require.Equal(t, "model-outline", chosen.Outline())
	require.Equal(t, "model-tutor", chosen.Judge())

	// A call made from no conversation has no tutor to follow.
	require.Equal(t, "", MasteryModels{}.Outline())
	require.Equal(t, "", MasteryModels{}.Judge())
}

// A side call is made as shipped unless the agent set how: a temperature it
// set stands even at zero, a ceiling only when it names one, and each call
// reads its own settings.
func TestMasteryCallAsTheAgentSetIt(t *testing.T) {
	frozen := 0.0
	shipped := MasteryCall{Temperature: 0.3, MaxTokens: 8192}
	require.Equal(t, shipped, MasteryModels{}.OutlineCall(shipped))
	require.Equal(t, shipped, MasteryModels{Settings: &MasteryConfig{}}.JudgeCall(shipped))

	settings := &MasteryConfig{
		OutlineTemperature: &frozen, OutlineMaxTokens: 2048,
		JudgeTemperature: &frozen,
		ImageMaxTokens:   1024,
	}
	models := MasteryModels{Settings: settings}
	require.Equal(t, MasteryCall{Temperature: 0, MaxTokens: 2048}, models.OutlineCall(shipped))
	require.Equal(t, MasteryCall{Temperature: 0, MaxTokens: 8192}, models.JudgeCall(shipped))
	require.Equal(t, MasteryCall{Temperature: 0.3, MaxTokens: 1024}, models.ImageCall(shipped))
}
