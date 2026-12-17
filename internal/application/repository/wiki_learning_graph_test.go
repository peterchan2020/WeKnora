package repository

// The learning graph's repository over its tables: the pages a build reads and
// the metadata it writes back onto them, where a page's chunks stand in the
// material, the relations between pages, and the row that says what the last
// build made of a graph. SQLite always; PostgreSQL when
// WEKNORA_REPOSITORY_TEST_POSTGRES_DSN is set.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

var learningTables = []any{
	&types.WikiPage{}, &types.WikiPageRelation{}, &types.WikiLearningGraph{}, &types.WikiLearningBatch{},
	&types.Chunk{},
}

func learningBackends(t *testing.T, fn func(t *testing.T, db *gorm.DB)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "learning.db")+
			"?_busy_timeout=5000&_journal_mode=WAL"), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, db)
		require.NoError(t, db.AutoMigrate(learningTables...))
		fn(t, db)
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to run against PostgreSQL")
		}
		db, err := gorm.Open(postgres.Open(dsn), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, db)
		require.NoError(t, db.AutoMigrate(learningTables...))
		// One database serves every test: start from no row of this tenant's —
		// a page deleted softly is still a row, and still holds its id.
		for _, table := range []any{&types.Chunk{}, &types.WikiLearningBatch{}, &types.WikiPageRelation{},
			&types.WikiLearningGraph{}, &types.WikiPage{}} {
			require.NoError(t, db.Unscoped().Where("tenant_id = ?", masteryTenant).Delete(table).Error)
		}
		fn(t, db)
	})
}

// learningPage is a live page of the fixture, as a build is shown it.
func learningPage(id, kbID, slug string, stamp time.Time) *types.WikiPage {
	return &types.WikiPage{
		ID: id, TenantID: masteryTenant, KnowledgeBaseID: kbID, Slug: slug, Title: slug,
		PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished, Version: 2,
		Summary: "What " + slug + " is", Content: slug + " 是……",
		SourceRefs: types.StringArray{"k-1|讲义.pdf"}, ChunkRefs: types.StringArray{},
		PageMetadata: types.JSON(`{"category":"linear algebra"}`), CreatedAt: stamp, UpdatedAt: stamp,
	}
}

func learningSlugs(pages []*types.WikiPage) []string {
	slugs := make([]string, 0, len(pages))
	for _, page := range pages {
		slugs = append(slugs, page.Slug)
	}
	return slugs
}

