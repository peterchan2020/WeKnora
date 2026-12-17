package types

import (
	"time"
)

// The statuses a knowledge base's learning graph is kept in.
const (
	// WikiLearningGraphBuilding is a graph a build is making.
	WikiLearningGraphBuilding = "building"
	// WikiLearningGraphReady is a graph built from the pages as they stand.
	WikiLearningGraphReady = "ready"
	// WikiLearningGraphFailed is a graph a build gave up on; Error says why.
	WikiLearningGraphFailed = "failed"
)

// WikiPageRelation is one labelled edge between two pages of a knowledge
// base's wiki. A relation reads source → target: a "requires" relation says
// source cannot be learned before target is. An edge — the two pages and the
// kind of relation — is one row, whoever held it to.
type WikiPageRelation struct {
	ID              string  `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID        uint64  `json:"tenant_id" gorm:"index"`
	KnowledgeBaseID string  `json:"knowledge_base_id" gorm:"type:varchar(36);uniqueIndex:idx_wiki_page_relations_edge"`
	SourceSlug      string  `json:"source_slug" gorm:"type:varchar(255);uniqueIndex:idx_wiki_page_relations_edge"`
	TargetSlug      string  `json:"target_slug" gorm:"type:varchar(255);uniqueIndex:idx_wiki_page_relations_edge"`
	Relation        string  `json:"relation" gorm:"type:varchar(32);uniqueIndex:idx_wiki_page_relations_edge"`
	Weight          float64 `json:"weight" gorm:"not null;default:0"`
	Rationale       string  `json:"rationale" gorm:"type:text"`
	// Origin says who held the relation to: a model, or a person.
	Origin string `json:"origin" gorm:"type:varchar(16);default:'llm'"`
	// Status is proposed until a person confirms it.
	Status        string    `json:"status" gorm:"type:varchar(16);default:'proposed'"`
	SourceVersion int       `json:"source_version" gorm:"not null;default:0"`
	TargetVersion int       `json:"target_version" gorm:"not null;default:0"`
	CreatedAt     time.Time `json:"created_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
	UpdatedAt     time.Time `json:"updated_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
}

// TableName specifies the database table name.
func (WikiPageRelation) TableName() string { return "wiki_page_relations" }

// WikiLearningGraph is what a knowledge base's learning graph was last built
// as. The graph itself is where the pages keep it — the ideas a page teaches
// in its metadata, the relations in wiki_page_relations — and this row says
// whether that is up to date with the pages.
type WikiLearningGraph struct {
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);primaryKey"`
	TenantID        uint64 `json:"tenant_id" gorm:"not null"`
	Status          string `json:"status" gorm:"type:varchar(16);not null;default:''"`
	// Fingerprint is what the graph was built from: a page added, rewritten or
	// annotated since is a graph to build again.
	Fingerprint string `json:"fingerprint" gorm:"type:varchar(64);not null;default:''"`
	// Stats is what the build read and wrote, as JSON — "{}" until anything was.
	Stats     JSON       `json:"stats" gorm:"type:json;not null;default:'{}'"`
	Error     string     `json:"error,omitempty" gorm:"type:text"`
	BuiltAt   *time.Time `json:"built_at,omitempty"`
	ErroredAt *time.Time `json:"errored_at,omitempty"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
	UpdatedAt time.Time  `json:"updated_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
}

// TableName specifies the database table name.
func (WikiLearningGraph) TableName() string { return "wiki_learning_graphs" }

// WikiPageStamp is how the live pages of a knowledge base's wiki stand: how
// many there are, and when one of them was last written. A build reads it when
// it starts and again while it runs, and knows by it that the wiki changed
// under it. What a build itself writes onto a page's metadata is no write to
// the wiki: it leaves the page's time stamp alone.
type WikiPageStamp struct {
	Pages int
	// Written is when a page was last written; the zero time for a wiki that
	// holds no page.
	Written time.Time
}

// Same says whether the wiki stands as it did when the stamp was taken.
func (stamp WikiPageStamp) Same(as WikiPageStamp) bool {
	return stamp.Pages == as.Pages && stamp.Written.Equal(as.Written)
}

// WikiLearningBatch is one relation call of a build, kept as it is answered: a
// build cut short — by its task's deadline, or by a model that stopped
// answering — then goes on from where it stopped instead of asking everything
// again. Key is what the call was shown — the same pages, saying the same
// things, asked about the same pairs — so a call a build made before stands
// for as long as what it was shown has not changed.
type WikiLearningBatch struct {
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);primaryKey"`
	Key             string `json:"key" gorm:"column:batch_key;type:varchar(64);primaryKey"`
	TenantID        uint64 `json:"tenant_id" gorm:"not null"`
	// Pages are the slugs the call is shown, Candidates the pairs it is asked
	// about, and Relations what it answered — empty until it has.
	Pages      JSON `json:"pages" gorm:"type:json;not null;default:'[]'"`
	Candidates JSON `json:"candidates" gorm:"type:json;not null;default:'[]'"`
	Relations  JSON `json:"relations" gorm:"type:json;not null;default:'[]'"`
	// Answered says whether the call came back; Calls is how many were made
	// for it, answered or not.
	Answered  bool      `json:"answered" gorm:"not null;default:false"`
	Calls     int       `json:"calls" gorm:"not null;default:0"`
	UpdatedAt time.Time `json:"updated_at" gorm:"not null;default:CURRENT_TIMESTAMP"`
}

