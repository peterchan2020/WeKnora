package service

// The learning graph of a knowledge base's wiki. It is built once per change
// to the pages — what each page teaches is read onto the page itself, and the
// relations between pages are labelled beside them — and read, without a
// model, by every route cut from it.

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
	// wikiLearningAnnotationTokens and wikiLearningRelationTokens bound one
	// reply of each kind of call.
	wikiLearningAnnotationTokens = 4096
	wikiLearningRelationTokens   = 8192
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
	// wikiLearningPollInterval is how often a route waiting for a build in
	// flight looks again.
	wikiLearningPollInterval = 2 * time.Second
	// wikiLearningRecheckDelay is how long the build left waiting by one that
	// found another running looks again.
	wikiLearningRecheckDelay = 2 * time.Minute
	// wikiLearningTaskTimeout bounds a scheduled build. It is the wiki ingest
	// batch's own budget: a build is the wiki's work, and on a large base its
	// relation calls run as long as a batch.
	wikiLearningTaskTimeout = 60 * time.Minute
	// wikiLearningChunkSpan packs a chunk's place in its document and its
	// document's place in the base into one number a page is ordered by.
	wikiLearningChunkSpan = 1_000_000
	// wikiPageLearningKey is where a page keeps what it teaches.
	wikiPageLearningKey = "learning"
)

// errWikiLearningGraphUnanswered is a build the model did not answer: more of
// its calls failed than came back.
var errWikiLearningGraphUnanswered = errors.New("the model did not answer the learning graph")

