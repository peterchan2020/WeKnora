package interfaces

import (
	"context"
	"errors"
	"time"

	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// ErrWikiLearningGraphBusy is a build of a knowledge base's learning graph
// already running: another is refused rather than let two label the same pages.
var ErrWikiLearningGraphBusy = errors.New("a learning graph is already being built for this knowledge base")

// ErrWikiLearningGraphPending is a graph not up to date with the pages when
// the caller stopped waiting for it. The build goes on in the background; what
// was built before, if anything, is the graph returned beside the error.
var ErrWikiLearningGraphPending = errors.New("the learning graph is not up to date with the pages")

// ErrWikiLearningGraphEmpty is a knowledge base whose wiki holds no page
// something could be learned from.
var ErrWikiLearningGraphEmpty = errors.New("the wiki holds no page to learn")

// ErrWikiLearningGraphOff is a knowledge base whose learning graph is switched
// off in its Wiki configuration: nothing is built of its pages, and no route
// is cut from one.
var ErrWikiLearningGraphOff = errors.New("the learning graph is off for this knowledge base")

// WikiLearningGraphRepository stores a knowledge base's learning graph: the
// pages it is built from, the relations labelled between them, and what the
// graph was last built as.
type WikiLearningGraphRepository interface {
	// ListLearningPages reads the live pages of a knowledge base a learning
	// graph is built from, each with what a build reads of it.
	ListLearningPages(ctx context.Context, kbID string) ([]*types.WikiPage, error)
	// UpdatePageMetadata writes a page's metadata and nothing else on it: no
	// version, no links, no time stamp a listing sorts by.
	UpdatePageMetadata(ctx context.Context, kbID, slug string, metadata types.JSON) error
	// ListChunkPositions is where chunks stand in their documents, by chunk
	// id. Chunks that are gone are not read.
	ListChunkPositions(ctx context.Context, ids []string) (map[string]types.ChunkPosition, error)
	// ReplaceRelations stores the relations of a knowledge base in place of
	// the ones a model wrote before, in one transaction; a person's are kept.
	ReplaceRelations(ctx context.Context, tenantID uint64, kbID string,
		relations []*types.WikiPageRelation) error
	// ListRelations reads the relations held on a knowledge base's pages.
	ListRelations(ctx context.Context, kbID string) ([]*types.WikiPageRelation, error)
	// GetGraph is what a knowledge base's learning graph was last built as:
	// nil, and no error, when it never was.
	GetGraph(ctx context.Context, kbID string) (*types.WikiLearningGraph, error)
	// SaveGraph stores what a knowledge base's learning graph was built as, in
	// place of what the row said.
	SaveGraph(ctx context.Context, graph *types.WikiLearningGraph) error
	// DeleteByKnowledgeBaseID removes a knowledge base's graph with the base.
	DeleteByKnowledgeBaseID(ctx context.Context, tenantID uint64, kbID string) error
}

// WikiLearningGraphService builds and reads the learning graph of a knowledge
// base's wiki: its pages with what each of them teaches, and the relations
// between them that say which has to be learned first. A knowledge base
// switches its graph off in WikiConfig.LearningGraph; nothing below is built
// for one that has.
type WikiLearningGraphService interface {
	// Describe is the graph as its API reads it: the state it is in, and its
	// pages and relations once it has them. The state reads "disabled" for a
	// base that switched the graph off.
	Describe(ctx context.Context, kbID string) (*types.WikiLearningGraphResponse, error)
	// Graph is the learning graph a route is cut from. current is false when
	// the graph was built from pages that have changed since. Nil, and no
	// error, for a base whose wiki holds no page to learn from, or that
	// switched the graph off.
	Graph(ctx context.Context, kbID string) (graph *mastery.LearningGraph, current bool, err error)
	// Ensure brings the graph up to date with the pages for a route about to
	// be cut from it, and returns the graph to cut the route from. A graph
	// built before is returned as it was built — a route is not held up by
	// pages changed since — with ErrWikiLearningGraphPending, and is brought
	// up to date in the background. A graph never built is built here and now
	// while wait allows; once it does not, the build goes on in the background
	// and the graph is nil with the same error. model is the chat model the
	// build asks of. A graph that is current is returned without a call;
	// ErrWikiLearningGraphOff says the base switched the graph off.
	Ensure(ctx context.Context, kbID string, model chat.Chat, wait time.Duration) (*mastery.LearningGraph, error)
	// Rebuild schedules a build of the graph in the background, and refuses
	// with ErrWikiLearningGraphOff when the base switched the graph off.
	Rebuild(ctx context.Context, kbID string) error
	// Candidates is the pages of the graph a goal may be met by, best first:
	// what the wiki's own search finds on the goal, among the pages that can
	// be learned.
	Candidates(ctx context.Context, kbID, goal string, graph *mastery.LearningGraph,
		limit int) ([]string, error)
	// Handle is the task a scheduled build runs on. A build asked of a base
	// that switched the graph off since builds nothing.
	Handle(ctx context.Context, t *asynq.Task) error
	// FollowFinalize schedules a build for the wiki a finalize pass just
	// brought to order, read off the pass's payload: a wiki that stopped
	// changing is a graph to bring up to date, and one whose graph is already
	// current is asked nothing.
	FollowFinalize(ctx context.Context, payload []byte)
}