// TableName specifies the database table name.
func (WikiLearningBatch) TableName() string { return "wiki_learning_batches" }

// WikiLearningGraphStats is what a build read and wrote.
type WikiLearningGraphStats struct {
	Pages        int `json:"pages"`
	Teachable    int `json:"teachable"`
	Ideas        int `json:"ideas"`
	Relations    int `json:"relations"`
	Requires     int `json:"requires"`
	CyclesBroken int `json:"cycles_broken"`
	Calls        int `json:"calls"`
	Annotated    int `json:"annotated"`
	// Missed is how many of the build's calls failed. What they were to read
	// was left as it was, so the graph is not current until a build reads it.
	Missed int `json:"missed,omitempty"`
	// Progress is how far a build that is still running has got.
	Progress *WikiLearningGraphProgress `json:"progress,omitempty"`
}

// WikiLearningGraphProgress is how far a running build is: which phase it is
// in, and how many of that phase's calls have settled.
type WikiLearningGraphProgress struct {
	// Phase is "pages" while what each page teaches is read onto it, and
	// "relations" while the relations between the pages are labelled.
	Phase string    `json:"phase"`
	Done  int       `json:"done"`
	Total int       `json:"total"`
	At    time.Time `json:"at"`
}

// The phases a build's progress can be in.
const (
	WikiLearningPhasePages     = "pages"
	WikiLearningPhaseRelations = "relations"
)

// WikiPageLearning is what a page teaches, as its metadata keeps it under
// "learning". Version is the page version the ideas were read from.
type WikiPageLearning struct {
	KeyIdeas         []WikiPageIdea `json:"key_ideas"`
	Difficulty       int            `json:"difficulty,omitempty"`
	EstimatedMinutes int            `json:"estimated_minutes,omitempty"`
	PrerequisiteNote string         `json:"prerequisite_note,omitempty"`
	Misconceptions   []string       `json:"misconceptions,omitempty"`
	Teachable        bool           `json:"teachable"`
	Version          int            `json:"version,omitempty"`
}

// WikiPageIdea is one thing a page teaches.
type WikiPageIdea struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary,omitempty"`
	Type    string `json:"type,omitempty"`
}

// ChunkPosition is where a chunk stands in its document: the document it is
// from, and its place in the document's own order.
type ChunkPosition struct {
	ID          string `json:"id" gorm:"column:id"`
	KnowledgeID string `json:"knowledge_id" gorm:"column:knowledge_id"`
	ChunkIndex  int    `json:"chunk_index" gorm:"column:chunk_index"`
	StartAt     int    `json:"start_at" gorm:"column:start_at"`
}

// WikiLearningGraphStatus is how a knowledge base's learning graph stands: the
// state it is in, when it was last built whole, what it holds and — while a
// build runs — how far that build has got. It is what a page that watches a
// build reads again and again, and it carries none of the graph's pages.
type WikiLearningGraphStatus struct {
	KnowledgeBaseID string `json:"knowledge_base_id"`
	// State is "none", "building", "ready", "stale", "failed" or "disabled":
	// stale is a graph built from pages that have changed since, and disabled
	// a base that switched the graph off.
	State       string                  `json:"state"`
	Fingerprint string                  `json:"fingerprint,omitempty"`
	Error       string                  `json:"error,omitempty"`
	BuiltAt     *time.Time              `json:"built_at,omitempty"`
	// UpdatedAt is when the row was last written: for a build that is running,
	// when it last said how far it had got.
	UpdatedAt *time.Time              `json:"updated_at,omitempty"`
	Stats     *WikiLearningGraphStats `json:"stats,omitempty"`
}

// WikiLearningGraphResponse is a knowledge base's learning graph as its API
// reads it: how it stands, and — once built — its pages with the layer each
// stands in and the relations between them.
type WikiLearningGraphResponse struct {
	WikiLearningGraphStatus
	Pages     []WikiLearningPage      `json:"pages"`
	Relations []*WikiPageRelation     `json:"relations"`
}

// WikiLearningPage is one page of a learning graph as its API reads it.
type WikiLearningPage struct {
	Slug     string `json:"slug"`
	Title    string `json:"title"`
	Summary  string `json:"summary,omitempty"`
	PageType string `json:"page_type"`
	Order    int    `json:"order"`
	// Layer is how many generations of prerequisites stand before the page.
	Layer     int  `json:"layer"`
	Teachable bool `json:"teachable"`
	// Requires is how many pages the page needs first.
	Requires int               `json:"requires"`
	Learning *WikiPageLearning `json:"learning,omitempty"`
}