// A build reads the live pages of its base alone — not another base's, not an
// archived one — with everything it reads of each; what it writes onto a page
// is what the next read finds, and nothing else on the page moves.
func TestWikiLearningGraphRepositoryReadsWhatABuildReads(t *testing.T) {
	learningBackends(t, func(t *testing.T, db *gorm.DB) {
		repo := NewWikiLearningGraphRepository(db)
		ctx := context.Background()
		stamp := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		basis := learningPage("p-1", "kb-1", "concept/basis", stamp)
		basis.ChunkRefs = types.StringArray{"c-2", "c-1"}
		basis.OutLinks = types.StringArray{"concept/vectors"}
		pages := []*types.WikiPage{
			basis, learningPage("p-2", "kb-1", "concept/vectors", stamp),
			learningPage("p-3", "kb-1", "concept/retired", stamp),
			learningPage("p-4", "kb-2", "concept/elsewhere", stamp),
		}
		pages[2].Status = types.WikiPageStatusArchived
		require.NoError(t, db.Create(&pages).Error)

		rows, err := repo.ListLearningPages(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, []string{"concept/basis", "concept/vectors"}, learningSlugs(rows))
		require.Equal(t, types.WikiPage{
			ID: "p-1", KnowledgeBaseID: "kb-1", Slug: "concept/basis",
			Title: "concept/basis", PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
			Version: 2, Summary: "What concept/basis is", Content: "concept/basis 是……",
			SourceRefs: types.StringArray{"k-1|讲义.pdf"}, ChunkRefs: types.StringArray{"c-2", "c-1"},
			OutLinks: types.StringArray{"concept/vectors"}, PageMetadata: basis.PageMetadata,
		}, *rows[0])
		// A base with no page is an empty graph, not an error.
		none, err := repo.ListLearningPages(ctx, "kb-none")
		require.NoError(t, err)
		require.Empty(t, none)

		annotated := types.JSON(`{"category":"linear algebra","learning":{"teachable":true,"key_ideas":[],"version":2}}`)
		require.NoError(t, repo.UpdatePageMetadata(ctx, "kb-1", "concept/basis", annotated))
		require.NoError(t, repo.UpdatePageMetadata(ctx, "kb-1", "concept/nowhere", types.JSON(`{}`)),
			"a page that is not there is nothing to fail on")
		rows, err = repo.ListLearningPages(ctx, "kb-1")
		require.NoError(t, err)
		metadata, err := rows[0].PageMetadata.Map()
		require.NoError(t, err)
		require.Equal(t, map[string]any{
			"category": "linear algebra",
			"learning": map[string]any{"teachable": true, "key_ideas": []any{}, "version": float64(2)},
		}, metadata)
		// Annotated, not edited: the page is as it was to whoever else reads it.
		// (The build's own read does not carry the stamps, so ask the row.)
		var stored types.WikiPage
		require.NoError(t, db.Where("slug = ?", "concept/basis").First(&stored).Error)
		require.Equal(t, 2, stored.Version)
		require.True(t, stored.UpdatedAt.Equal(stamp), "annotating a page does not move its updated_at")
		require.Equal(t, types.JSON(`{"category":"linear algebra"}`), rows[1].PageMetadata)
	})
}

// How the live pages of a base stand is what a build tells a wiki changed
// under it by: how many pages its base has — not another base's, and not an
// archived or a deleted one — and when one of them was last written. What a
// build writes onto a page's metadata is no write to the wiki; a page written
// to, or gone, is.
func TestWikiLearningGraphRepositoryStampsTheWiki(t *testing.T) {
	learningBackends(t, func(t *testing.T, db *gorm.DB) {
		repo := NewWikiLearningGraphRepository(db)
		ctx := context.Background()
		early := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
		later := early.Add(3 * time.Hour)
		pages := []*types.WikiPage{
			learningPage("p-1", "kb-1", "concept/basis", early),
			learningPage("p-2", "kb-1", "concept/vectors", later),
			learningPage("p-3", "kb-1", "concept/retired", later.Add(time.Hour)),
			learningPage("p-4", "kb-2", "concept/elsewhere", later.Add(2*time.Hour)),
		}
		pages[2].Status = types.WikiPageStatusArchived
		require.NoError(t, db.Create(&pages).Error)

		none, err := repo.WikiPageStamp(ctx, "kb-none")
		require.NoError(t, err)
		require.Equal(t, types.WikiPageStamp{}, none, "a base with no page reads as written")
		stamp, err := repo.WikiPageStamp(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, 2, stamp.Pages)
		require.True(t, stamp.Written.Equal(later), "the wiki reads as last written at %s, want %s", stamp.Written, later)
		require.True(t, stamp.Same(types.WikiPageStamp{Pages: 2, Written: later.In(time.Local)}),
			"the same instant in another zone is the same wiki")

		// What a build writes onto a page is no write to the wiki.
		annotated := types.JSON(`{"category":"linear algebra","learning":{"teachable":true,"key_ideas":[],"version":2}}`)
		require.NoError(t, repo.UpdatePageMetadata(ctx, "kb-1", "concept/basis", annotated))
		again, err := repo.WikiPageStamp(ctx, "kb-1")
		require.NoError(t, err)
		require.True(t, again.Same(stamp), "a build's own write moved the wiki: %v, then %v", stamp, again)

		// A page written to is.
		require.NoError(t, db.Model(&types.WikiPage{}).Where("id = ?", "p-1").Update("summary", "What a basis spans").Error)
		written, err := repo.WikiPageStamp(ctx, "kb-1")
		require.NoError(t, err)
		require.False(t, written.Same(stamp), "a page written to did not move the wiki")
		require.True(t, written.Written.After(stamp.Written))

		// And a page gone is.
		require.NoError(t, db.Delete(&types.WikiPage{}, "id = ?", "p-2").Error)
		gone, err := repo.WikiPageStamp(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, 1, gone.Pages)
		require.False(t, gone.Same(written))
	})
}

