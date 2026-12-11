package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// pageFollowHarness is a wiki page service over a base with the given wiki
// configuration, and the queue its pages changed by hand ask for a build on.
func pageFollowHarness(t *testing.T, config *types.WikiConfig) (*wikiPageService, *fakeLearningEnqueuer) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.WikiPage{}, &types.WikiPageRevision{}))
	seedWikiTestKnowledgeBase(t, db, "kb-1", 7)
	queue := &fakeLearningEnqueuer{}
	svc := NewWikiPageService(repository.NewWikiPageRepository(db), nil, fakeLearningKB{config: config},
		nil, nil, nil, queue).(*wikiPageService)
	return svc, queue
}

// A page created, rewritten or deleted by hand asks for a build of its base's
// learning graph. The pipeline's own writes ask for nothing: a wiki it is
// writing is brought up to date by the finalize pass that follows its last
// batch.
func TestWikiPageChangedByHandAsksForTheLearningGraph(t *testing.T) {
	svc, queue := pageFollowHarness(t, nil)
	// The request says which language the page was saved in, and the build is
	// asked for in it.
	ctx := context.WithValue(context.Background(), types.LanguageContextKey, "en-US")
	byHand := types.WithWikiEditSource(ctx, types.WikiEditSourceUser)
	created, err := svc.CreatePage(ctx, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "concept/tokens",
		Title: "词元", PageType: types.WikiPageTypeConcept, Content: "词元是……",
	})
	require.NoError(t, err)
	require.Empty(t, queue.tasks, "the pipeline's own write asked for a build")

	// Rewritten by hand.
	rewritten := *created
	rewritten.Content = "词元是……（重写）"
	_, err = svc.UpdatePage(byHand, &rewritten)
	require.NoError(t, err)
	require.Len(t, queue.tasks, 1, "a page rewritten by hand asked for no build")
	require.Equal(t, types.TypeWikiLearningGraph, queue.tasks[0].Type())
	var asked WikiLearningGraphPayload
	require.NoError(t, json.Unmarshal(queue.tasks[0].Payload(), &asked))
	require.Equal(t, WikiLearningGraphPayload{TenantID: 7, KnowledgeBaseID: "kb-1", Language: "en-US"}, asked)

	// Saved again with nothing changed.
	_, err = svc.UpdatePage(byHand, &rewritten)
	require.NoError(t, err)
	require.Len(t, queue.tasks, 1, "a page saved unchanged asked for a build")

	// Rewritten by the pipeline.
	rewritten.Content = "词元是……（流水线重写）"
	_, err = svc.UpdatePage(ctx, &rewritten)
	require.NoError(t, err)
	require.Len(t, queue.tasks, 1, "the pipeline's own rewrite asked for a build")

	// Created by hand, removed by the pipeline, and a page removed by hand.
	_, err = svc.CreatePage(byHand, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "concept/vectors",
		Title: "词向量", PageType: types.WikiPageTypeConcept, Content: "词向量是……",
	})
	require.NoError(t, err)
	require.Len(t, queue.tasks, 2, "a page created by hand asked for no build")
	require.NoError(t, svc.DeletePage(ctx, "kb-1", "concept/vectors"))
	require.Len(t, queue.tasks, 2, "the pipeline's own removal asked for a build")
	require.NoError(t, svc.DeletePage(byHand, "kb-1", "concept/tokens"))
	require.Len(t, queue.tasks, 3, "a page deleted by hand asked for no build")
}

// A base that switched its learning graph off is asked for nothing, however its
// pages change.
func TestWikiPageChangedByHandAsksNoGraphForABaseWithoutOne(t *testing.T) {
	off := false
	svc, queue := pageFollowHarness(t, &types.WikiConfig{LearningGraph: &off})
	byHand := types.WithWikiEditSource(context.Background(), types.WikiEditSourceUser)
	created, err := svc.CreatePage(byHand, &types.WikiPage{
		TenantID: 7, KnowledgeBaseID: "kb-1", Slug: "concept/tokens",
		Title: "词元", PageType: types.WikiPageTypeConcept, Content: "词元是……",
	})
	require.NoError(t, err)
	rewritten := *created
	rewritten.Content = "词元是……（重写）"
	_, err = svc.UpdatePage(byHand, &rewritten)
	require.NoError(t, err)
	require.NoError(t, svc.DeletePage(byHand, "kb-1", "concept/tokens"))
	require.Empty(t, queue.tasks)
}
