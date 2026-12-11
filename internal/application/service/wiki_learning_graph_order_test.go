package service

// Where a page stands in the material when nothing can be read of its chunks.
// The reported base: its document had been split again after its wiki was
// built, every page's chunk references were gone, and a route cut from the
// graph came out in alphabetical order of the slugs.

import (
	"context"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// slugsByOrder is the pages of orders, least first.
func slugsByOrder(orders map[string]int) []string {
	type placed struct {
		slug  string
		order int
	}
	list := []placed{}
	for slug, order := range orders {
		list = append(list, placed{slug, order})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].order != list[j].order {
			return list[i].order < list[j].order
		}
		return list[i].slug < list[j].slug
	})
	slugs := make([]string, len(list))
	for index, item := range list {
		slugs[index] = item.slug
	}
	return slugs
}

func pageOrdersOf(t *testing.T, service *wikiLearningGraphService, repo *fakeLearningRepo) map[string]int {
	t.Helper()
	rows, err := repo.ListLearningPages(context.Background(), "kb-1")
	require.NoError(t, err)
	orders, err := service.pageOrders(context.Background(), "kb-1", rows)
	require.NoError(t, err)
	return orders
}

// A page none of whose chunks can be read stands where the summary of its
// document first names it; one the summary does not name stands at the end of
// its document's range, and one whose document the base no longer lists after
// every page of the documents it does.
func TestPageOrdersFollowTheSummaryWhenTheChunksAreGone(t *testing.T) {
	repo := newFakeLearningRepo([]learningPageFixture{
		{"concept/zlib", "Zlib", types.WikiPageTypeConcept, []string{"gone-1"}, "……"},
		{"concept/perl", "Perl", types.WikiPageTypeConcept, []string{"gone-2"}, "……"},
		{"concept/autoconf", "Autoconf", types.WikiPageTypeConcept, []string{"gone-3"}, "……"},
		{"concept/openssl", "OpenSSL", types.WikiPageTypeConcept, []string{"gone-4"}, "……"},
		{"concept/elsewhere", "Elsewhere", types.WikiPageTypeConcept, nil, "……"},
		{"summary/doc-1", "讲义", types.WikiPageTypeSummary, nil,
			"先讲 [[concept/perl|Perl]]，再讲 [[concept/autoconf]]，最后 [[concept/openssl#用法|用法]]；[[concept/perl|Perl]] 再次出现。"},
	})
	repo.pages["concept/elsewhere"].SourceRefs = []string{"doc-gone|旧讲义.pdf"}
	service := &wikiLearningGraphService{graphs: repo, knowledge: fakeLearningKnowledge{}}

	orders := pageOrdersOf(t, service, repo)

	// The summary's order, not the slugs'.
	require.Equal(t, []string{
		"concept/perl", "concept/autoconf", "concept/openssl",
		// Named by no summary: they close the document's range, rows in order.
		"concept/zlib", "summary/doc-1",
		// A document the base no longer lists: after every page of those it does.
		"concept/elsewhere",
	}, slugsByOrder(orders))
	require.Equal(t, wikiLearningChunkSpan/2, orders["concept/perl"])
	require.Less(t, orders["summary/doc-1"], wikiLearningChunkSpan)
	require.Greater(t, orders["concept/elsewhere"], wikiLearningChunkSpan)
	require.Less(t, orders["concept/elsewhere"], 2*wikiLearningChunkSpan)
}

// What can be read of a chunk is read first: a page whose chunks the base
// still holds stands where its earliest chunk does, whatever a summary says.
func TestPageOrdersReadTheChunksFirst(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	repo.pages["summary/doc-1"] = &types.WikiPage{
		Slug: "summary/doc-1", Title: "讲义", PageType: types.WikiPageTypeSummary,
		Status: types.WikiPageStatusPublished, Content: "[[concept/rag]]，[[concept/tokens]]，[[concept/vectors]]",
		SourceRefs: []string{"doc-1|讲义.pdf"}, PageMetadata: types.JSON(`{}`),
	}
	service := &wikiLearningGraphService{graphs: repo, knowledge: fakeLearningKnowledge{}}

	orders := pageOrdersOf(t, service, repo)

	require.Equal(t, []string{
		"entity/transformer", "concept/tokens", "concept/vectors", "concept/rag",
		// Their chunks are gone: behind what was read, in the order of the rows.
		"entity/acme", "summary/doc-1",
	}, slugsByOrder(orders))
}

// A base whose chunks cannot be read at all and has no summary is still a
// graph, its pages in the order of its rows.
func TestLearningGraphKeepsTheRowsOrderWhenNothingCanBeRead(t *testing.T) {
	repo := newFakeLearningRepo(learningWiki())
	repo.positions = nil
	service := &wikiLearningGraphService{graphs: repo, knowledge: fakeLearningKnowledge{}}

	state, err := service.load(context.Background(), "kb-1")
	require.NoError(t, err)

	learned := state.graph.Teachable()
	require.Len(t, learned, 3)
	for index := 1; index < len(learned); index++ {
		require.Less(t, learned[index-1].Order, learned[index].Order, "pages stand in the order of their rows")
	}
}