// WikiLearningGraphPayload is what a scheduled build is told.
type WikiLearningGraphPayload struct {
	TenantID        uint64 `json:"tenant_id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	Language        string `json:"language"`
}

type wikiLearningGraphService struct {
	graphs    interfaces.WikiLearningGraphRepository
	pages     interfaces.WikiPageService
	kb        interfaces.KnowledgeBaseService
	knowledge interfaces.KnowledgeService
	models    interfaces.ModelService
	tasks     interfaces.TaskEnqueuer
	// redisClient is nil in Lite mode (no Redis), where the builds of one
	// process are kept apart in liteLocks instead.
	redisClient *redis.Client
	liteLocks   sync.Map
	now         func() time.Time
	newID       func() string
}

// NewWikiLearningGraphService keeps a knowledge base's pages, its documents,
// the models a build asks of and the queue a scheduled build runs on together.
func NewWikiLearningGraphService(graphs interfaces.WikiLearningGraphRepository,
	pages interfaces.WikiPageService, kb interfaces.KnowledgeBaseService,
	knowledge interfaces.KnowledgeService, models interfaces.ModelService,
	tasks interfaces.TaskEnqueuer, redisClient *redis.Client,
) interfaces.WikiLearningGraphService {
	return &wikiLearningGraphService{
		graphs: graphs, pages: pages, kb: kb, knowledge: knowledge,
		models: models, tasks: tasks, redisClient: redisClient,
		now: time.Now, newID: uuid.NewString,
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

// Graph is the learning graph a route is cut from.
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

// Describe is the graph as its API reads it.
func (s *wikiLearningGraphService) Describe(ctx context.Context, kbID string,
) (*types.WikiLearningGraphResponse, error) {
	on, err := s.learningOn(ctx, kbID)
	if err != nil {
		return nil, err
	}
	response := &types.WikiLearningGraphResponse{
		KnowledgeBaseID: kbID,
		Pages:           []types.WikiLearningPage{}, Relations: []*types.WikiPageRelation{},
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
		response.Stats = storedStats(state.row)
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

// ── bringing the graph up to date ────────────────────────────────────────────

// Ensure brings the learning graph up to date with the pages for a route about
// to be cut from it, and returns the graph to cut the route from.
//
// A graph built before is returned as it was built, with
// ErrWikiLearningGraphPending: a route is not held up by pages that changed
// since, and the graph is brought up to date in the background. A graph never
// built is built here and now while wait allows — a build already in flight is
// waited for — and once wait runs out the build goes on in the background, and
// the graph is nil with the same error. A base that switched its graph off is
// refused with ErrWikiLearningGraphOff.
func (s *wikiLearningGraphService) Ensure(ctx context.Context, kbID string, model chat.Chat,
	wait time.Duration,
) (*mastery.LearningGraph, error) {
	on, err := s.learningOn(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, interfaces.ErrWikiLearningGraphOff
	}
	state, err := s.load(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if len(state.graph.Teachable()) == 0 {
		return nil, interfaces.ErrWikiLearningGraphEmpty
	}
	if state.current() {
		return state.graph, nil
	}
	if builtBefore(state.row) {
		if !state.building(s.now()) {
			if err := s.schedule(ctx, s.tenantID(ctx, kbID), kbID, types.LanguageFromContextOrDefault(ctx)); err != nil {
				logger.Warnf(ctx, "[Mastery] a build of the learning graph of knowledge base %s could not be "+
					"scheduled: %v", kbID, err)
			}
		}
		return state.graph, fmt.Errorf("%w: the pages changed since the graph was built",
			interfaces.ErrWikiLearningGraphPending)
	}
	if state.building(s.now()) {
		return s.await(ctx, kbID, wait)
	}
	buildCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	graph, _, err := s.build(buildCtx, kbID, s.tenantID(ctx, kbID), model, wikiLearningLanguage(ctx, ""))
	switch {
	case err == nil:
		return graph, nil
	case errors.Is(err, interfaces.ErrWikiLearningGraphBusy):
		return s.await(ctx, kbID, wait)
	case buildCtx.Err() != nil:
		// The route could not wait for the build: what the build wrote so far
		// stays with the pages, and the build goes on in the background.
		s.schedule(ctx, s.tenantID(ctx, kbID), kbID, types.LanguageFromContextOrDefault(ctx))
		return nil, fmt.Errorf("%w: %v", interfaces.ErrWikiLearningGraphPending, err)
	}
	return nil, err
}

// builtBefore reports whether a knowledge base's learning graph was ever built
// whole, whatever became of the builds since.
func builtBefore(row *types.WikiLearningGraph) bool {
	return row != nil && row.BuiltAt != nil && row.Fingerprint != ""
}

// await is the graph once a build in flight has brought it up to date, or
// ErrWikiLearningGraphPending when wait ran out first.
func (s *wikiLearningGraphService) await(ctx context.Context, kbID string, wait time.Duration,
) (*mastery.LearningGraph, error) {
	deadline := time.Now().Add(wait)
	ticker := time.NewTicker(wikiLearningPollInterval)
	defer ticker.Stop()
	for {
		state, err := s.load(ctx, kbID)
		if err != nil {
			return nil, err
		}
		if state.current() {
			return state.graph, nil
		}
		if !state.building(s.now()) {
			if state.row != nil && state.row.Status == types.WikiLearningGraphFailed {
				return nil, fmt.Errorf("the learning graph could not be built: %s", state.row.Error)
			}
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
	return nil, interfaces.ErrWikiLearningGraphPending
}

// tenantID is the tenant a knowledge base belongs to, as the request knows it
// or the base says.
func (s *wikiLearningGraphService) tenantID(ctx context.Context, kbID string) uint64 {
	if tenantID, ok := types.TenantIDFromContext(ctx); ok {
		return tenantID
	}
	if s.kb == nil {
		return 0
	}
	base, err := s.kb.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil || base == nil {
		return 0
	}
	return base.TenantID
}

// build brings a knowledge base's learning graph up to date with its pages:
// what each page worth learning from teaches is read onto the page, the
// relations between those pages are labelled and stored, and the row of the
// graph says what it was built from. A build already running for the same base
// is refused, and a graph that is already current is returned as it is.
func (s *wikiLearningGraphService) build(ctx context.Context, kbID string, tenantID uint64,
	model chat.Chat, language string,
) (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
	release, ok := s.acquire(ctx, kbID)
	if !ok {
		return nil, nil, interfaces.ErrWikiLearningGraphBusy
	}
	defer release()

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
	createdAt := s.now()
	if previous != nil {
		createdAt = previous.CreatedAt
	}
	if err := s.graphs.SaveGraph(ctx, &types.WikiLearningGraph{
		KnowledgeBaseID: kbID, TenantID: tenantID, Status: types.WikiLearningGraphBuilding,
		Fingerprint: fingerprintOf(previous), CreatedAt: createdAt, UpdatedAt: s.now(),
	}); err != nil {
		return nil, nil, err
	}
	gaveUp := func(cause error) (*mastery.LearningGraph, *types.WikiLearningGraphStats, error) {
		s.fail(ctx, kbID, tenantID, createdAt, previous, cause)
		return nil, nil, cause
	}
	// The wiki's own fan-out governs how many calls the build makes at once.
	pageWorkers, relationWorkers := s.parallel(ctx, kbID)
	stats := &types.WikiLearningGraphStats{}
	if err := s.annotate(ctx, kbID, state.rows, model, language, pageWorkers, stats); err != nil {
		return gaveUp(err)
	}
	// The pages are read again with what the calls wrote onto them.
	if state, err = s.load(ctx, kbID); err != nil {
		return gaveUp(err)
	}
	relations, err := s.label(ctx, kbID, tenantID, state, model, language, relationWorkers, stats)
	if err != nil {
		return gaveUp(err)
	}
	if err := s.graphs.ReplaceRelations(ctx, tenantID, kbID, relations); err != nil {
		return gaveUp(err)
	}
	if state, err = s.load(ctx, kbID); err != nil {
		return gaveUp(err)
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
	encoded, err := json.Marshal(stats)
	if err != nil {
		return gaveUp(err)
	}
	builtAt := s.now()
	if err := s.graphs.SaveGraph(ctx, &types.WikiLearningGraph{
		KnowledgeBaseID: kbID, TenantID: tenantID, Status: types.WikiLearningGraphReady,
		Fingerprint: state.graph.Fingerprint, Stats: types.JSON(encoded), BuiltAt: &builtAt,
		CreatedAt: createdAt, UpdatedAt: builtAt,
	}); err != nil {
		return gaveUp(err)
	}
	logger.Infof(ctx,
		"[Mastery] the learning graph of knowledge base %s was built: pages=%d teachable=%d ideas=%d "+
			"relations=%d requires=%d cycles_broken=%d calls=%d",
		kbID, stats.Pages, stats.Teachable, stats.Ideas, stats.Relations, stats.Requires,
		stats.CyclesBroken, stats.Calls)
	return state.graph, stats, nil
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
// that did not take. workers is how many calls are made at once.
func (s *wikiLearningGraphService) annotate(ctx context.Context, kbID string, rows []*types.WikiPage,
	model chat.Chat, language string, workers int, stats *types.WikiLearningGraphStats,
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
	inParallel(len(triage), workers, func(index int) {
		if ctx.Err() != nil {
			return
		}
		shown := make([]mastery.TriagePage, 0, len(triage[index]))
		for _, row := range triage[index] {
			shown = append(shown, mastery.TriagePage{Slug: row.Slug, Title: row.Title, Summary: row.Summary})
		}
		calls.Add(1)
		reply, err := s.ask(ctx, model, wikiLearningAnnotationTokens,
			mastery.TeachablePrompt(language, shown))
		if err != nil {
			failed.Add(1)
			logger.Warnf(ctx, "[Mastery] the pages that can be learned of knowledge base %s could not be "+
				"sorted (%d pages): %v", kbID, len(shown), err)
			return
		}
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
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	inParallel(len(pending), workers, func(index int) {
		row := pending[index]
		if ctx.Err() != nil {
			return
		}
		calls.Add(1)
		annotation, err := s.readAnnotation(ctx, model, language, row)
		if err == nil {
			err = s.writeLearning(ctx, kbID, row, *annotation)
		}
		if err != nil {
			if ctx.Err() == nil {
				failed.Add(1)
				logger.Warnf(ctx, "[Mastery] what wiki page %s teaches could not be read: %v", row.Slug, err)
			}
			return
		}
		mu.Lock()
		stats.Annotated++
		mu.Unlock()
	})
	stats.Calls = int(calls.Load())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if attempted := calls.Load(); attempted > 0 && failed.Load()*2 > attempted {
		return fmt.Errorf("%w: %d of %d calls failed", errWikiLearningGraphUnanswered, failed.Load(), attempted)
	}
	// A page whose call failed is read again by the next build: the graph is
	// not current until one answers.
	stats.Missed += int(failed.Load())
	return nil
}

// readAnnotation is what one page teaches, as a model reads it.
func (s *wikiLearningGraphService) readAnnotation(ctx context.Context, model chat.Chat, language string,
	row *types.WikiPage,
) (*types.WikiPageLearning, error) {
	reply, err := s.ask(ctx, model, wikiLearningAnnotationTokens, mastery.PageAnnotationPrompt(language,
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

// label has the relations between the pages that can be learned named: the
// pages are shown to a model in batches, each beside the ones a relation may
// hold with, and what comes back is kept once per edge. workers is how many
// batches are asked at once.
func (s *wikiLearningGraphService) label(ctx context.Context, kbID string, tenantID uint64,
	state *learningState, model chat.Chat, language string, workers int, stats *types.WikiLearningGraphStats,
) ([]*types.WikiPageRelation, error) {
	pages := state.graph.Teachable()
	if len(pages) < 2 {
		return nil, nil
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
	labelled := make([][]mastery.LearningRelation, len(batches))
	var calls, failed atomic.Int64
	inParallel(len(batches), workers, func(index int) {
		if ctx.Err() != nil {
			return
		}
		calls.Add(1)
		reply, err := s.ask(ctx, model, wikiLearningRelationTokens,
			mastery.RelationsPrompt(language, batches[index]))
		if err != nil {
			if ctx.Err() == nil {
				failed.Add(1)
				logger.Warnf(ctx, "[Mastery] the relations of %d wiki pages of knowledge base %s could not "+
					"be read: %v", len(batches[index].Pages), kbID, err)
			}
			return
		}
		labelled[index] = mastery.ReadLearningRelations(reply, known)
	})
	stats.Calls += int(calls.Load())
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if attempted, missed := calls.Load(), failed.Load(); attempted > 0 && missed == attempted {
		return nil, fmt.Errorf("%w: %d of %d calls failed", errWikiLearningGraphUnanswered, missed, attempted)
	}
	// A batch that failed is asked again by the next build: what it was to
	// name is missing until one answers.
	stats.Missed += int(failed.Load())
	// One edge is kept once: of two readings of it, the firmer.
	firmest := map[string]*mastery.LearningRelation{}
	for _, batch := range labelled {
		for _, relation := range batch {
			key := relation.Source + "\x00" + relation.Target + "\x00" + relation.Relation
			if kept := firmest[key]; kept == nil || relation.Weight > kept.Weight {
				relation := relation
				firmest[key] = &relation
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
	return rows, nil
}

// ask is one request of a build: the prompt as a user message, answered with
// the reply's text. A reply that carries no JSON is asked for again with its
// reasoning off, as a reasoning model may spend its budget before its answer.
func (s *wikiLearningGraphService) ask(ctx context.Context, model chat.Chat, tokens int, prompt string,
) (string, error) {
	last := ""
	options := &chat.ChatOptions{Temperature: wikiLearningTemperature, MaxTokens: tokens}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			off := false
			options.Thinking = &off
		}
		reply, err := model.Chat(types.WithLLMCallMetadata(ctx, wikiLearningPurpose, ""),
			[]chat.Message{{Role: "user", Content: prompt}}, options)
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

// Rebuild schedules a build of the graph in the background; a base that
// switched its graph off is refused.
func (s *wikiLearningGraphService) Rebuild(ctx context.Context, kbID string) error {
	on, err := s.learningOn(ctx, kbID)
	if err != nil {
		return err
	}
	if !on {
		return interfaces.ErrWikiLearningGraphOff
	}
	return s.schedule(ctx, s.tenantID(ctx, kbID), kbID, types.LanguageFromContextOrDefault(ctx))
}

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

// EnqueueLearningGraph puts a build of a knowledge base's learning graph on the
// wiki queue for the wiki pool to run. A build already waiting for the same id
// is had rather than an error.
func EnqueueLearningGraph(ctx context.Context, task interfaces.TaskEnqueuer,
	tenantID uint64, kbID, language string,
) error {
	return enqueueLearningGraph(ctx, task, WikiLearningGraphPayload{
		TenantID: tenantID, KnowledgeBaseID: kbID, Language: language,
	}, learningTaskID(kbID, time.Now()), 0)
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

// FollowFinalize schedules a build for the wiki a finalize pass just brought to
// order. A wiki that finished changing is a graph to bring up to date; one
// whose graph is already current is asked nothing.
func (s *wikiLearningGraphService) FollowFinalize(ctx context.Context, payload []byte) {
	var finalize WikiLearningGraphPayload
	if err := json.Unmarshal(payload, &finalize); err != nil || finalize.KnowledgeBaseID == "" {
		return
	}
	if err := s.schedule(ctx, finalize.TenantID, finalize.KnowledgeBaseID, finalize.Language); err != nil {
		logger.Warnf(ctx, "[Mastery] a build of the learning graph of knowledge base %s could not be "+
			"scheduled: %v", finalize.KnowledgeBaseID, err)
	}
}

// Handle is the task a scheduled build runs on: the graph is brought up to
// date with the pages by the model the wiki is kept with, and a build that
// fails is had again, for as long as the task may be retried. A build asked of
// a base that switched its graph off since builds nothing.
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
			return nil
		}
	}
	model, err := s.wikiModel(ctx, payload.KnowledgeBaseID)
	if err != nil {
		return err
	}
	_, _, err = s.build(ctx, payload.KnowledgeBaseID, payload.TenantID, model,
		wikiLearningLanguage(ctx, payload.Language))
	if errors.Is(err, interfaces.ErrWikiLearningGraphBusy) {
		// Another build has the base, and may have read its pages before
		// whatever asked for this one: a build is left waiting for when it is
		// done, and asks nothing if nothing changed since it read.
		if err := enqueueLearningGraph(ctx, s.tasks, payload,
			learningRecheckID(payload.KnowledgeBaseID, s.now()), wikiLearningRecheckDelay); err != nil {
			return fmt.Errorf("wiki learning graph: schedule the build another kept waiting: %w", err)
		}
		return nil
	}
	return err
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

// fingerprintOf is what a row was built from; empty for a graph never built.
func fingerprintOf(row *types.WikiLearningGraph) string {
	if row == nil {
		return ""
	}
	return row.Fingerprint
}
