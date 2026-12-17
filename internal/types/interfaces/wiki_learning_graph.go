package interfaces

import (
	"context"
	"errors"

	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/types"
)

// ErrWikiLearningGraphBusy is a build of a knowledge base's learning graph
// already running: another is refused rather than let two label the same pages.
var ErrWikiLearningGraphBusy = errors.New("a learning graph is already being built for this knowledge base")

// WikiLearningGraphRepository stores a knowledge base's learning graph: the
// pages it is built from, the relations labelled between them, what the graph
// was last built as, and the relation calls of a build as they are answered.
type WikiLearningGraphRepository interface {
	// ListLearningPages reads the live pages of a knowledge base a learning
	// graph is built from, each with what a build reads of it.
	ListLearningPages(ctx context.Context, kbID string) ([]*types.WikiPage, error)
	// WikiPageStamp is how the live pages of a knowledge base stand — how many,
	// and when one was last written — by which a build tells that the wiki
	// changed under it. What a build writes onto a page's metadata is no write
	// to the wiki.
	WikiPageStamp(ctx context.Context, kbID string) (types.WikiPageStamp, error)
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
	// ListLearningBatches reads the relation calls kept for a knowledge base:
	// those answered and those a build was cut short before.
	ListLearningBatches(ctx context.Context, kbID string) ([]*types.WikiLearningBatch, error)
	// SaveLearningBatch stores a relation call in place of what its row said.
	SaveLearningBatch(ctx context.Context, batch *types.WikiLearningBatch) error
	// DeleteLearningBatches removes the relation calls named by key; none
	// named removes none.
	DeleteLearningBatches(ctx context.Context, kbID string, keys []string) error
	// DeleteByKnowledgeBaseID removes a knowledge base's graph with the base.
	DeleteByKnowledgeBaseID(ctx context.Context, tenantID uint64, kbID string) error
}

// WikiLearningGraphService builds and reads the learning graph of a knowledge
// base's wiki: its pages with what each of them teaches, and the relations
// between them that say which has to be learned first. A knowledge base
// switches its graph off in WikiConfig.LearningGraph; nothing below is built
// for one that has.
//
// A graph is built when the base's files change — a document added to it, or
// one parsed again — once the wiki has settled after that, and by no other
// road: a route designed meanwhile is cut from the graph as it stands.
type WikiLearningGraphService interface {
	// Describe is the graph as its API reads it: the state it is in, how far a
	// running build has got, and its pages and relations once it has them. The
	// state reads "disabled" for a base that switched the graph off.
	Describe(ctx context.Context, kbID string) (*types.WikiLearningGraphResponse, error)
	// Status is how the graph stands, as Describe reads its state, its row and
	// its stats — and none of its pages or relations: what a page that watches
	// a build reads again and again.
	Status(ctx context.Context, kbID string) (*types.WikiLearningGraphStatus, error)
	// Graph is the learning graph as it stands. current is false when it was
	// built from pages that have changed since. Nil, and no error, for a base
	// whose wiki holds no page to learn from, or that switched the graph off.
	Graph(ctx context.Context, kbID string) (graph *mastery.LearningGraph, current bool, err error)
	// RouteGraph is the graph a route is cut from, and how it stands: "" when
	// it is current; types.MasteryLearningGraphStale when the pages changed
	// since it was built; types.MasteryLearningGraphPending while the first
	// build of the graph is running. Nil, and no error, where Graph is.
	RouteGraph(ctx context.Context, kbID string) (graph *mastery.LearningGraph, standing string, err error)
	// Candidates is the pages of the graph a goal may be met by, best first:
	// what the wiki's own search finds on the goal, among the pages that can
	// be learned.
	Candidates(ctx context.Context, kbID, goal string, graph *mastery.LearningGraph,
		limit int) ([]string, error)
	// Handle is the task a build runs on. A build too large for one task hands
	// the rest to the task that follows it; a build asked of a base that
	// switched the graph off since builds nothing.
	Handle(ctx context.Context, t *asynq.Task) error
	// FollowFinalize schedules a build for the wiki a finalize pass just
	// brought to order, read off the pass's payload — when a document was
	// added to the base or parsed again since its graph was last built. A wiki
	// that changed in no such way is asked nothing.
	FollowFinalize(ctx context.Context, payload []byte)
}
