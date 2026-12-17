package service

// The learning graph of a knowledge base's wiki. It is built once per change
// to the base's files — a document added to it, or one parsed again — and
// read, without a model, by every route cut from it. What each page teaches is
// read onto the page itself, the relations between pages are labelled beside
// them, and each relation call is kept as it is answered, so that a build too
// large for one task goes on from where the task before it stopped. A build
// whose wiki is written to while it runs is set aside — what it answered for
// the pages that did not change is kept — and taken up again once the wiki
// stands still.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	// wikiLearningPurpose names the model calls a build makes, where model
	// usage is recorded.
	wikiLearningPurpose = "wiki_learning_graph"
	// wikiLearningTemperature keeps what a page is read as the same read twice.
	wikiLearningTemperature = 0.2
	// wikiLearningAnnotationTokens and wikiLearningRelationTokens are what one
	// reply of each kind of call is allowed when a model declares no maximum
	// of its own, and when a provider refuses the wider budget.
	wikiLearningAnnotationTokens = 4096
	wikiLearningRelationTokens   = 8192
	// wikiLearningWideTokens is what a reply is allowed when its model declares
	// no maximum: a reasoning model spends part of its budget before its
	// answer, and a cap below what the reasoning needs returns no answer at
	// all. A model's own declared maximum is what it is allowed otherwise.
	wikiLearningWideTokens = 65536
	// wikiLearningContentRunes is how much of a page an annotation is shown.
	wikiLearningContentRunes = 6000
	// wikiLearningTriageSize is how many pages the call that sorts the pages
	// worth learning from the rest is shown.
	wikiLearningTriageSize = 60
	// wikiLearningBatchSize is how many pages one relation call is shown, and
	// wikiLearningNeighbours how many pages beside a page in the material a
	// relation is asked about.
	wikiLearningBatchSize  = 16
	wikiLearningNeighbours = 2
	// wikiLearningLockTTL is how long a build holds its knowledge base, and
	// wikiLearningLockRenew how often it says it still does.
	wikiLearningLockTTL   = 30 * time.Minute
	wikiLearningLockRenew = 5 * time.Minute
	// wikiLearningBuildStale is how long after a build last said it was
	// running it is taken for lost.
	wikiLearningBuildStale = 30 * time.Minute
	// wikiLearningProgressEvery is how often a build that is running says how
	// far it has got.
	wikiLearningProgressEvery = 15 * time.Second
	// wikiLearningRunBudget is how long one task of a build works before it
	// hands the rest to the task that follows it. A build is bounded by its
	// task's deadline, and a large base's calls do not fit in one: each task
	// keeps what it answered, and the next goes on from there.
	wikiLearningRunBudget = 40 * time.Minute
	// wikiLearningRecheckDelay is how long the build left waiting by one that
	// found another running looks again.
	wikiLearningRecheckDelay = 2 * time.Minute
	// wikiLearningQuiet is how long a wiki must have stood still before a build
	// set aside — the wiki changed under it — or left waiting is taken up
	// again: pages are not read while they are being written.
	wikiLearningQuiet = 2 * time.Minute
	// wikiLearningTaskTimeout bounds a scheduled build's task.
	wikiLearningTaskTimeout = 60 * time.Minute
	// wikiLearningChunkSpan packs a chunk's place in its document and its
	// document's place in the base into one number a page is ordered by.
	wikiLearningChunkSpan = 1_000_000
	// wikiPageLearningKey is where a page keeps what it teaches.
	wikiPageLearningKey = "learning"
	// wikiLearningDueOp and wikiLearningDueKey name the note that a document
	// was added to a base, or parsed again, since its graph was last built: a
	// row of the pending-ops queue under the build's own task type, read by
	// the finalize pass that follows the document's batch, and removed by the
	// build it asks for.
	wikiLearningDueOp  = "sources"
	wikiLearningDueKey = "sources-changed"
)

// errWikiLearningGraphUnanswered is a build the model did not answer: more of
// its calls failed than came back.
var errWikiLearningGraphUnanswered = errors.New("the model did not answer the learning graph")

// errWikiLearningGraphMore is a task's share of a build that is at its end
// with work left: what it answered is kept, and the rest is the next task's.
var errWikiLearningGraphMore = errors.New("the build goes on in its next task")

// errWikiLearningGraphMoved is a build that found the wiki changed under it:
// the pages it was reading are no longer the wiki's. What it answered is kept
// — a call stands for as long as what it was shown has not changed — and the
// build is taken up again once the wiki stands still.
var errWikiLearningGraphMoved = errors.New("the wiki changed under the build")