// Where a page stands in the material is read off its chunks: the document
// each is from, and its place in it. A chunk that is gone is not read.
func TestWikiLearningGraphRepositoryListsChunkPositions(t *testing.T) {
	learningBackends(t, func(t *testing.T, db *gorm.DB) {
		repo := NewWikiLearningGraphRepository(db)
		chunks := []*types.Chunk{
			{ID: "c-1", TenantID: masteryTenant, KnowledgeID: "k-2", ChunkIndex: 0, StartAt: 0, IsEnabled: true},
			{ID: "c-2", TenantID: masteryTenant, KnowledgeID: "k-1", ChunkIndex: 5, StartAt: 800, IsEnabled: true},
		}
		require.NoError(t, db.Create(&chunks).Error)

		positions, err := repo.ListChunkPositions(context.Background(), []string{"c-2", "c-gone", "c-1"})
		require.NoError(t, err)
		require.Equal(t, map[string]types.ChunkPosition{
			"c-1": {ID: "c-1", KnowledgeID: "k-2", ChunkIndex: 0, StartAt: 0},
			"c-2": {ID: "c-2", KnowledgeID: "k-1", ChunkIndex: 5, StartAt: 800},
		}, positions)
		// Nothing asked for is nothing read.
		positions, err = repo.ListChunkPositions(context.Background(), nil)
		require.NoError(t, err)
		require.Empty(t, positions)
	})
}

// learningRelation is an edge of the fixture, held by whom origin says.
func learningRelation(id, origin, status, source, target string) *types.WikiPageRelation {
	return &types.WikiPageRelation{
		ID: id, TenantID: masteryTenant, KnowledgeBaseID: "kb-1", SourceSlug: source, TargetSlug: target,
		Relation: "requires", Weight: 0.9, Rationale: source + " needs " + target, Origin: origin, Status: status,
	}
}

