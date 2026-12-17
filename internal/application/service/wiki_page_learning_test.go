package service

// A wiki page changed — created, rewritten or deleted, by hand or by the
// pipeline — asks for no build of its base's learning graph: the graph is a
// snapshot of the base's files, built when a document is added to the base or
// parsed again, and at no other time.

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// pageEditHarness is a wiki page service over a base with the given wiki
// configuration, and the queue in which a build of a learning graph is asked
// for.
func pageEditHarness(t *testing.T, config *types.WikiConfig) (*wikiPageService, interfaces.TaskPendingOpsRepository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.WikiPage{}, &types.WikiPageRevision{}, &types.TaskPendingOp{}))
	seedWikiTestKnowledgeBase(t, db, "kb-1", 7)
	notes := repository.NewTaskPendingOpsRepository(db)
	svc := NewWikiPageService(repository.NewWikiPageRepository(db), nil, fakeLearningKB{config: config},
		notes, nil, nil).(*wikiPageService)
	return svc, notes
}

// buildsAskedFor is how many notes stand that the learning graph of a base is
// due to be built.
func buildsAskedFor(t *testing.T, notes interfaces.TaskPendingOpsRepository, kbID string) int64 {
	t.Helper()
	due, err := notes.PendingCount(context.Background(), types.TypeWikiLearningGraph, wikiTaskScope, kbID)
	require.NoError(t, err)
	return due
}

func TestWikiPageChangedAsksForNoLearningGraph(t *testing.T) {
	svc, notes := pageEditHarness(t, nil)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	byHand := types.WithWikiEditSource(ctx, types.WikiEditSourceUser)
	created, err := svc.CreatePage(byHand, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "concept/tokens",
		Title: "词元", PageType: types.WikiPageTypeConcept, Content: "词元是……",
	})
	require.NoError(t, err)

	// Rewritten by hand, and saved again with nothing changed.
	rewritten := *created
	rewritten.Content = "词元是……（重写）"
	_, err = svc.UpdatePage(byHand, &rewritten)
	require.NoError(t, err)
	_, err = svc.UpdatePage(byHand, &rewritten)
	require.NoError(t, err)

	// Rewritten by the pipeline, removed by the pipeline; created by hand and
	// removed by hand.
	rewritten.Content = "词元是……（流水线重写）"
	_, err = svc.UpdatePage(ctx, &rewritten)
	require.NoError(t, err)
	require.NoError(t, svc.DeletePage(ctx, "kb-1", "concept/tokens"))
	_, err = svc.CreatePage(byHand, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "concept/vectors",
		Title: "词向量", PageType: types.WikiPageTypeConcept, Content: "词向量是……",
	})
	require.NoError(t, err)
	require.NoError(t, svc.DeletePage(byHand, "kb-1", "concept/vectors"))

	if due := buildsAskedFor(t, notes, "kb-1"); due != 0 {
		t.Fatalf("%d notes stand that a learning graph is due after pages changed, want none", due)
	}
	// The queue counts what was put there: a document added to a base, or
	// parsed again, is a note — one per document, and one base's note does not
	// stand for another's.
	for range 2 {
		markLearningGraphDue(ctx, notes, 7, "kb-1")
	}
	markLearningGraphDue(ctx, notes, 7, "kb-2")
	if due := buildsAskedFor(t, notes, "kb-1"); due != 2 {
		t.Errorf("%d notes stand that the graph of kb-1 is due, want 2", due)
	}
	if due := buildsAskedFor(t, notes, "kb-2"); due != 1 {
		t.Errorf("%d notes stand that the graph of kb-2 is due, want 1", due)
	}
}
