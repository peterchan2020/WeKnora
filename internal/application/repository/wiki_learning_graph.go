package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type wikiLearningGraphRepository struct {
	db *gorm.DB
}

// NewWikiLearningGraphRepository constructs the GORM-backed implementation.
func NewWikiLearningGraphRepository(db *gorm.DB) interfaces.WikiLearningGraphRepository {
	return &wikiLearningGraphRepository{db: db}
}

// learningPageColumns is what a build and a route read of a page. The wiki's
// own listings are left to select what they need; this is one query for the
// whole base.
var learningPageColumns = []string{
	"id", "knowledge_base_id", "slug", "title", "summary", "page_type", "status",
	"source_refs", "chunk_refs", "out_links", "in_links", "page_metadata", "version", "content",
}

func (r *wikiLearningGraphRepository) ListLearningPages(ctx context.Context, kbID string,
) ([]*types.WikiPage, error) {
	var pages []*types.WikiPage
	err := r.db.WithContext(ctx).
		Select(learningPageColumns).
		Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived).
		Order("slug ASC").
		Find(&pages).Error
	return pages, err
}

func (r *wikiLearningGraphRepository) WikiPageStamp(ctx context.Context, kbID string,
) (types.WikiPageStamp, error) {
	// The live pages are counted, and the last one written is read by its own
	// column: a time read as the pages read theirs, on every engine.
	live := func() *gorm.DB {
		return r.db.WithContext(ctx).Model(&types.WikiPage{}).
			Where("knowledge_base_id = ? AND status <> ?", kbID, types.WikiPageStatusArchived)
	}
	stamp := types.WikiPageStamp{}
	var pages int64
	if err := live().Count(&pages).Error; err != nil {
		return types.WikiPageStamp{}, err
	}
	stamp.Pages = int(pages)
	if pages == 0 {
		return stamp, nil
	}
	var latest types.WikiPage
	if err := live().Select("updated_at").Order("updated_at DESC").Limit(1).Find(&latest).Error; err != nil {
		return types.WikiPageStamp{}, err
	}
	stamp.Written = latest.UpdatedAt
	return stamp, nil
}

func (r *wikiLearningGraphRepository) UpdatePageMetadata(ctx context.Context, kbID, slug string,
	metadata types.JSON,
) error {
	// UpdateColumns leaves updated_at alone: a page annotated is the page it
	// was to whoever reads it, not one edited since.
	return r.db.WithContext(ctx).Model(&types.WikiPage{}).
		Where("knowledge_base_id = ? AND slug = ?", kbID, slug).
		UpdateColumns(map[string]any{"page_metadata": metadata}).Error
}

func (r *wikiLearningGraphRepository) ListChunkPositions(ctx context.Context, ids []string,
) (map[string]types.ChunkPosition, error) {
	positions := map[string]types.ChunkPosition{}
	if len(ids) == 0 {
		return positions, nil
	}
	var rows []types.ChunkPosition
	if err := r.db.WithContext(ctx).Model(&types.Chunk{}).
		Select("id", "knowledge_id", "chunk_index", "start_at").
		Where("id IN ?", ids).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		positions[row.ID] = row
	}
	return positions, nil
}

// ReplaceRelations makes relations the ones a model held for the knowledge
// base, in the place of those a model held before; a person's are left alone.
// An edge is one row, whoever held it to: a relation of the build for an edge
// a person already holds is not written — the person's stands as it is — and
// the build is not refused for reading the edge the same.
func (r *wikiLearningGraphRepository) ReplaceRelations(ctx context.Context, tenantID uint64, kbID string,
	relations []*types.WikiPageRelation,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("knowledge_base_id = ? AND origin = ?", kbID, "llm").
			Delete(&types.WikiPageRelation{}).Error; err != nil {
			return err
		}
		if len(relations) == 0 {
			return nil
		}
		var held []*types.WikiPageRelation
		if err := tx.Select("source_slug", "target_slug", "relation").
			Where("knowledge_base_id = ? AND origin <> ?", kbID, "llm").
			Find(&held).Error; err != nil {
			return err
		}
		taken := make(map[string]bool, len(held))
		for _, relation := range held {
			taken[relationEdge(relation)] = true
		}
		written := make([]*types.WikiPageRelation, 0, len(relations))
		for _, relation := range relations {
			if edge := relationEdge(relation); !taken[edge] {
				taken[edge] = true
				written = append(written, relation)
			}
		}
		if len(written) == 0 {
			return nil
		}
		return tx.CreateInBatches(written, 200).Error
	})
}

