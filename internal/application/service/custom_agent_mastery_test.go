package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// A mastery tutor's settings are checked where an agent is saved, so a setting
// no model call could be made with never reaches the store.
func TestSavingAnAgentRefusesMasterySettingsNoCallCouldBeMadeWith(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	settings := &types.MasteryConfig{OutlineModelID: "model-outline", OutlineMaxTokens: 8}
	repo := &captureAgentRepo{}
	svc := &customAgentService{repo: repo}

	_, err := svc.CreateAgent(ctx, &types.CustomAgent{
		Name: "Tutor", Config: types.CustomAgentConfig{Mastery: settings},
	})
	require.ErrorContains(t, err, "outline_max_tokens")
	require.Nil(t, repo.saved, "nothing was stored")

	settings.OutlineMaxTokens = 2048
	created, err := svc.CreateAgent(ctx, &types.CustomAgent{
		Name: "Tutor", Config: types.CustomAgentConfig{Mastery: settings},
	})
	require.NoError(t, err)
	require.Equal(t, settings, created.Config.Mastery, "what was set is stored as it was set")
}

// builtinTutorRepo is the store of the built-in tutor: whatever a tenant saved
// for it, and nothing until they do.
type builtinTutorRepo struct {
	interfaces.CustomAgentRepository
	existing *types.CustomAgent
	saved    *types.CustomAgent
}

func (r *builtinTutorRepo) GetAgentByID(context.Context, string, uint64) (*types.CustomAgent, error) {
	if r.existing == nil {
		return nil, repository.ErrCustomAgentNotFound
	}
	return r.existing, nil
}

func (r *builtinTutorRepo) UpdateAgent(_ context.Context, agent *types.CustomAgent) error {
	r.saved = agent
	return nil
}

func (r *builtinTutorRepo) CreateAgent(_ context.Context, agent *types.CustomAgent) error {
	r.saved = agent
	return nil
}

// The built-in tutor is checked the same way, on the first edit a tenant makes
// of it and on every one after — its config is the only thing they can save.
func TestSavingTheBuiltinTutorChecksItsMasterySettings(t *testing.T) {
	require.NoError(t, types.LoadBuiltinAgentsConfig(filepath.Join("..", "..", "..", "config")))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	beyond := 2.5
	tutor := &types.CustomAgent{ID: "builtin-mastery-tutor", Config: types.CustomAgentConfig{
		Mastery: &types.MasteryConfig{JudgeModelID: "model-ruler", JudgeTemperature: &beyond},
	}}

	for _, repo := range []*builtinTutorRepo{
		{},
		{existing: &types.CustomAgent{ID: tutor.ID, IsBuiltin: true, TenantID: 1}},
	} {
		_, err := (&customAgentService{repo: repo}).UpdateAgent(ctx, tutor, nil)
		require.ErrorContains(t, err, "judge_temperature")
		require.Nil(t, repo.saved, "nothing was stored")
	}

	tutor.Config.Mastery.JudgeTemperature = nil
	repo := &builtinTutorRepo{}
	saved, err := (&customAgentService{repo: repo}).UpdateAgent(ctx, tutor, nil)
	require.NoError(t, err)
	require.Same(t, repo.saved, saved)
	require.True(t, saved.IsBuiltin, "the tutor stays the built-in agent it is")
	require.Equal(t, &types.MasteryConfig{JudgeModelID: "model-ruler"}, saved.Config.Mastery)
}