// learningRelations are the relations a route reads, by id.
func learningRelations(t *testing.T, repo interface {
	ListRelations(ctx context.Context, kbID string) ([]*types.WikiPageRelation, error)
}, kbID string) []string {
	t.Helper()
	rows, err := repo.ListRelations(context.Background(), kbID)
	require.NoError(t, err)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

// The relations a build labels take the place of the ones a model wrote
// before, and leave a person's alone — on their own edges too: an edge a
// person holds is not written over, and the build is not refused for reading
// it the same. A build that fails on the way leaves what stood. A route reads
// neither a rejected relation nor another base's.
func TestWikiLearningGraphRepositoryReplacesWhatABuildLabelled(t *testing.T) {
	learningBackends(t, func(t *testing.T, db *gorm.DB) {
		repo := NewWikiLearningGraphRepository(db)
		ctx := context.Background()
		kept := learningRelation("r-person", "human", "confirmed", "concept/vectors", "concept/basis")
		require.NoError(t, db.Create([]*types.WikiPageRelation{
			kept,
			learningRelation("r-old", "llm", "proposed", "concept/old-a", "concept/old-b"),
			learningRelation("r-other", "llm", "proposed", "concept/elsewhere", "concept/there"),
		}).Error)
		require.NoError(t, db.Model(&types.WikiPageRelation{}).Where("id = ?", "r-other").
			Update("knowledge_base_id", "kb-2").Error)

		require.NoError(t, repo.ReplaceRelations(ctx, masteryTenant, "kb-1", []*types.WikiPageRelation{
			learningRelation("r-z", "llm", "proposed", "concept/vectors", "concept/span"),
			// The edge a person holds, read again — twice over in this build.
			learningRelation("r-a", "llm", "proposed", "concept/vectors", "concept/basis"),
			learningRelation("r-a2", "llm", "proposed", "concept/vectors", "concept/basis"),
			learningRelation("r-no", "llm", "rejected", "concept/vectors", "concept/wrong"),
		}))
		require.Equal(t, []string{"r-person", "r-z"}, learningRelations(t, repo, "kb-1"),
			"a person's relation stands alone on its edge, a rejected one is not read, and the rest are in edge order")
		person, err := repo.ListRelations(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, "confirmed", person[0].Status, "the person's word is the one that stands on its edge")

		// A build that fails after the old relations are gone puts them back.
		failing := []*types.WikiPageRelation{
			{TenantID: masteryTenant, KnowledgeBaseID: "kb-1", SourceSlug: "concept/x", TargetSlug: "concept/y"},
			{TenantID: masteryTenant, KnowledgeBaseID: "kb-1", SourceSlug: "concept/x", TargetSlug: "concept/z"},
		}
		require.Error(t, repo.ReplaceRelations(ctx, masteryTenant, "kb-1", failing),
			"two relations cannot share a primary key")
		require.Equal(t, []string{"r-person", "r-z"}, learningRelations(t, repo, "kb-1"))

		// A build that labelled nothing leaves only what a person held.
		require.NoError(t, repo.ReplaceRelations(ctx, masteryTenant, "kb-1", nil))
		require.Equal(t, []string{"r-person"}, learningRelations(t, repo, "kb-1"))
		require.Equal(t, []string{"r-other"}, learningRelations(t, repo, "kb-2"),
			"another base's relations are not this build's to replace")
	})
}

// The row of a graph says what the last build made of it, whole; before any,
// there is none. Deleting a base's graph takes its relations with it, whoever
// held them, and nothing of another base's.
func TestWikiLearningGraphRepositoryKeepsTheGraphRow(t *testing.T) {
	learningBackends(t, func(t *testing.T, db *gorm.DB) {
		repo := NewWikiLearningGraphRepository(db)
		ctx := context.Background()
		built := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
		row, err := repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Nil(t, row, "a graph never built has no row")

		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-1", TenantID: masteryTenant, Status: types.WikiLearningGraphBuilding,
			CreatedAt: built, UpdatedAt: built,
		}))
		inFlight, err := repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphBuilding, inFlight.Status)
		counted, err := inFlight.Stats.Map()
		require.NoError(t, err)
		require.Empty(t, counted, "a build in flight has counted nothing yet, and says so rather than going missing")
		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-1", TenantID: masteryTenant, Status: types.WikiLearningGraphReady,
			Fingerprint: "abc123", Stats: types.JSON(`{"pages":5,"requires":4}`), BuiltAt: &built,
			CreatedAt: built, UpdatedAt: built,
		}))
		row, err = repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphReady, row.Status)
		require.Equal(t, "abc123", row.Fingerprint)
		require.Equal(t, uint64(masteryTenant), row.TenantID)
		stats, err := row.Stats.Map()
		require.NoError(t, err)
		require.Equal(t, map[string]any{"pages": float64(5), "requires": float64(4)}, stats)
		require.NotNil(t, row.BuiltAt)
		require.True(t, row.BuiltAt.Equal(built))
		require.True(t, row.CreatedAt.Equal(built), "the row is the one that was first written, not a new one")
		var count int64
		require.NoError(t, db.Model(&types.WikiLearningGraph{}).Where("knowledge_base_id = ?", "kb-1").
			Count(&count).Error)
		require.EqualValues(t, 1, count, "saving again replaces the row")

		// A graph built before is built again: the row that says so replaces the
		// one that stood, and is kept.
		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-1", TenantID: masteryTenant, Status: types.WikiLearningGraphBuilding,
			Fingerprint: "abc123", CreatedAt: built, UpdatedAt: built.Add(time.Minute),
		}))
		row, err = repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphBuilding, row.Status)
		counted, err = row.Stats.Map()
		require.NoError(t, err)
		require.Empty(t, counted, "a build in flight has counted nothing yet, and says so rather than going missing")

		require.NoError(t, db.Create([]*types.WikiPageRelation{
			learningRelation("r-llm", "llm", "proposed", "concept/vectors", "concept/basis"),
			learningRelation("r-person", "human", "confirmed", "concept/span", "concept/basis"),
		}).Error)
		require.NoError(t, db.Create(learningRelation("r-other", "llm", "proposed", "a", "b")).Error)
		require.NoError(t, db.Model(&types.WikiPageRelation{}).Where("id = ?", "r-other").
			Update("knowledge_base_id", "kb-2").Error)
		require.NoError(t, repo.DeleteByKnowledgeBaseID(ctx, masteryTenant, "kb-1"))
		row, err = repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Nil(t, row)
		require.Empty(t, learningRelations(t, repo, "kb-1"))
		require.Equal(t, []string{"r-other"}, learningRelations(t, repo, "kb-2"))
	})
}

