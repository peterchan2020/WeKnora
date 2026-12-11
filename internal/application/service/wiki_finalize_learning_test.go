package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// learningFollowStub is the learning graph a finalize pass asks for.
type learningFollowStub struct {
	interfaces.WikiLearningGraphService
	followed []WikiLearningGraphPayload
}

func (s *learningFollowStub) FollowFinalize(_ context.Context, payload []byte) {
	var followed WikiLearningGraphPayload
	_ = json.Unmarshal(payload, &followed)
	s.followed = append(s.followed, followed)
}

// finalizePass is a finalize run of kb-1, with the wiki configuration, the rows
// its lane holds and the work its ingest lane still holds. rows nil holds the
// one prune row the pass is made with.
func finalizePass(t *testing.T, config *types.WikiConfig, rows []*types.TaskPendingOp, ingestPending int64,
) (*asynq.Task, *learningFollowStub, *wikiIngestService) {
	t.Helper()
	task, row := makeFolderPruneFinalizeTask(t)
	if rows == nil {
		rows = []*types.TaskPendingOp{row}
	}
	learning := &learningFollowStub{}
	svc := &wikiIngestService{
		wikiService: &folderPruneWikiServiceStub{},
		kbService:   &folderPruneKBServiceStub{wikiConfig: config},
		pendingRepo: &folderPrunePendingRepoStub{rows: rows, ingestPending: ingestPending},
		task:        &folderPruneTaskStub{},
		learning:    learning,
	}
	return task, learning, svc
}

// A wiki the finalize pass left in order, with no ingest batch holding work of
// its base, is a learning graph to bring up to date: the pass asks for it, and
// the build follows the pass's payload to the base.
func TestProcessWikiFinalizeAsksForTheLearningGraphOnceIngestDrains(t *testing.T) {
	task, learning, svc := finalizePass(t, nil, nil, 0)

	require.NoError(t, svc.ProcessWikiFinalize(context.Background(), task))
	require.Equal(t, []WikiLearningGraphPayload{{TenantID: 1, KnowledgeBaseID: "kb-1"}}, learning.followed)
}

// While an ingest batch still holds work of the base it may write more pages:
// the graph is not built of a wiki half written. The pass that follows the last
// of its batches asks for the build, and reads all of them at once.
func TestProcessWikiFinalizeWaitsForIngestBeforeTheLearningGraph(t *testing.T) {
	task, learning, svc := finalizePass(t, nil, nil, 1)

	require.NoError(t, svc.ProcessWikiFinalize(context.Background(), task))
	require.Empty(t, learning.followed, "a graph was asked for while an ingest batch held work of the base")
}

// A pass that found nothing to do — one coalesced behind another that drained
// the lane — still leaves the wiki in order, and still asks for the graph: it
// may be the first pass to run after the last of the base's batches.
func TestProcessWikiFinalizeWithNoRowsStillAsksForTheLearningGraph(t *testing.T) {
	task, learning, svc := finalizePass(t, nil, []*types.TaskPendingOp{}, 0)

	require.NoError(t, svc.ProcessWikiFinalize(context.Background(), task))
	require.Equal(t, []WikiLearningGraphPayload{{TenantID: 1, KnowledgeBaseID: "kb-1"}}, learning.followed)
}

// A wiki kept only by hand is left alone by the pass, and so is its graph; so
// is a base that switched the graph off.
func TestProcessWikiFinalizeAsksNoGraphForAManualOnlyWiki(t *testing.T) {
	manual, off := false, false
	for name, config := range map[string]*types.WikiConfig{
		"manual-only": {AutoGenerate: &manual},
		"graph off":   {LearningGraph: &off},
	} {
		task, learning, svc := finalizePass(t, config, nil, 0)
		require.NoError(t, svc.ProcessWikiFinalize(context.Background(), task), name)
		require.Empty(t, learning.followed, "%s: a graph was asked for", name)
	}
}
