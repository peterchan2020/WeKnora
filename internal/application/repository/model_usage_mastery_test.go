package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// A mastery tutor's own models for its side calls are uses of those models: one
// so chosen cannot be deleted while the tutor names it. A tutor that set
// nothing binds no model beyond its chat model, as its side calls follow it.
func TestMasteryModelsUsageBlocksDeletionUntilUnbound(t *testing.T) {
	ctx := context.Background()
	db := setupModelUsageTestDB(t)
	repo := NewCustomAgentRepository(db)
	newTutor := func(name string, tenantID uint64, mastery *types.MasteryConfig) *types.CustomAgent {
		tutor := &types.CustomAgent{
			ID: uuid.New().String(), Name: name, TenantID: tenantID,
			Config: types.CustomAgentConfig{ModelID: "model-tutor", Mastery: mastery},
		}
		require.NoError(t, repo.CreateAgent(ctx, tutor))
		return tutor
	}

	tutor := newTutor("Tutor", 1, &types.MasteryConfig{OutlineModelID: "model-outline", JudgeModelID: "model-tutor"})
	asShipped := newTutor("As shipped", 1, &types.MasteryConfig{})

	count, err := repo.CountByModelID(ctx, 1, "model-outline")
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	usages, err := repo.ListModelUsages(ctx, 1, "model-outline")
	require.NoError(t, err)
	require.Len(t, usages, 1)
	require.Equal(t, []types.ModelUsageBinding{types.ModelUsageBindingMasteryOutlineModel}, usages[0].Bindings)

	// The chat model and the judge are one model: both of its roles are named,
	// and a tutor following its chat model for everything names only that.
	usages, err = repo.ListModelUsages(ctx, 1, "model-tutor")
	require.NoError(t, err)
	require.Equal(t, []types.ModelUsageResource{
		{ID: asShipped.ID, Name: "As shipped",
			Bindings: []types.ModelUsageBinding{types.ModelUsageBindingChatModel}},
		{ID: tutor.ID, Name: "Tutor", Bindings: []types.ModelUsageBinding{
			types.ModelUsageBindingChatModel, types.ModelUsageBindingMasteryJudgeModel,
		}},
	}, usages)
	count, err = repo.CountByModelID(ctx, 1, "model-tutor")
	require.NoError(t, err)
	require.Equal(t, int64(2), count)

	// Another tenant's tutor is not this tenant's use.
	newTutor("Elsewhere", 2, &types.MasteryConfig{JudgeModelID: "model-ruler"})
	count, err = repo.CountByModelID(ctx, 1, "model-ruler")
	require.NoError(t, err)
	require.Zero(t, count)
	count, err = repo.CountByModelID(ctx, 2, "model-ruler")
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	// Unbinding releases the model.
	tutor.Config.Mastery.OutlineModelID = ""
	require.NoError(t, repo.UpdateAgent(ctx, tutor))
	count, err = repo.CountByModelID(ctx, 1, "model-outline")
	require.NoError(t, err)
	require.Zero(t, count)
}