// A deployment runs the repository on the schema the shipped migrations make,
// where the tests above make theirs from the entity — and the two can differ:
// the migrations hold an edge of a wiki to one row, whoever held it to, and
// refuse a graph row that says nothing of what it counted. The repository is
// run on the shipped schema itself: on SQLite always, on a file the migrations
// build for the test; on PostgreSQL when
// WEKNORA_REPOSITORY_TEST_POSTGRES_DSN names the server as a URL
// (postgres://…) and the account may make a database, in one made for the test.
func TestWikiLearningGraphRepositoryOnTheShippedSchema(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	require.NoError(t, err)
	t.Chdir(root)
	onSchema := func(t *testing.T, db *gorm.DB) {
		t.Helper()
		repo := NewWikiLearningGraphRepository(db)
		ctx := context.Background()
		stamp := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

		// The entities' rows go into the shipped tables, and are read back.
		page := learningPage("p-1", "kb-1", "concept/basis", stamp)
		page.ChunkRefs = types.StringArray{"c-1"}
		require.NoError(t, db.Create(page).Error)
		require.NoError(t, db.Create(&types.Chunk{
			ID: "c-1", TenantID: masteryTenant, KnowledgeID: "doc-1", ChunkIndex: 3, IsEnabled: true,
		}).Error)
		pages, err := repo.ListLearningPages(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, []string{"concept/basis"}, learningSlugs(pages))
		// Read as JSON, not as written: PostgreSQL's jsonb sets the spacing.
		require.JSONEq(t, `{"category":"linear algebra"}`, string(pages[0].PageMetadata))
		positions, err := repo.ListChunkPositions(ctx, []string{"c-1"})
		require.NoError(t, err)
		require.Equal(t, map[string]types.ChunkPosition{
			"c-1": {ID: "c-1", KnowledgeID: "doc-1", ChunkIndex: 3},
		}, positions)

		// An edge is one row, whoever held it. A build that reads the edge a
		// person already held says nothing new of it — the person's word stands —
		// and is not refused for it.
		person := learningRelation("r-person", "human", "confirmed", "concept/vectors", "concept/basis")
		require.NoError(t, db.Create(person).Error)
		require.NoError(t, repo.ReplaceRelations(ctx, masteryTenant, "kb-1", []*types.WikiPageRelation{
			learningRelation("r-a", "llm", "proposed", "concept/vectors", "concept/basis"),
			learningRelation("r-z", "llm", "proposed", "concept/span", "concept/basis"),
		}))
		require.Equal(t, []string{"r-z", "r-person"}, learningRelations(t, repo, "kb-1"),
			"the build's new edge, then the person's, each once")
		kept, err := repo.ListRelations(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, "confirmed", kept[1].Status, "the person's relation is the one that stands")

		// The row of the graph round-trips through the shipped column types. A
		// build in flight, and one that gave up before it counted anything, have
		// nothing to say of what they counted; the column refuses a missing value,
		// and still takes their rows.
		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-1", TenantID: masteryTenant, Status: types.WikiLearningGraphBuilding,
		}))
		row, err := repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphBuilding, row.Status)
		counted, err := row.Stats.Map()
		require.NoError(t, err)
		require.Empty(t, counted)
		gaveUp := stamp.Add(30 * time.Minute)
		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-2", TenantID: masteryTenant, Status: types.WikiLearningGraphFailed,
			Error: "the model did not answer", ErroredAt: &gaveUp,
		}))
		row, err = repo.GetGraph(ctx, "kb-2")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphFailed, row.Status)
		require.Equal(t, "the model did not answer", row.Error)

		built := stamp.Add(time.Hour)
		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-1", TenantID: masteryTenant, Status: types.WikiLearningGraphReady,
			Fingerprint: "abc123", Stats: types.JSON(`{"pages":5,"requires":4}`), BuiltAt: &built,
		}))
		row, err = repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphReady, row.Status)
		require.Equal(t, uint64(masteryTenant), row.TenantID)
		require.True(t, row.BuiltAt.Equal(built))
		stats, err := row.Stats.Map()
		require.NoError(t, err)
		require.Equal(t, map[string]any{"pages": float64(5), "requires": float64(4)}, stats)

		// A graph built before is built again: the row that stood is replaced.
		require.NoError(t, repo.SaveGraph(ctx, &types.WikiLearningGraph{
			KnowledgeBaseID: "kb-1", TenantID: masteryTenant, Status: types.WikiLearningGraphBuilding,
		}))
		row, err = repo.GetGraph(ctx, "kb-1")
		require.NoError(t, err)
		require.Equal(t, types.WikiLearningGraphBuilding, row.Status)
		counted, err = row.Stats.Map()
		require.NoError(t, err)
		require.Empty(t, counted)
	}

	t.Run("sqlite", func(t *testing.T) {
		// A folder of its own in the system's temp folder, emptied when it can
		// be: the migrator keeps its handle to the file on some systems.
		dir, err := os.MkdirTemp("", "wiki-learning-schema-")
		require.NoError(t, err)
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		path := filepath.Join(dir, "migrated.db")
		require.NoError(t, database.RunMigrationsWithOptions("sqlite3://unused",
			database.MigrationOptions{SQLiteDBPath: path}))
		db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000"), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, db)
		onSchema(t, db)
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to run against PostgreSQL")
		}
		if !strings.Contains(dsn, "://") {
			// The migrator opens the database by a URL; the other tests here
			// also take the key = value form.
			t.Skip("name the database as a URL (postgres://…) for its schema to be built")
		}
		// A database of its own: the other tests make tables in the one named,
		// and the migrations would find them there, made otherwise than they
		// would make them.
		admin, err := gorm.Open(postgres.Open(dsn), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, admin)
		name := fmt.Sprintf("wiki_learning_graph_schema_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Skipf("the account cannot make a database for the schema: %v", err)
		}
		t.Cleanup(func() { require.NoError(t, admin.Exec("DROP DATABASE "+name).Error) })
		named, err := url.Parse(dsn)
		require.NoError(t, err)
		named.Path = "/" + name
		require.NoError(t, database.RunMigrationsWithOptions(named.String(), database.MigrationOptions{}))
		db, err := gorm.Open(postgres.Open(named.String()), masteryConfig())
		require.NoError(t, err)
		masteryClose(t, db)
		onSchema(t, db)
	})
}