// relationEdge names the edge a relation holds: the two pages and the kind of
// relation between them, whichever row holds it.
func relationEdge(relation *types.WikiPageRelation) string {
	return relation.SourceSlug + "\x00" + relation.TargetSlug + "\x00" + relation.Relation
}

func (r *wikiLearningGraphRepository) ListRelations(ctx context.Context, kbID string,
) ([]*types.WikiPageRelation, error) {
	var relations []*types.WikiPageRelation
	err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ? AND status <> ?", kbID, "rejected").
		Order("source_slug ASC, target_slug ASC").
		Find(&relations).Error
	return relations, err
}

func (r *wikiLearningGraphRepository) GetGraph(ctx context.Context, kbID string,
) (*types.WikiLearningGraph, error) {
	var row types.WikiLearningGraph
	err := r.db.WithContext(ctx).Where("knowledge_base_id = ?", kbID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// SaveGraph keeps the row of a graph, whole. What a build counted is never
// missing on the row: the shipped column refuses it, and a build in flight —
// or one that gave up before it counted anything — says "{}" there.
func (r *wikiLearningGraphRepository) SaveGraph(ctx context.Context, graph *types.WikiLearningGraph) error {
	if len(graph.Stats) == 0 {
		graph.Stats = types.JSON("{}")
	}
	return r.db.WithContext(ctx).Save(graph).Error
}

func (r *wikiLearningGraphRepository) ListLearningBatches(ctx context.Context, kbID string,
) ([]*types.WikiLearningBatch, error) {
	var batches []*types.WikiLearningBatch
	err := r.db.WithContext(ctx).Where("knowledge_base_id = ?", kbID).Find(&batches).Error
	return batches, err
}

// SaveLearningBatch upserts a relation call by its key, so that two workers of
// one build never write the same row at once and a call made again replaces
// what its last attempt said.
func (r *wikiLearningGraphRepository) SaveLearningBatch(ctx context.Context, batch *types.WikiLearningBatch,
) error {
	if len(batch.Pages) == 0 {
		batch.Pages = types.JSON("[]")
	}
	if len(batch.Candidates) == 0 {
		batch.Candidates = types.JSON("[]")
	}
	if len(batch.Relations) == 0 {
		batch.Relations = types.JSON("[]")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "knowledge_base_id"}, {Name: "batch_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"tenant_id", "pages", "candidates", "relations",
			"answered", "calls", "updated_at"}),
	}).Create(batch).Error
}

func (r *wikiLearningGraphRepository) DeleteLearningBatches(ctx context.Context, kbID string, keys []string,
) error {
	if len(keys) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("knowledge_base_id = ? AND batch_key IN ?", kbID, keys).
		Delete(&types.WikiLearningBatch{}).Error
}

func (r *wikiLearningGraphRepository) DeleteByKnowledgeBaseID(ctx context.Context, tenantID uint64,
	kbID string,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("knowledge_base_id = ?", kbID).
			Delete(&types.WikiLearningBatch{}).Error; err != nil {
			return err
		}
		if err := tx.Where("knowledge_base_id = ?", kbID).
			Delete(&types.WikiPageRelation{}).Error; err != nil {
			return err
		}
		return tx.Where("knowledge_base_id = ?", kbID).
			Delete(&types.WikiLearningGraph{}).Error
	})
}