// WikiLearningGraphPayload is what a scheduled build is told.
type WikiLearningGraphPayload struct {
	TenantID        uint64 `json:"tenant_id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	Language        string `json:"language"`
	// Waiting is set on the task that takes up a build set aside because the
	// wiki changed under it — and on each task it leaves waiting after it. Such
	// a task waits for the wiki to stand still before it builds.
	Waiting bool `json:"waiting,omitempty"`
}

type wikiLearningGraphService struct {
	graphs    interfaces.WikiLearningGraphRepository
	pages     interfaces.WikiPageService
	kb        interfaces.KnowledgeBaseService
	knowledge interfaces.KnowledgeService
	models    interfaces.ModelService
	tasks     interfaces.TaskEnqueuer
	// pending holds the note that a base's files changed since its graph was
	// built; nil where no queue of pending ops is kept.
	pending interfaces.TaskPendingOpsRepository
	// redisClient is nil in Lite mode (no Redis), where the builds of one
	// process are kept apart in liteLocks instead.
	redisClient *redis.Client
	liteLocks   sync.Map
	// budgets is what each model's replies were last allowed, by model id.
	budgets sync.Map
	// progressEvery is how often a running build says how far it has got.
	progressEvery time.Duration
	now           func() time.Time
	newID         func() string
}

// NewWikiLearningGraphService keeps a knowledge base's pages, its documents,
// the models a build asks of, the queue a scheduled build runs on and the note
// that says a build is due together.
func NewWikiLearningGraphService(graphs interfaces.WikiLearningGraphRepository,
	pages interfaces.WikiPageService, kb interfaces.KnowledgeBaseService,
	knowledge interfaces.KnowledgeService, models interfaces.ModelService,
	tasks interfaces.TaskEnqueuer, pending interfaces.TaskPendingOpsRepository, redisClient *redis.Client,
) interfaces.WikiLearningGraphService {
	return &wikiLearningGraphService{
		graphs: graphs, pages: pages, kb: kb, knowledge: knowledge,
		models: models, tasks: tasks, pending: pending, redisClient: redisClient,
		progressEvery: wikiLearningProgressEvery,
		now:           time.Now, newID: uuid.NewString,
	}
}

// learningState is a knowledge base's graph as it stands: the pages it was
// read from, what each teaches, the relations held on them, and the row that
// says when the graph was last built.
type learningState struct {
	graph *mastery.LearningGraph
	// rows are the pages the graph was read from.
	rows []*types.WikiPage
	row  *types.WikiLearningGraph
}

// current reports whether the graph was built from the pages as they stand,
// with every call of that build answered.
func (state *learningState) current() bool {
	return state.row != nil && state.row.Status == types.WikiLearningGraphReady &&
		state.row.Fingerprint == state.graph.Fingerprint && missedCalls(state.row) == 0
}

// building reports whether a build is in flight, as far as the row says and
// recently enough to be believed.
func (state *learningState) building(now time.Time) bool {
	return state.row != nil && state.row.Status == types.WikiLearningGraphBuilding &&
		now.Sub(state.row.UpdatedAt) < wikiLearningBuildStale
}

// stateName is the graph's state as its API names it.
func (state *learningState) stateName(now time.Time) string {
	learnable := len(state.graph.Teachable()) > 0
	if state.row == nil {
		if learnable {
			return "stale"
		}
		return "none"
	}
	switch state.row.Status {
	case types.WikiLearningGraphBuilding:
		if state.building(now) {
			return "building"
		}
	case types.WikiLearningGraphReady:
		if state.current() {
			return "ready"
		}
	case types.WikiLearningGraphFailed:
		return "failed"
	}
	if learnable {
		return "stale"
	}
	return "none"
}

// missedCalls is how many calls the build a row records left unanswered.
func missedCalls(row *types.WikiLearningGraph) int {
	if stats := storedStats(row); stats != nil {
		return stats.Missed
	}
	return 0
}

// storedStats is what the row of a graph says its last build read and wrote,
// when it says anything.
func storedStats(row *types.WikiLearningGraph) *types.WikiLearningGraphStats {
	if row == nil {
		return nil
	}
	stats, err := row.Stats.Map()
	if err != nil || len(stats) == 0 {
		return nil
	}
	encoded, err := json.Marshal(stats)
	if err != nil {
		return nil
	}
	var shown types.WikiLearningGraphStats
	if json.Unmarshal(encoded, &shown) != nil {
		return nil
	}
	return &shown
}

// ── reading the graph ────────────────────────────────────────────────────────

// load reads a knowledge base's graph as it stands: every live page with what
// it teaches, the relations held on the pages, and the row of its last build.
func (s *wikiLearningGraphService) load(ctx context.Context, kbID string) (*learningState, error) {
	rows, err := s.graphs.ListLearningPages(ctx, kbID)
	if err != nil {
		return nil, err
	}
	relations, err := s.graphs.ListRelations(ctx, kbID)
	if err != nil {
		return nil, err
	}
	row, err := s.graphs.GetGraph(ctx, kbID)
	if err != nil {
		return nil, err
	}
	// Where a page stands in the material is read off its chunks; a base
	// whose chunks cannot be read is still a graph, ordered by its pages.
	orders, err := s.pageOrders(ctx, kbID, rows)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the place of the wiki pages of knowledge base %s in the material "+
			"could not be read: %v", kbID, err)
		orders = nil
	}
	pages := make([]*mastery.LearningPage, 0, len(rows))
	for index, page := range rows {
		order, placed := orders[page.Slug]
		if !placed {
			// Nothing was read of where any page stands: the rows are the order.
			order = -1
		}
		pages = append(pages, learningPageOf(page, order, index))
	}
	held := make([]mastery.LearningRelation, 0, len(relations))
	for _, relation := range relations {
		held = append(held, mastery.LearningRelation{
			Source: relation.SourceSlug, Target: relation.TargetSlug, Relation: relation.Relation,
			Weight: relation.Weight, Rationale: relation.Rationale,
		})
	}
	return &learningState{
		graph: &mastery.LearningGraph{
			Pages: pages, Relations: held, Fingerprint: mastery.LearningFingerprint(pages),
		},
		rows: rows, row: row,
	}, nil
}

// pageOrders is where each page first appears in the material. It is read
// first off the page's chunks: the place of its earliest chunk in its
// document, documents taken in the order they were added. A page none of
// whose chunks can be read — its document was split again after the wiki was
// built — stands where the summary page of its document first names it, for a
// summary follows its document; one its summary does not name stands at the
// end of its document's range; and one whose document is not known stands
// after every other, by title.
func (s *wikiLearningGraphService) pageOrders(ctx context.Context, kbID string, rows []*types.WikiPage,
) (map[string]int, error) {
	ids := []string{}
	for _, row := range rows {
		ids = append(ids, row.ChunkRefs...)
	}
	positions, err := s.graphs.ListChunkPositions(ctx, ids)
	if err != nil {
		return nil, err
	}
	var documents []*types.Knowledge
	if s.knowledge != nil {
		if documents, err = s.knowledge.ListKnowledgeByKnowledgeBaseID(ctx, kbID); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(documents, func(i, j int) bool {
		if documents[i] == nil || documents[j] == nil {
			return false
		}
		if !documents[i].CreatedAt.Equal(documents[j].CreatedAt) {
			return documents[i].CreatedAt.Before(documents[j].CreatedAt)
		}
		return documents[i].ID < documents[j].ID
	})
	ordinal := make(map[string]int, len(documents))
	for index, document := range documents {
		if document != nil {
			ordinal[document.ID] = index
		}
	}
	// Where a document's range starts: a listed one where it was added, and
	// one the base no longer lists — its pages remain — after them all.
	base := func(document string) int {
		if document == "" {
			return len(documents)
		}
		if at, listed := ordinal[document]; listed {
			return at
		}
		for known, at := range ordinal {
			if strings.EqualFold(known, document) {
				return at
			}
		}
		return len(documents)
	}
	mentions := summaryMentions(rows, base)
	// A page with nothing read of its place and no document to stand in
	// stands after the material.
	after := (len(documents) + 1) * wikiLearningChunkSpan
	orders := make(map[string]int, len(rows))
	unnamed := map[string]int{}
	for _, row := range rows {
		first := -1
		for _, id := range row.ChunkRefs {
			position, ok := positions[id]
			if !ok {
				continue
			}
			place := ordinal[position.KnowledgeID]*wikiLearningChunkSpan + max(position.ChunkIndex, 0)
			if first < 0 || place < first {
				first = place
			}
		}
		document := pageDocument(row)
		if mention, named := mentions[row.Slug]; first < 0 && named {
			first = base(document)*wikiLearningChunkSpan + wikiLearningChunkSpan/2 + mention
		} else if first < 0 && document != "" {
			unnamed[document]++
		}
		if first < 0 {
			orders[row.Slug] = -1
			continue
		}
		orders[row.Slug] = first
	}
	// What its summary leaves out closes its document's range, in the order
	// of the rows.
	for index, row := range rows {
		if orders[row.Slug] >= 0 {
			continue
		}
		document := pageDocument(row)
		if count := unnamed[document]; count > 0 {
			unnamed[document] = count - 1
			orders[row.Slug] = base(document)*wikiLearningChunkSpan + wikiLearningChunkSpan - count
		} else {
			orders[row.Slug] = after + index
		}
	}
	return orders, nil
}

// summaryMentions is where each page a summary page names is first named:
// summaries in the order of their documents, and the links of one in the
// order they stand in it. A summary lists what its document covers as the
// document comes to it.
func summaryMentions(rows []*types.WikiPage, base func(document string) int) map[string]int {
	summaries := []*types.WikiPage{}
	for _, row := range rows {
		if row != nil && row.PageType == types.WikiPageTypeSummary {
			summaries = append(summaries, row)
		}
	}
	sort.SliceStable(summaries, func(i, j int) bool {
		a, b := base(summaryDocument(summaries[i])), base(summaryDocument(summaries[j]))
		if a != b {
			return a < b
		}
		return summaries[i].Slug < summaries[j].Slug
	})
	mentions := map[string]int{}
	for _, summary := range summaries {
		for _, link := range wikiLinkRE.FindAllStringSubmatch(summary.Content, -1) {
			slug, _, _ := strings.Cut(link[1], "#")
			if slug = strings.TrimSpace(slug); slug == "" {
				continue
			}
			if _, named := mentions[slug]; !named {
				mentions[slug] = len(mentions)
			}
		}
	}
	return mentions
}

// summaryDocument is the document a summary page summarizes: the one its slug
// was made from.
func summaryDocument(summary *types.WikiPage) string {
	return strings.TrimPrefix(summary.Slug, types.WikiPageTypeSummary+"/")
}

// pageDocument is the document a page was built from — the first its source
// references name — "" for none.
func pageDocument(row *types.WikiPage) string {
	for _, ref := range row.SourceRefs {
		id, _, _ := strings.Cut(ref, "|")
		if id = strings.TrimSpace(id); id != "" {
			return id
		}
	}
	return ""
}

// teachableByDefault says whether a page of a type is something to learn
// before anything has been read of it: a concept, and a synthesis or a
// comparison, are; an entity may be, once a model has said so; a summary or
// the index is the wiki's own.
func teachableByDefault(pageType string) bool {
	switch pageType {
	case types.WikiPageTypeConcept, types.WikiPageTypeSynthesis, types.WikiPageTypeComparison:
		return true
	}
	return false
}

// learningPageOf is a wiki page as the learning graph holds it: what it
// teaches is read off its metadata, when a build has written it there.
func learningPageOf(row *types.WikiPage, order, index int) *mastery.LearningPage {
	if order < 0 {
		order = index
	}
	page := &mastery.LearningPage{
		Slug: row.Slug, Title: row.Title, Summary: row.Summary, Order: order, Version: row.Version,
		Documents: sourceTitles(row.SourceRefs), Teachable: teachableByDefault(row.PageType),
	}
	if learning, ok := readPageLearning(row.PageMetadata); ok {
		page.Teachable = learning.Teachable
		page.Misconceptions = append([]string(nil), learning.Misconceptions...)
		for _, idea := range learning.KeyIdeas {
			page.Ideas = append(page.Ideas, mastery.LearningIdea{
				ID: idea.ID, Name: idea.Name, Summary: idea.Summary, Type: mastery.KnowledgeType(idea.Type),
			})
		}
	}
	return page
}

// readPageLearning is what a page keeps it teaches, when it keeps anything.
func readPageLearning(metadata types.JSON) (types.WikiPageLearning, bool) {
	learning := types.WikiPageLearning{}
	if len(metadata) == 0 {
		return learning, false
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(metadata, &fields); err != nil {
		return learning, false
	}
	raw, ok := fields[wikiPageLearningKey]
	if !ok || json.Unmarshal(raw, &learning) != nil {
		return types.WikiPageLearning{}, false
	}
	return learning, true
}

// sourceTitles is the documents a page was built from, by title, as its
// source references name them.
func sourceTitles(refs []string) []string {
	titles := []string{}
	for _, ref := range refs {
		if _, title, found := strings.Cut(ref, "|"); found {
			if title = strings.TrimSpace(title); title != "" {
				titles = append(titles, title)
			}
		}
	}
	return titles
}

// learningOn reports whether the learning graph of a knowledge base is built
// and read: its Wiki is on and the graph is not switched off in its
// configuration. A base with no service to read it from — a graph built
// without one — is.
func (s *wikiLearningGraphService) learningOn(ctx context.Context, kbID string) (bool, error) {
	if s.kb == nil {
		return true, nil
	}
	base, err := s.kb.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return false, err
	}
	return base.UsesLearningGraph(), nil
}

// Graph is the learning graph as it stands.
func (s *wikiLearningGraphService) Graph(ctx context.Context, kbID string,
) (*mastery.LearningGraph, bool, error) {
	on, err := s.learningOn(ctx, kbID)
	if err != nil || !on {
		return nil, false, err
	}
	state, err := s.load(ctx, kbID)
	if err != nil {
		return nil, false, err
	}
	if len(state.graph.Teachable()) == 0 {
		return nil, false, nil
	}
	return state.graph, state.current(), nil
}

// RouteGraph is the graph a route is cut from, however it stands. Nothing is
// built or waited for here: a graph is built when the base's files change, and
// a route designed before that build ends is cut from the graph as it was last
// built — with the relations it had — rather than from the base's files.
//
// standing says how the graph stands beyond that: stale when the pages changed
// since it was built, and pending while nothing was built whole yet — whether
// the route is cut from what the build in flight has written so far, or from
// the base's outline, no page of the graph being there to cut from.
func (s *wikiLearningGraphService) RouteGraph(ctx context.Context, kbID string,
) (*mastery.LearningGraph, string, error) {
	on, err := s.learningOn(ctx, kbID)
	if err != nil || !on {
		return nil, "", err
	}
	state, err := s.load(ctx, kbID)
	if err != nil {
		return nil, "", err
	}
	if len(state.graph.Teachable()) == 0 {
		if state.building(s.now()) {
			return nil, types.MasteryLearningGraphPending, nil
		}
		return nil, "", nil
	}
	standing := ""
	if !state.current() {
		standing = types.MasteryLearningGraphStale
		if state.row == nil || state.row.BuiltAt == nil {
			// Nothing was built whole yet: the route is cut from what the
			// build in flight, or the one to come, has written so far.
			standing = types.MasteryLearningGraphPending
		}
	}
	return state.graph, standing, nil
}

// Status is how the graph stands — its state, when it was last built whole,
// what it holds and how far a build in flight has got — without its pages and
// relations: what a page that watches a build reads again and again.
func (s *wikiLearningGraphService) Status(ctx context.Context, kbID string,
) (*types.WikiLearningGraphStatus, error) {
	response, err := s.read(ctx, kbID, false)
	if err != nil {
		return nil, err
	}
	return &response.WikiLearningGraphStatus, nil
}

// Describe is the graph as its API reads it.
func (s *wikiLearningGraphService) Describe(ctx context.Context, kbID string,
) (*types.WikiLearningGraphResponse, error) {
	return s.read(ctx, kbID, true)
}

// read is the graph as its API reads it — how it stands and, asked whole, its
// teachable pages and the relations between them, none of which are read for
// a page that only watches a build.
func (s *wikiLearningGraphService) read(ctx context.Context, kbID string, whole bool,
) (*types.WikiLearningGraphResponse, error) {
	on, err := s.learningOn(ctx, kbID)
	if err != nil {
		return nil, err
	}
	response := &types.WikiLearningGraphResponse{
		WikiLearningGraphStatus: types.WikiLearningGraphStatus{KnowledgeBaseID: kbID},
	}
	if whole {
		response.Pages, response.Relations = []types.WikiLearningPage{}, []*types.WikiPageRelation{}
	}
	if !on {
		response.State = "disabled"
		return response, nil
	}
	state, err := s.load(ctx, kbID)
	if err != nil {
		return nil, err
	}
	response.State = state.stateName(s.now())
	if state.row != nil {
		response.Fingerprint, response.Error, response.BuiltAt = state.row.Fingerprint, state.row.Error, state.row.BuiltAt
		updated := state.row.UpdatedAt
		response.UpdatedAt = &updated
		response.Stats = storedStats(state.row)
	}
	if !whole {
		return response, nil
	}
	relations, err := s.graphs.ListRelations(ctx, kbID)
	if err != nil {
		return nil, err
	}
	response.Relations = relations
	pages := state.graph.Teachable()
	if len(pages) == 0 {
		return response, nil
	}
	bySlug := map[string]*mastery.LearningPage{}
	slugs := make([]string, 0, len(pages))
	for _, page := range pages {
		bySlug[page.Slug] = page
		slugs = append(slugs, page.Slug)
	}
	needs, _ := mastery.RemoveRequiresCycles(slugs, mastery.RequiresEdges(bySlug, state.graph.Relations))
	layers := mastery.LearningLayers(slugs, needs)
	sort.SliceStable(pages, func(i, j int) bool {
		if layers[pages[i].Slug] != layers[pages[j].Slug] {
			return layers[pages[i].Slug] < layers[pages[j].Slug]
		}
		if pages[i].Order != pages[j].Order {
			return pages[i].Order < pages[j].Order
		}
		return pages[i].Slug < pages[j].Slug
	})
	rows := map[string]*types.WikiPage{}
	for _, row := range state.rows {
		rows[row.Slug] = row
	}
	for _, page := range pages {
		shown := types.WikiLearningPage{
			Slug: page.Slug, Title: page.Title, Summary: page.Summary, Order: page.Order,
			Layer: layers[page.Slug], Teachable: true, Requires: len(needs[page.Slug]),
		}
		if row := rows[page.Slug]; row != nil {
			shown.PageType = row.PageType
			if learning, ok := readPageLearning(row.PageMetadata); ok {
				shown.Learning = &learning
			}
		}
		response.Pages = append(response.Pages, shown)
	}
	return response, nil
}

// Candidates is the pages of the graph a goal may be met by, best first: what
// the wiki's own search finds on the goal, among the pages that can be
// learned. A search that cannot answer names none, and the goal is then put to
// the model beside every page.
func (s *wikiLearningGraphService) Candidates(ctx context.Context, kbID, goal string,
	graph *mastery.LearningGraph, limit int,
) ([]string, error) {
	if s.pages == nil || strings.TrimSpace(goal) == "" || graph == nil || limit < 1 {
		return nil, nil
	}
	found, err := s.pages.SearchPages(ctx, kbID, goal, limit)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the wiki of knowledge base %s could not be searched for %q: %v",
			kbID, goal, err)
		return nil, nil
	}
	teachable := map[string]bool{}
	for _, page := range graph.Teachable() {
		teachable[page.Slug] = true
	}
	candidates := []string{}
	for _, page := range found {
		if page != nil && teachable[page.Slug] {
			candidates = append(candidates, page.Slug)
		}
	}
	return candidates, nil
}

// ── a running build ─────────────────────────────────────────────────────────

// learningRun is one task's share of a build: the row it keeps saying the
// build is running on, what it has counted, the relation calls it keeps, and
// when it hands the rest to the task that follows it.
type learningRun struct {
	// base is the row as a build in flight keeps it: building, and saying when
	// the graph was last built whole.
	base     types.WikiLearningGraph
	deadline time.Time
	// mu keeps what the run counts, and the relation calls it keeps, to one
	// writer at a time.
	mu       sync.Mutex
	stats    types.WikiLearningGraphStats
	batches  map[string]*types.WikiLearningBatch
	answered int
	// still is the wiki as the build found it, read again while the build runs;
	// moved says it no longer stands so, and halt ends the build's calls then.
	still types.WikiPageStamp
	moved atomic.Bool
	halt  context.CancelFunc
}

// outOfTime reports whether the task's share of the build is at its end: a
// call started now may not finish inside the task's deadline.
func (run *learningRun) outOfTime(now time.Time) bool {
	return !now.Before(run.deadline)
}

// counted adds to what the run has counted, under its lock.
func (run *learningRun) counted(add func(stats *types.WikiLearningGraphStats)) {
	run.mu.Lock()
	defer run.mu.Unlock()
	add(&run.stats)
}

// inPhase says the build is in a phase of total calls, done of which have
// settled.
func (run *learningRun) inPhase(phase string, done, total int, at time.Time) {
	run.counted(func(stats *types.WikiLearningGraphStats) {
		stats.Progress = &types.WikiLearningGraphProgress{Phase: phase, Done: done, Total: total, At: at}
	})
}

// snapshot is what the run has counted, and the relation calls it keeps, as
// they stand. It is read outside the run's lock — a heartbeat writes the row
// from it while the calls go on — so the progress, which calls answered write
// in place, is the snapshot's own, and does not move with the run's.
func (run *learningRun) snapshot() (types.WikiLearningGraphStats, map[string]*types.WikiLearningBatch) {
	run.mu.Lock()
	defer run.mu.Unlock()
	stats := run.stats
	if stats.Progress != nil {
		progress := *stats.Progress
		stats.Progress = &progress
	}
	calls := make(map[string]*types.WikiLearningBatch, len(run.batches))
	for key, batch := range run.batches {
		calls[key] = batch
	}
	return stats, calls
}

// adopt takes over the relation calls earlier tasks of the build kept: the
// ones answered count as answered, the others are asked again.
func (run *learningRun) adopt(batches map[string]*types.WikiLearningBatch) {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.batches, run.answered = map[string]*types.WikiLearningBatch{}, 0
	for key, batch := range batches {
		run.batches[key] = batch
		if batch.Answered {
			run.answered++
		}
	}
}

// call is a relation call the run keeps, by key; nil for none.
func (run *learningRun) call(key string) *types.WikiLearningBatch {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.batches[key]
}

// keep puts a relation call among the run's, and counts it answered when it
// is and was not.
func (run *learningRun) keep(batch *types.WikiLearningBatch) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.batches == nil {
		run.batches = map[string]*types.WikiLearningBatch{}
	}
	if before := run.batches[batch.Key]; batch.Answered && (before == nil || !before.Answered) {
		run.answered++
		if run.stats.Progress != nil {
			run.stats.Progress.Done = run.answered
		}
	}
	run.batches[batch.Key] = batch
}

// answeredCount is how many of the calls the run keeps have been answered.
func (run *learningRun) answeredCount() int {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.answered
}

// unanswered is the plan's calls, in the order given, that no task of the
// build has answered.
func (run *learningRun) unanswered(plan []string) []string {
	run.mu.Lock()
	defer run.mu.Unlock()
	left := []string{}
	for _, key := range plan {
		if batch := run.batches[key]; batch == nil || !batch.Answered {
			left = append(left, key)
		}
	}
	return left
}

// build brings a knowledge base's learning graph up to date with its pages:
// what each page worth learning from teaches is read onto the page, the
// relations between those pages are labelled and stored, and the row of the
// graph says what it was built from. A build already running for the same base
// is refused, and a graph that is already current is returned as it is.
//
// A build is resumable. What a page teaches is kept on the page, and each
// relation call is kept as it is answered; a task that runs out of its budget
// — or is cut short by its deadline — leaves what it wrote where it is and
// ends with errWikiLearningGraphMore rather than a failure, so that the task
// that follows goes on from there. A build whose wiki is written to while it
// runs is set aside — what it answered for pages that did not change is kept —
// since what it would read of the rest is not what the wiki will say.
func (s *wikiLearningGraphService) build(ctx context.Context, kbID string, tenantID uint64,
	model chat.Chat, language string,
) (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
	release, ok := s.acquire(ctx, kbID)
	if !ok {
		return nil, nil, interfaces.ErrWikiLearningGraphBusy
	}
	defer release()

	// The wiki is read before its pages are: a page written after this is read
	// is one the build finds, while it runs, to have changed under it.
	still, err := s.graphs.WikiPageStamp(ctx, kbID)
	if err != nil {
		return nil, nil, err
	}
	state, err := s.load(ctx, kbID)
	if err != nil {
		return nil, nil, err
	}
	previous := state.row
	// A graph built from the pages as they stand, with every call answered, is
	// left as it is: a wiki that finished changing without touching a page
	// asks nothing of the model.
	if state.current() {
		stats := storedStats(previous)
		if stats == nil {
			stats = &types.WikiLearningGraphStats{}
		}
		return state.graph, stats, nil
	}
	run := &learningRun{deadline: s.now().Add(wikiLearningRunBudget), still: still}
	run.base = types.WikiLearningGraph{
		KnowledgeBaseID: kbID, TenantID: tenantID, Status: types.WikiLearningGraphBuilding,
		UpdatedAt: s.now(),
	}
	if previous != nil {
		run.base.CreatedAt, run.base.Fingerprint = previous.CreatedAt, previous.Fingerprint
		// When the graph was last built whole is not unmade by a build in
		// flight: it is what a route is cut from meanwhile.
		run.base.BuiltAt = previous.BuiltAt
	}
	if err := s.graphs.SaveGraph(ctx, &run.base); err != nil {
		return nil, nil, err
	}
	// The build's calls and reads end when the wiki changes under them.
	runCtx, halt := context.WithCancel(ctx)
	run.halt = halt
	defer halt()
	// While the build runs its row says how far it has got — often enough
	// that the row is believed to be a build in flight, and that a page
	// reading it sees the build move — and the wiki is read again, to find
	// that it changed under the build.
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(s.progressEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				s.report(ctx, run)
				s.watch(ctx, run, kbID)
			}
		}
	}()
	// settle stops the heartbeat and waits for it — once, whichever way the
	// build ends — so that no late write of its own puts the row back to
	// building after the build has said its last word on it, and that no
	// late reading of the wiki is missed.
	var settled sync.Once
	settle := func() { settled.Do(func() { close(stop); <-stopped }) }
	createdAt := run.base.CreatedAt
	// gaveUp is how a build that cannot go on ends: the row says why, and goes
	// back to what it said before — a build cut short is not a graph that
	// could not be built, and the next one takes up where this stopped. Nothing
	// is left to ask for it again: the task is retried by its queue, and after
	// that the graph is built again when the base's files next change.
	gaveUp := func(cause error) (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
		settle()
		s.fail(ctx, kbID, tenantID, createdAt, previous, cause)
		return nil, nil, cause
	}
	// handedOn is a build at the end of this task's share with work left.
	handedOn := func(cause error) (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
		settle()
		s.report(ctx, run)
		stats, _ := run.snapshot()
		logger.Infof(ctx, "[Mastery] the build of the learning graph of knowledge base %s hands the rest on: %v",
			kbID, cause)
		return nil, &stats, errWikiLearningGraphMore
	}
	// setAside is a build that found the wiki changed under it. What it
	// answered is kept, and the row goes back from building to what it said
	// before a build was in flight: nothing reads as being built while nothing
	// is. The build is taken up again by the task that follows, once the wiki
	// stands still.
	setAside := func() (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
		settle()
		s.rest(ctx, kbID, tenantID, createdAt, previous)
		logger.Infof(ctx, "[Mastery] the wiki of knowledge base %s changed under the build of its learning graph: "+
			"what was answered is kept, and the build is taken up once the wiki stands still", kbID)
		return nil, nil, errWikiLearningGraphMoved
	}
	cutShort := func(err error) bool {
		return errors.Is(err, errWikiLearningGraphMore) || errors.Is(err, context.Canceled) ||
			errors.Is(err, context.DeadlineExceeded)
	}
	// ended is how the build ends where a phase of it returned err: set aside
	// when the wiki changed under it, whatever the error says — its calls were
	// ended — handed on when the task's share is at its end, and given up
	// otherwise.
	ended := func(err error) (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
		switch {
		case run.moved.Load():
			return setAside()
		case cutShort(err):
			return handedOn(err)
		}
		return gaveUp(err)
	}

	pageWorkers, relationWorkers := s.parallel(ctx, kbID)
	if err := s.annotate(runCtx, kbID, state.rows, model, language, pageWorkers, run); err != nil {
		return ended(err)
	}
	// The pages are read again with what the calls wrote onto them.
	if state, err = s.load(runCtx, kbID); err != nil {
		return ended(err)
	}
	relations, missed, err := s.label(runCtx, kbID, tenantID, state, model, language, relationWorkers, run)
	if err != nil {
		return ended(err)
	}
	run.counted(func(stats *types.WikiLearningGraphStats) { stats.Missed += missed })
	if err := s.graphs.ReplaceRelations(runCtx, tenantID, kbID, relations); err != nil {
		return ended(err)
	}
	if state, err = s.load(runCtx, kbID); err != nil {
		return ended(err)
	}
	pages := state.graph.Teachable()
	bySlug := map[string]*mastery.LearningPage{}
	slugs := make([]string, 0, len(pages))
	for _, page := range pages {
		bySlug[page.Slug] = page
		slugs = append(slugs, page.Slug)
	}
	_, broken := mastery.RemoveRequiresCycles(slugs, mastery.RequiresEdges(bySlug, state.graph.Relations))
	if len(broken) > 0 {
		logger.Infof(ctx, "[Mastery] %d requires edges of knowledge base %s ran in a circle and were dropped",
			len(broken), kbID)
	}
	run.counted(func(stats *types.WikiLearningGraphStats) {
		stats.Pages, stats.Teachable, stats.CyclesBroken = len(state.graph.Pages), len(pages), len(broken)
		for _, page := range pages {
			stats.Ideas += len(page.Ideas)
		}
		stats.Relations = len(state.graph.Relations)
		for _, relation := range state.graph.Relations {
			if relation.Relation == mastery.RelationRequires {
				stats.Requires++
			}
		}
		// What was read was read whole: how far the build had got is no longer
		// what its row is for.
		stats.Progress = nil
	})
	stats, _ := run.snapshot()
	encoded, err := json.Marshal(stats)
	if err != nil {
		return gaveUp(err)
	}
	settle()
	if run.moved.Load() {
		// The wiki changed as the build was finishing: the heartbeat's last
		// reading of it found so, and what was answered is left to the build
		// that follows.
		return setAside()
	}
	builtAt := s.now()
	if err := s.graphs.SaveGraph(ctx, &types.WikiLearningGraph{
		KnowledgeBaseID: kbID, TenantID: tenantID, Status: types.WikiLearningGraphReady,
		Fingerprint: state.graph.Fingerprint, Stats: types.JSON(encoded), BuiltAt: &builtAt,
		CreatedAt: createdAt, UpdatedAt: builtAt,
	}); err != nil {
		s.fail(ctx, kbID, tenantID, createdAt, previous, err)
		return nil, nil, err
	}
	logger.Infof(ctx,
		"[Mastery] the learning graph of knowledge base %s was built: pages=%d teachable=%d ideas=%d "+
			"relations=%d requires=%d cycles_broken=%d calls=%d",
		kbID, stats.Pages, stats.Teachable, stats.Ideas, stats.Relations, stats.Requires,
		stats.CyclesBroken, stats.Calls)
	return state.graph, &stats, nil
}

// report writes the row of a running build with how far it has got. The write
// is not held to the task's own context: a build cut short by its deadline
// still says where it stopped.
func (s *wikiLearningGraphService) report(ctx context.Context, run *learningRun) {
	stats, _ := run.snapshot()
	if stats.Progress == nil {
		return
	}
	encoded, err := json.Marshal(stats)
	if err != nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	row := run.base
	row.Stats, row.UpdatedAt = types.JSON(encoded), s.now()
	if err := s.graphs.SaveGraph(writeCtx, &row); err != nil {
		logger.Warnf(ctx, "[Mastery] the build of the learning graph of knowledge base %s could not say how "+
			"far it had got: %v", run.base.KnowledgeBaseID, err)
	}
}

// watch reads again, while a build runs, how the wiki stands. A wiki written
// to under the build is one whose pages are no longer quite the pages the
// build read: the build is told so, and its calls are ended — the phase that
// finds them ended sets the build aside. A wiki that cannot be read says
// nothing.
func (s *wikiLearningGraphService) watch(ctx context.Context, run *learningRun, kbID string) {
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	standing, err := s.graphs.WikiPageStamp(readCtx, kbID)
	if err != nil || standing.Same(run.still) {
		return
	}
	run.moved.Store(true)
	run.halt()
}

// rest writes the row of a graph back from building, for a build that was set
// aside: to what it said before a build took it, as far as the build read it.
// A graph built whole before is what a route is cut from meanwhile, and one
// never built whole is one nothing was built of; what a build in flight
// counted is not what a graph at rest says.
func (s *wikiLearningGraphService) rest(ctx context.Context, kbID string, tenantID uint64,
	createdAt time.Time, previous *types.WikiLearningGraph,
) {
	row := &types.WikiLearningGraph{KnowledgeBaseID: kbID, TenantID: tenantID, CreatedAt: createdAt}
	if previous != nil {
		row.Status, row.Fingerprint, row.Stats = previous.Status, previous.Fingerprint, previous.Stats
		row.BuiltAt, row.Error, row.ErroredAt = previous.BuiltAt, previous.Error, previous.ErroredAt
		if previous.Status == types.WikiLearningGraphBuilding {
			row.Status, row.Stats = "", types.JSON("{}")
			if previous.BuiltAt != nil {
				row.Status = types.WikiLearningGraphReady
			}
		}
	}
	row.UpdatedAt = s.now()
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.graphs.SaveGraph(writeCtx, row); err != nil {
		logger.Warnf(ctx, "[Mastery] the build of the learning graph of knowledge base %s was set aside, and its "+
			"row could not say so: %v", kbID, err)
	}
}

// fail records why a build gave up, for the next one to read and the API to
// show. A build cut short is not a graph that could not be built: the row goes
// back to what it said, so that no build reads as in flight, and the next one
// takes up where this stopped.
func (s *wikiLearningGraphService) fail(ctx context.Context, kbID string, tenantID uint64,
	createdAt time.Time, previous *types.WikiLearningGraph, cause error,
) {
	logger.Warnf(ctx, "[Mastery] the learning graph of knowledge base %s could not be built: %v", kbID, cause)
	row := &types.WikiLearningGraph{KnowledgeBaseID: kbID, TenantID: tenantID, CreatedAt: createdAt}
	if previous != nil {
		row.Status, row.Fingerprint, row.Stats = previous.Status, previous.Fingerprint, previous.Stats
		row.BuiltAt, row.ErroredAt = previous.BuiltAt, previous.ErroredAt
	}
	if ctx.Err() == nil {
		erroredAt := s.now()
		row.Status, row.Error, row.ErroredAt = types.WikiLearningGraphFailed, cause.Error(), &erroredAt
	}
	row.UpdatedAt = s.now()
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.graphs.SaveGraph(writeCtx, row); err != nil {
		logger.Warnf(ctx, "[Mastery] the learning graph of knowledge base %s failed — %v — and its row "+
			"could not say so: %v", kbID, cause, err)
	}
}

// annotate reads onto each page worth learning from what it teaches. An entity
// is first asked whether it is something to learn at all, in one call for many;
// what is not, is written down as that, so it is not asked again. A page whose
// annotation was read from the version it still has is not read again. A call
// that fails costs its page this build; more failing than answering is a build
// that did not take. A task that runs out of its budget leaves what it has not
// asked to the task that follows. workers is how many calls are made at once.
func (s *wikiLearningGraphService) annotate(ctx context.Context, kbID string, rows []*types.WikiPage,
	model chat.Chat, language string, workers int, run *learningRun,
) error {
	var entities, pending []*types.WikiPage
	for _, row := range rows {
		learning, has := readPageLearning(row.PageMetadata)
		switch {
		case has && learning.Version == row.Version:
			// Read from the page as it stands.
		case teachableByDefault(row.PageType), has && learning.Teachable:
			pending = append(pending, row)
		case row.PageType == types.WikiPageTypeEntity:
			entities = append(entities, row)
		}
	}
	var mu sync.Mutex
	var calls, failed atomic.Int64
	triage := make([][]*types.WikiPage, 0, (len(entities)+wikiLearningTriageSize-1)/wikiLearningTriageSize)
	for start := 0; start < len(entities); start += wikiLearningTriageSize {
		triage = append(triage, entities[start:min(start+wikiLearningTriageSize, len(entities))])
	}
	// The phase is told in two steps, each a share of the calls that have
	// settled: the calls that sort the entities, then the calls that read a
	// page. out says the task's share is at its end and nothing more should be
	// started.
	var sorted, read atomic.Int64
	out := func() bool { return ctx.Err() != nil || run.outOfTime(s.now()) }
	run.inPhase(types.WikiLearningPhasePages, 0, len(triage), s.now())
	inParallel(len(triage), workers, func(index int) {
		if out() {
			return
		}
		shown := make([]mastery.TriagePage, 0, len(triage[index]))
		for _, row := range triage[index] {
			shown = append(shown, mastery.TriagePage{Slug: row.Slug, Title: row.Title, Summary: row.Summary})
		}
		calls.Add(1)
		reply, err := s.ask(ctx, run, model, wikiLearningAnnotationTokens, mastery.TeachablePrompt(language, shown))
		if err != nil {
			failed.Add(1)
			logger.Warnf(ctx, "[Mastery] the pages that can be learned of knowledge base %s could not be "+
				"sorted (%d pages): %v", kbID, len(shown), err)
		} else {
			worthLearning := map[string]bool{}
			for _, slug := range mastery.ReadTeachableSlugs(reply) {
				worthLearning[slug] = true
			}
			for _, row := range triage[index] {
				if worthLearning[row.Slug] {
					mu.Lock()
					pending = append(pending, row)
					mu.Unlock()
					continue
				}
				// Not something to learn, and written down as that: the page is
				// not asked about again until it changes.
				if err := s.writeLearning(ctx, kbID, row, types.WikiPageLearning{
					KeyIdeas: []types.WikiPageIdea{}, Teachable: false, Version: row.Version,
				}); err != nil {
					logger.Warnf(ctx, "[Mastery] what wiki page %s is could not be written: %v", row.Slug, err)
				}
			}
		}
		sorted.Add(1)
		run.inPhase(types.WikiLearningPhasePages, int(sorted.Load()), len(triage), s.now())
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	run.inPhase(types.WikiLearningPhasePages, 0, len(pending), s.now())
	inParallel(len(pending), workers, func(index int) {
		if out() {
			return
		}
		row := pending[index]
		calls.Add(1)
		annotation, err := s.readAnnotation(ctx, run, model, language, row)
		if err == nil {
			err = s.writeLearning(ctx, kbID, row, *annotation)
		}
		if err != nil {
			if ctx.Err() == nil {
				failed.Add(1)
				logger.Warnf(ctx, "[Mastery] what wiki page %s teaches could not be read: %v", row.Slug, err)
			}
		} else {
			run.counted(func(stats *types.WikiLearningGraphStats) { stats.Annotated++ })
		}
		read.Add(1)
		run.inPhase(types.WikiLearningPhasePages, int(read.Load()), len(pending), s.now())
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if attempted := calls.Load(); attempted > 0 && failed.Load()*2 > attempted {
		return fmt.Errorf("%w: %d of %d calls failed", errWikiLearningGraphUnanswered, failed.Load(), attempted)
	}
	// A page whose call failed is read again by the next build: the graph is
	// not current until one answers.
	run.counted(func(stats *types.WikiLearningGraphStats) { stats.Missed += int(failed.Load()) })
	if sorted.Load() < int64(len(triage)) || read.Load() < int64(len(pending)) {
		return errWikiLearningGraphMore
	}
	return nil
}

// readAnnotation is what one page teaches, as a model reads it.
func (s *wikiLearningGraphService) readAnnotation(ctx context.Context, run *learningRun, model chat.Chat,
	language string, row *types.WikiPage,
) (*types.WikiPageLearning, error) {
	reply, err := s.ask(ctx, run, model, wikiLearningAnnotationTokens, mastery.PageAnnotationPrompt(language,
		mastery.AnnotationInput{
			Title: row.Title, Summary: row.Summary, Content: cutRunes(row.Content, wikiLearningContentRunes),
		}))
	if err != nil {
		return nil, err
	}
	annotation, err := mastery.ReadPageAnnotation(reply)
	if err != nil {
		return nil, err
	}
	learning := &types.WikiPageLearning{
		KeyIdeas: []types.WikiPageIdea{}, Difficulty: annotation.Difficulty,
		EstimatedMinutes: annotation.EstimatedMinutes, PrerequisiteNote: annotation.PrerequisiteNote,
		Misconceptions: append([]string{}, annotation.Misconceptions...),
		Teachable:      annotation.Teachable, Version: row.Version,
	}
	for _, idea := range annotation.KeyIdeas {
		learning.KeyIdeas = append(learning.KeyIdeas, types.WikiPageIdea{
			ID: idea.ID, Name: idea.Name, Summary: idea.Summary, Type: string(idea.Type),
		})
	}
	return learning, nil
}

// writeLearning keeps what a page teaches on the page, beside whatever else
// its metadata says.
func (s *wikiLearningGraphService) writeLearning(ctx context.Context, kbID string, row *types.WikiPage,
	learning types.WikiPageLearning,
) error {
	metadata := map[string]any{}
	if len(row.PageMetadata) > 0 {
		if err := json.Unmarshal(row.PageMetadata, &metadata); err != nil || metadata == nil {
			metadata = map[string]any{}
		}
	}
	metadata[wikiPageLearningKey] = learning
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if err := s.graphs.UpdatePageMetadata(ctx, kbID, row.Slug, types.JSON(encoded)); err != nil {
		return err
	}
	row.PageMetadata = types.JSON(encoded)
	return nil
}

// learningBatchCandidate and learningBatchRelation are a relation call's pairs
// and what it answered, as its row keeps them.
type learningBatchCandidate struct {
	A     string   `json:"a"`
	B     string   `json:"b"`
	Hints []string `json:"hints,omitempty"`
}

type learningBatchRelation struct {
	Source    string  `json:"source"`
	Target    string  `json:"target"`
	Relation  string  `json:"relation"`
	Weight    float64 `json:"weight"`
	Rationale string  `json:"rationale,omitempty"`
}

// rowJSON is a value as a row keeps it; what cannot be encoded is kept as
// nothing.
func rowJSON(value any) types.JSON {
	encoded, err := json.Marshal(value)
	if err != nil {
		return types.JSON("[]")
	}
	return types.JSON(encoded)
}

// label has the relations between the pages that can be learned named: the
// pages are shown to a model in batches, each beside the ones a relation may
// hold with, and what comes back is kept once per edge. Each call is kept as
// it is answered, by what it was shown: a build that comes back for the graph
// — cut short before, or asked again after a page changed — asks only the
// calls no task of it has answered, and a call whose pages have not changed is
// not asked again. workers is how many batches are asked at once.
func (s *wikiLearningGraphService) label(ctx context.Context, kbID string, tenantID uint64,
	state *learningState, model chat.Chat, language string, workers int, run *learningRun,
) ([]*types.WikiPageRelation, int, error) {
	pages := state.graph.Teachable()
	if len(pages) < 2 {
		return nil, 0, nil
	}
	bySlug := map[string]*mastery.LearningPage{}
	known := map[string]bool{}
	links := map[string][]string{}
	for _, page := range pages {
		bySlug[page.Slug] = page
		known[page.Slug] = true
	}
	for _, row := range state.rows {
		if bySlug[row.Slug] != nil {
			links[row.Slug] = row.OutLinks
		}
	}
	batches := mastery.LearningBatches(pages,
		mastery.LearningCandidates(pages, links, wikiLearningNeighbours), wikiLearningBatchSize)
	// The plan is keyed by what its calls are shown: two calls shown the same
	// are one.
	at := map[string]int{}
	for index, batch := range batches {
		key := mastery.LearningBatchKey(batch)
		if _, seen := at[key]; !seen {
			at[key] = index
		}
	}
	plan := make([]string, 0, len(at))
	for key := range at {
		plan = append(plan, key)
	}
	sort.Strings(plan)
	stored, err := s.graphs.ListLearningBatches(ctx, kbID)
	if err != nil {
		return nil, 0, err
	}
	kept, stale := map[string]*types.WikiLearningBatch{}, []string{}
	for _, batch := range stored {
		if _, inPlan := at[batch.Key]; inPlan {
			kept[batch.Key] = batch
			continue
		}
		// A call no build would make now — a page changed since — is kept no
		// longer: it stood for what it was shown, and that is gone.
		stale = append(stale, batch.Key)
	}
	if err := s.graphs.DeleteLearningBatches(ctx, kbID, stale); err != nil {
		logger.Warnf(ctx, "[Mastery] %d relation calls of knowledge base %s that no build would make could "+
			"not be removed: %v", len(stale), kbID, err)
	}
	run.adopt(kept)
	run.inPhase(types.WikiLearningPhaseRelations, run.answeredCount(), len(plan), s.now())
	// askOne makes one call of the plan and keeps what it came to. It reports
	// whether the call answered: one that failed is asked again, in this task
	// or the one that follows, and is counted missed only when none answers.
	askOne := func(key string) bool {
		batch := batches[at[key]]
		shown := make([]string, 0, len(batch.Pages))
		for _, page := range batch.Pages {
			shown = append(shown, page.Slug)
		}
		pairs := make([]learningBatchCandidate, 0, len(batch.Candidates))
		for _, candidate := range batch.Candidates {
			pairs = append(pairs, learningBatchCandidate{A: candidate.A, B: candidate.B, Hints: candidate.Hints})
		}
		row := &types.WikiLearningBatch{
			KnowledgeBaseID: kbID, Key: key, TenantID: tenantID,
			Pages: rowJSON(shown), Candidates: rowJSON(pairs),
		}
		if before := run.call(key); before != nil {
			row.Calls = before.Calls
		}
		row.Calls++
		reply, err := s.ask(ctx, run, model, wikiLearningRelationTokens, mastery.RelationsPrompt(language, batch))
		if err != nil {
			if ctx.Err() == nil {
				logger.Warnf(ctx, "[Mastery] the relations of %d wiki pages of knowledge base %s could not "+
					"be read: %v", len(batch.Pages), kbID, err)
			}
			// Nothing is kept of a call that failed: it is asked again, in this
			// task or the one that follows.
			return false
		}
		relations := make([]learningBatchRelation, 0)
		for _, relation := range mastery.ReadLearningRelations(reply, known) {
			relations = append(relations, learningBatchRelation{
				Source: relation.Source, Target: relation.Target, Relation: relation.Relation,
				Weight: relation.Weight, Rationale: relation.Rationale,
			})
		}
		row.Answered, row.Relations = true, rowJSON(relations)
		if err := s.graphs.SaveLearningBatch(ctx, row); err != nil {
			logger.Warnf(ctx, "[Mastery] what a relation call of knowledge base %s answered could not be "+
				"kept: %v", kbID, err)
			return false
		}
		run.keep(row)
		return true
	}
	// A call that failed is asked again, once, in the same task.
	for pass := 0; pass < 2; pass++ {
		pending := run.unanswered(plan)
		if len(pending) == 0 {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if run.outOfTime(s.now()) {
			return nil, 0, errWikiLearningGraphMore
		}
		var saved, failed atomic.Int64
		inParallel(len(pending), workers, func(index int) {
			if ctx.Err() != nil || run.outOfTime(s.now()) {
				return // left to the task that follows
			}
			if askOne(pending[index]) {
				saved.Add(1)
			} else {
				failed.Add(1)
			}
		})
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if pass == 0 && saved.Load() == 0 && failed.Load() == int64(len(pending)) {
			// Nothing came back of the whole plan: no call of it is asked twice.
			break
		}
	}
	// More of the plan left unanswered than answered is a build the model did
	// not take — counted against the whole plan, so that one call that fails
	// again and again is missed, not a build that never ends.
	if left := run.unanswered(plan); len(left) > 0 && len(left)*2 > len(plan) {
		return nil, 0, fmt.Errorf("%w: %d of %d calls failed", errWikiLearningGraphUnanswered, len(left), len(plan))
	}
	_, callsKept := run.snapshot()
	// One edge is kept once: of two readings of it, the firmer.
	firmest := map[string]*mastery.LearningRelation{}
	for _, key := range plan {
		batch := callsKept[key]
		if batch == nil || !batch.Answered {
			continue
		}
		held := []learningBatchRelation{}
		if json.Unmarshal(batch.Relations, &held) != nil {
			continue
		}
		for _, relation := range held {
			edge := relation.Source + "\x00" + relation.Target + "\x00" + relation.Relation
			if keptRelation := firmest[edge]; keptRelation == nil || relation.Weight > keptRelation.Weight {
				firmest[edge] = &mastery.LearningRelation{
					Source: relation.Source, Target: relation.Target, Relation: relation.Relation,
					Weight: relation.Weight, Rationale: relation.Rationale,
				}
			}
		}
	}
	rows := make([]*types.WikiPageRelation, 0, len(firmest))
	for _, relation := range firmest {
		row := &types.WikiPageRelation{
			ID: s.newID(), TenantID: tenantID, KnowledgeBaseID: kbID,
			SourceSlug: relation.Source, TargetSlug: relation.Target, Relation: relation.Relation,
			Weight: relation.Weight, Rationale: relation.Rationale,
			Origin: "llm", Status: "proposed", CreatedAt: s.now(), UpdatedAt: s.now(),
		}
		if page := bySlug[relation.Source]; page != nil {
			row.SourceVersion = page.Version
		}
		if page := bySlug[relation.Target]; page != nil {
			row.TargetVersion = page.Version
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].SourceSlug != rows[j].SourceSlug {
			return rows[i].SourceSlug < rows[j].SourceSlug
		}
		if rows[i].TargetSlug != rows[j].TargetSlug {
			return rows[i].TargetSlug < rows[j].TargetSlug
		}
		return rows[i].Relation < rows[j].Relation
	})
	// A call no task answered is missed: the graph is not current until one
	// does, and the next build asks it again.
	return rows, len(run.unanswered(plan)), nil
}

// ── asking the model ────────────────────────────────────────────────────────

// replyBudget is what one reply to model is allowed: the model's own maximum,
// as it declares it or as the catalogue knows it. A reasoning model spends
// part of its budget before its answer, and a cap below what the reasoning
// needs returns no answer at all; a fixed cap is what a build was cut off by.
// A model that declares no maximum is allowed wikiLearningWideTokens, and a
// provider that refuses it is asked again within fallback, and allowed that
// from then on.
func (s *wikiLearningGraphService) replyBudget(ctx context.Context, model chat.Chat, fallback int) int {
	id := model.GetModelID()
	if allowed, ok := s.budgets.Load(id); ok {
		return allowed.(int)
	}
	allowed := 0
	if s.models != nil {
		if info, err := s.models.GetModelByID(ctx, id); err == nil && info != nil {
			allowed = modelMaxOutputTokens(info)
		}
	}
	if allowed <= 0 {
		allowed = wikiLearningWideTokens
	}
	s.budgets.Store(id, allowed)
	return allowed
}

// refusedBudget reports whether a provider refused a request for the completion
// budget it asked, as its error says so.
func refusedBudget(err error) bool {
	message := strings.ToLower(err.Error())
	for _, field := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if strings.Contains(message, field) {
			return true
		}
	}
	return false
}

// ask is one request of a build: the prompt as a user message, answered with
// the reply's text. Each request is counted on the run as it is made, so that
// a build in flight says how many it has made. A reply that carries no JSON is
// asked for again with its reasoning off, as a reasoning model may spend its
// budget before its answer.
func (s *wikiLearningGraphService) ask(ctx context.Context, run *learningRun, model chat.Chat,
	fallback int, prompt string,
) (string, error) {
	last := ""
	options := &chat.ChatOptions{Temperature: wikiLearningTemperature, MaxTokens: s.replyBudget(ctx, model, fallback)}
	wide := true
	call := func() (*types.ChatResponse, error) {
		messages := []chat.Message{{Role: "user", Content: prompt}}
		run.counted(func(stats *types.WikiLearningGraphStats) { stats.Calls++ })
		reply, err := model.Chat(types.WithLLMCallMetadata(ctx, wikiLearningPurpose, ""), messages, options)
		if err == nil || !wide || !refusedBudget(err) {
			return reply, err
		}
		// The provider would not take the budget the model's maximum allowed:
		// it is asked again within the fallback, which is what the model is
		// allowed from now on.
		wide = false
		s.budgets.Store(model.GetModelID(), fallback)
		options.MaxTokens = fallback
		return model.Chat(types.WithLLMCallMetadata(ctx, wikiLearningPurpose, ""), messages, options)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			off := false
			options.Thinking = &off
		}
		reply, err := call()
		if err != nil {
			return "", err
		}
		if reply == nil {
			return "", errors.New("the model returned nothing")
		}
		last = reply.Content
		if _, ok := mastery.FirstJSONValue(last); ok {
			return last, nil
		}
	}
	return last, nil
}

// inParallel runs fn over every index below count, workers at once. One
// index's work does not stop the others: fn reports what it could not do.
func inParallel(count, workers int, fn func(index int)) {
	if count < 1 {
		return
	}
	workers = min(max(workers, 1), count)
	jobs := make(chan int, count)
	for index := 0; index < count; index++ {
		jobs <- index
	}
	close(jobs)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				fn(index)
			}
		}()
	}
	wg.Wait()
}

// acquire takes the build lock of a knowledge base; ok is false when another
// build holds it. What releases it is the caller's to call.
func (s *wikiLearningGraphService) acquire(ctx context.Context, kbID string) (func(), bool) {
	if s.redisClient == nil {
		if _, loaded := s.liteLocks.LoadOrStore(kbID, struct{}{}); loaded {
			return nil, false
		}
		return func() { s.liteLocks.Delete(kbID) }, true
	}
	key := "wiki:learning-graph:active:" + kbID
	acquired, err := s.redisClient.SetNX(ctx, key, "1", wikiLearningLockTTL).Result()
	if err != nil || !acquired {
		return nil, false
	}
	lockCtx, cancelLock := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(wikiLearningLockRenew)
		defer ticker.Stop()
		for {
			select {
			case <-lockCtx.Done():
				return
			case <-ticker.C:
				s.redisClient.Expire(context.Background(), key, wikiLearningLockTTL)
			}
		}
	}()
	return func() {
		cancelLock()
		s.redisClient.Del(context.Background(), key)
	}, true
}

// ── when a build is due ─────────────────────────────────────────────────────

// wikiLearningWindow is the time in which the builds asked of one knowledge
// base are one scheduled build.
const wikiLearningWindow = time.Minute

// learningWindowID is the id of what is scheduled for a knowledge base at now
// under kind: one per base within a window, so that what is asked for twice in
// a breath is put on the queue once — and a different one in the next window,
// so that a task that failed until the queue put it away does not hold back
// every one asked of the base since.
func learningWindowID(kind, kbID string, now time.Time) string {
	return types.TypeWikiLearningGraph + ":" + kind + kbID + ":" +
		fmt.Sprint(now.Unix()/int64(wikiLearningWindow/time.Second))
}

// learningTaskID is the id of a build of a knowledge base's learning graph
// scheduled at now.
func learningTaskID(kbID string, now time.Time) string {
	return learningWindowID("", kbID, now)
}

// learningRecheckID is the id of the build left waiting by one that found
// another running for the base.
func learningRecheckID(kbID string, now time.Time) string {
	return learningWindowID("recheck:", kbID, now)
}

// learningContinuationID is the id of the task that takes up a build the task
// before it handed on — of its own, so that it is not taken for the task that
// handed on, whose id the queue still holds.
func learningContinuationID(kbID string, now time.Time) string {
	return learningWindowID("continue:", kbID, now)
}

// enqueueLearningGraph puts one build on the wiki queue under the id it is
// given, after delay.
func enqueueLearningGraph(ctx context.Context, task interfaces.TaskEnqueuer,
	payload WikiLearningGraphPayload, id string, delay time.Duration,
) error {
	if task == nil || payload.KnowledgeBaseID == "" {
		return nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	options := []asynq.Option{
		asynq.Queue(types.QueueWiki), asynq.MaxRetry(2), asynq.Timeout(wikiLearningTaskTimeout),
		asynq.TaskID(id),
	}
	if delay > 0 {
		options = append(options, asynq.ProcessIn(delay))
	}
	if _, err := task.Enqueue(asynq.NewTask(types.TypeWikiLearningGraph, encoded), options...); err != nil &&
		!errors.Is(err, asynq.ErrTaskIDConflict) {
		return err
	}
	return nil
}

// schedule puts a build on the wiki queue, once per knowledge base while one
// is waiting there. A base that switched its graph off is not built of.
func (s *wikiLearningGraphService) schedule(ctx context.Context, tenantID uint64, kbID, language string) error {
	if s.tasks == nil || kbID == "" {
		return nil
	}
	on, err := s.learningOn(ctx, kbID)
	if err != nil || !on {
		return err
	}
	return enqueueLearningGraph(ctx, s.tasks, WikiLearningGraphPayload{
		TenantID: tenantID, KnowledgeBaseID: kbID, Language: language,
	}, learningTaskID(kbID, s.now()), 0)
}

// Handle is the task a scheduled build runs on: the graph is brought up to
// date with the pages by the model the wiki is kept with, from what the tasks
// before it answered. A build with more work than fits its task hands the rest
// to the task that follows it, and one cut short by its deadline does the
// same. A build that fails is had again, for as long as the task may be
// retried, and goes on from what was answered. A build asked of a base that
// switched its graph off since builds nothing, and one whose wiki is still
// being written waits for it: it is looked at again later.
func (s *wikiLearningGraphService) Handle(ctx context.Context, t *asynq.Task) error {
	var payload WikiLearningGraphPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("wiki learning graph: unmarshal payload: %w", err)
	}
	if payload.TenantID != 0 {
		ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	}
	if s.kb != nil {
		base, err := s.kb.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
		if errors.Is(err, repository.ErrKnowledgeBaseNotFound) || (err == nil && base == nil) {
			// The base is gone: there is no graph to build.
			return nil
		}
		if err != nil {
			return fmt.Errorf("wiki learning graph: get knowledge base: %w", err)
		}
		payload.TenantID = base.TenantID
		if !base.UsesLearningGraph() {
			// Nothing is built of a base that switched its graph off, and no
			// note is left saying it is due.
			_, _ = s.claimDue(ctx, payload.KnowledgeBaseID)
			return nil
		}
	}
	if s.wikiBusy(ctx, payload) {
		return s.continueBuild(ctx, payload, wikiLearningRecheckDelay)
	}
	model, err := s.wikiModel(ctx, payload.KnowledgeBaseID)
	if err != nil {
		return err
	}
	_, _, err = s.build(ctx, payload.KnowledgeBaseID, payload.TenantID, model,
		wikiLearningLanguage(ctx, payload.Language))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errWikiLearningGraphMore):
		// This task's share of the build is at its end: the rest is the next
		// task's, and starts as soon as the queue takes it.
		return s.continueBuild(ctx, payload, 0)
	case errors.Is(err, errWikiLearningGraphMoved):
		// The wiki changed under the build: what it answered is kept, and the
		// build is taken up again once the wiki stands still.
		payload.Waiting = true
		return s.continueBuild(ctx, payload, wikiLearningRecheckDelay)
	case errors.Is(err, interfaces.ErrWikiLearningGraphBusy):
		// Another build has the base, and may have read its pages before
		// whatever asked for this one: a build is left waiting for when it is
		// done, and asks nothing if nothing changed since it read.
		return s.continueBuild(ctx, payload, wikiLearningRecheckDelay)
	case ctx.Err() != nil:
		// Cut short by the task's deadline: what it wrote stays, and the build
		// goes on from there.
		return s.continueBuild(ctx, payload, 0)
	}
	return err
}

// continueBuild puts the rest of a build on the wiki queue: at once, in the
// task that follows the one whose share is at its end, or after delay when
// another build holds the base or the wiki changed under it. The task's own
// context may be spent by then, so the queue is asked on one of its own.
func (s *wikiLearningGraphService) continueBuild(ctx context.Context, payload WikiLearningGraphPayload,
	delay time.Duration,
) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	id := learningContinuationID(payload.KnowledgeBaseID, s.now())
	if delay > 0 {
		id = learningRecheckID(payload.KnowledgeBaseID, s.now())
	}
	if err := enqueueLearningGraph(writeCtx, s.tasks, payload, id, delay); err != nil {
		return fmt.Errorf("wiki learning graph: schedule the rest of the build: %w", err)
	}
	return nil
}

// wikiBusy reports whether a build of a knowledge base's graph has a wiki to
// wait for. Documents still on their way into the wiki are one, whatever task
// asks for the build: the graph is a snapshot of the base's files, and is
// built once they all are in. And a task taking up a build that was set aside
// — which a build asked for by a finalize pass, or handed on, is not — waits
// for a wiki written to since: pages are not read while they are being
// written. A queue or a wiki that cannot be read says nothing.
func (s *wikiLearningGraphService) wikiBusy(ctx context.Context, payload WikiLearningGraphPayload) bool {
	kbID := payload.KnowledgeBaseID
	if s.pending != nil {
		if queued, err := s.pending.PendingCount(ctx, wikiTaskType, wikiTaskScope, kbID); err == nil && queued > 0 {
			return true
		}
	}
	if !payload.Waiting {
		return false
	}
	stamp, err := s.graphs.WikiPageStamp(ctx, kbID)
	if err != nil || stamp.Written.IsZero() {
		return false
	}
	return s.now().Sub(stamp.Written) < wikiLearningQuiet
}

// claimDue takes the notes that say a base's files changed since its graph was
// last built, and says how many stood. The finalize pass that follows a
// document's batch claims them, so that the build it asks for is the one that
// answers for those documents: a note added while that build runs is left for
// the pass that follows it.
func (s *wikiLearningGraphService) claimDue(ctx context.Context, kbID string) (int, error) {
	if s.pending == nil {
		return 0, nil
	}
	claimed := 0
	for {
		rows, err := s.pending.PeekBatch(ctx, types.TypeWikiLearningGraph, wikiTaskScope, kbID, dueClaimAtOnce)
		if err != nil {
			return claimed, err
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			if row != nil {
				ids = append(ids, row.ID)
			}
		}
		if err := s.pending.DeleteByIDs(ctx, ids); err != nil {
			return claimed, err
		}
		claimed += len(ids)
		if len(rows) < dueClaimAtOnce {
			return claimed, nil
		}
	}
}

// dueClaimAtOnce is how many notes that a base's graph is due are claimed at
// once: one stands per document added or parsed again since the last build.
const dueClaimAtOnce = 500

// FollowFinalize schedules a build for the wiki a finalize pass just brought
// to order, read off the pass's payload — when a document was added to the
// base, or parsed again, since its graph was last built. The notes standing
// when the pass reached here are claimed by it, so that the build it asks for
// answers for those documents and no other: a document added while that build
// runs leaves its own note, and the pass that follows it asks for another. The
// graph is a snapshot of the base's files: a wiki that changed in no such way,
// by a page edited or a document deleted, is asked nothing.
func (s *wikiLearningGraphService) FollowFinalize(ctx context.Context, payload []byte) {
	var finalize WikiLearningGraphPayload
	if err := json.Unmarshal(payload, &finalize); err != nil || finalize.KnowledgeBaseID == "" {
		return
	}
	if s.pending != nil {
		due, err := s.claimDue(ctx, finalize.KnowledgeBaseID)
		if err != nil {
			logger.Warnf(ctx, "[Mastery] the notes that the learning graph of knowledge base %s is due could "+
				"not be claimed, so it is not built after this finalize pass: %v", finalize.KnowledgeBaseID, err)
			return
		}
		if due == 0 {
			return
		}
	}
	if err := s.schedule(ctx, finalize.TenantID, finalize.KnowledgeBaseID, finalize.Language); err != nil {
		logger.Warnf(ctx, "[Mastery] a build of the learning graph of knowledge base %s could not be "+
			"scheduled: %v", finalize.KnowledgeBaseID, err)
	}
}

// markLearningGraphDue notes that a document is on its way into a base's wiki.
// The base's learning graph is a snapshot of its files: it is built again once
// the wiki settles after the document — and by nothing else. The note is a row
// of the pending-ops queue, read by the finalize pass that follows the
// document's batch and removed by the build it asks for.
func markLearningGraphDue(ctx context.Context, pending interfaces.TaskPendingOpsRepository,
	tenantID uint64, kbID string,
) {
	if pending == nil {
		return
	}
	if err := pending.Enqueue(ctx, &types.TaskPendingOp{
		TenantID: tenantID, TaskType: types.TypeWikiLearningGraph, Scope: wikiTaskScope, ScopeID: kbID,
		Op: wikiLearningDueOp, DedupKey: wikiLearningDueKey, Payload: json.RawMessage(`{}`),
	}); err != nil {
		logger.Warnf(ctx, "wiki ingest: it could not be noted that the learning graph of KB %s is due: %v",
			kbID, err)
	}
}

// parallel is how many calls of each kind a build of a knowledge base makes at
// once: the calls that read its pages, and the calls that label the relations
// between them. Both are the wiki's own fan-out, read off the base's
// configuration, so the settings that govern how its wiki is written govern
// what is read of it.
func (s *wikiLearningGraphService) parallel(ctx context.Context, kbID string) (pages, relations int) {
	var config *types.WikiConfig
	if s.kb != nil {
		if base, err := s.kb.GetKnowledgeBaseByIDOnly(ctx, kbID); err == nil && base != nil {
			config = base.WikiConfig
		}
	}
	return config.IngestMapParallelOrDefault(types.DefaultWikiIngestParallel),
		config.IngestReduceParallelOrDefault(types.DefaultWikiIngestParallel)
}

// wikiModel is the chat model a scheduled build asks of: the one the wiki is
// synthesised with, else the one its summaries are written with, else the
// workspace's utility model.
func (s *wikiLearningGraphService) wikiModel(ctx context.Context, kbID string) (chat.Chat, error) {
	modelID := ""
	if s.kb != nil {
		if base, err := s.kb.GetKnowledgeBaseByIDOnly(ctx, kbID); err == nil && base != nil {
			if base.WikiConfig != nil {
				modelID = strings.TrimSpace(base.WikiConfig.SynthesisModelID)
			}
			if modelID == "" {
				modelID = strings.TrimSpace(base.SummaryModelID)
			}
		}
	}
	if modelID == "" && s.models != nil {
		if models, err := s.models.ListModels(ctx); err == nil {
			if utility := types.PickUtilityModel(models); utility != nil {
				modelID = utility.ID
			}
		}
	}
	if modelID == "" || s.models == nil {
		return nil, errors.New("no chat model is available to build a learning graph with")
	}
	return s.models.GetChatModel(ctx, modelID)
}

// wikiLearningLanguage is the language a build writes for: the one the wiki is
// kept in, as a task payload names it; else the request's own.
func wikiLearningLanguage(ctx context.Context, named string) string {
	named = strings.ToLower(strings.TrimSpace(named))
	switch {
	case named == "":
		return types.LanguageFromContextOrDefault(ctx)
	case strings.HasPrefix(named, "chinese (simplified)"), strings.HasPrefix(named, "中文"):
		return "zh-CN"
	case strings.HasPrefix(named, "chinese (traditional)"):
		return "zh-TW"
	}
	return named
}
