package service

// The quotes of a tutor's stored replies are given their sources as the
// conversation is read — for the learner, and for the tutor reading its own
// conversation. The reported conversation: four replies in a row quoted the
// book four to six times each with no citation at all; others cited after the
// translation instead of on the quoted words; one quoted a passage an earlier
// turn had read.

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	stagedABI = "The instructions above disabled obsolete API functions since no package installed by " +
		"compiling from sources would link against them at runtime."
	stagedAudit = "Another advantage of a custom built Linux system is security. By compiling the entire " +
		"system from source code, you are empowered to audit everything and apply all the security patches you want."
	stagedUpstream = "The upstream sources may remove old releases, especially when those releases contain serious bugs"
)

// stagedChunk is a chunk of the book as the store holds it.
func stagedChunk(id, content string) *types.Chunk {
	return &types.Chunk{
		ID: id, Content: content, KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1",
		IsEnabled: true, ChunkType: types.ChunkTypeText, ChunkIndex: 3,
	}
}

// searchStep is a stored search whose result still carries the rows' text.
func searchStep(callID string, results ...*types.Chunk) types.AgentStep {
	rows := make([]any, 0, len(results))
	for _, chunk := range results {
		rows = append(rows, map[string]any{
			"chunk_id": chunk.ID, "content": chunk.Content,
			"knowledge_title": "LFS Book", "knowledge_base_id": "kb-1",
		})
	}
	return types.AgentStep{ToolCalls: []types.ToolCall{{
		ID: callID, Name: "search_knowledge",
		Result: &types.ToolResult{Success: true, Data: map[string]any{"results": rows}},
	}}}
}

// readStep is a stored document read: storage keeps the ids of the passages
// and drops their bodies.
func readStep(callID string, ids ...string) types.AgentStep {
	list := make([]any, len(ids))
	for i, id := range ids {
		list[i] = id
	}
	return types.AgentStep{ToolCalls: []types.ToolCall{{
		ID: callID, Name: "read_document",
		Result: &types.ToolResult{Success: true, Data: map[string]any{"chunk_ids": list}},
	}}}
}

// tutorReply is a stored reply of the mastery tutor.
func tutorReply(id, content string, steps ...types.AgentStep) *types.Message {
	return &types.Message{ID: id, Role: "assistant", AgentID: types.BuiltinMasteryTutorID, Content: content,
		AgentSteps: steps, IsCompleted: true}
}

// quoteReader serves the chunks it holds, and keeps what it was asked.
type quoteReader struct {
	chunks []*types.SearchResult
	asked  [][]string
	err    error
}

func (r *quoteReader) read(_ context.Context, ids []string) ([]*types.SearchResult, error) {
	r.asked = append(r.asked, ids)
	if r.err != nil {
		return nil, r.err
	}
	var found []*types.SearchResult
	for _, id := range ids {
		for _, chunk := range r.chunks {
			if chunk.ID == id {
				found = append(found, chunk)
			}
		}
	}
	return found, nil
}

// citedChunk is the tag a chunk of the book is cited with.
func citedChunk(id string) string {
	return `<kb doc="LFS Book" chunk_id="` + id + `" kb_id="kb-1" />`
}

// referenceIDs is the chunks a reply's references name.
func referenceIDs(refs types.References) []string {
	ids := make([]string, len(refs))
	for i, ref := range refs {
		ids[i] = ref.ID
	}
	return ids
}

// The reported replies, as they are read now: a quote is located in the chunk
// its own search returned, in one an earlier reply's read named — read back
// for it — and in one an earlier reply's citation named. A chunk the reply
// cites only now joins its references, as none of its own tool results
// returned it.
func TestCiteStoredQuotesPlacesTheQuotesOfStoredReplies(t *testing.T) {
	earlier := tutorReply("a1", "讲解：\n> "+stagedAudit+"\n\n译文：略。\n\n> "+stagedUpstream+"\n\n译文：略。",
		readStep("call-1", "chunk-audit", "chunk-upstream"))
	later := tutorReply("a2", "讲解：\n> "+stagedAudit+"\n\n译文：略。\n\n> "+stagedABI+"\n\n译文：略。",
		searchStep("call-2", stagedChunk("chunk-abi", stagedABI)))
	later.KnowledgeReferences = types.References{{ID: "chunk-abi"}}
	other := &types.Message{ID: "a3", Role: "assistant", AgentID: "builtin-another", Content: "> " + stagedAudit + "\n"}
	asked := &types.Message{ID: "u3", Role: "user", Content: "> " + stagedAudit + "\n"}
	reader := &quoteReader{chunks: []*types.SearchResult{
		{ID: "chunk-audit", Content: stagedAudit, KnowledgeBaseID: "kb-1", KnowledgeTitle: "LFS Book"},
		{ID: "chunk-upstream", Content: stagedUpstream, KnowledgeBaseID: "kb-1", KnowledgeTitle: "LFS Book"},
	}}

	newStoredQuoter(reader.read).read(tagTargetContext(), []*types.Message{earlier, later, other, asked})

	require.Equal(t, [][]string{{"chunk-audit", "chunk-upstream"}}, reader.asked, "only what no result still holds is read back")
	require.Equal(t, "讲解：\n> "+stagedAudit+" "+citedChunk("chunk-audit")+"\n\n译文：略。\n\n> "+stagedUpstream+" "+
		citedChunk("chunk-upstream")+"\n\n译文：略。", earlier.Content)
	// The passage of the earlier turn, and the one its own search returned.
	require.Equal(t, "讲解：\n> "+stagedAudit+" "+citedChunk("chunk-audit")+"\n\n译文：略。\n\n> "+stagedABI+" "+
		citedChunk("chunk-abi")+"\n\n译文：略。", later.Content)
	require.Equal(t, []string{"chunk-abi", "chunk-audit"}, referenceIDs(later.KnowledgeReferences),
		"the chunk none of the reply's tools returned joins its references")
	require.Equal(t, []string{"chunk-audit", "chunk-upstream"}, referenceIDs(earlier.KnowledgeReferences))

	// Another agent's reply, and the learner's own words, are not the tutor's to cite.
	require.Equal(t, "> "+stagedAudit+"\n", other.Content)
	require.Equal(t, "> "+stagedAudit+"\n", asked.Content)

	// Read again, nothing is asked of the store and nothing is added.
	before := []string{earlier.Content, later.Content}
	newStoredQuoter(reader.read).read(tagTargetContext(), []*types.Message{earlier, later})
	require.Len(t, reader.asked, 1)
	require.Equal(t, before, []string{earlier.Content, later.Content})
}

// A passage none of the conversation's material holds is marked where it
// stands — also when the store cannot be read — and is given its source once
// the conversation holds it.
func TestCiteStoredQuotesMarksAQuoteFoundNowhere(t *testing.T) {
	reply := tutorReply("a1", "讲解：\n> "+stagedAudit+"\n\n译文：略。")

	newStoredQuoter(nil).read(tagTargetContext(), []*types.Message{reply})
	marked := "讲解：\n> " + stagedAudit + " " + modelcontext.UnlocatedCitationTag + "\n\n译文：略。"
	require.Equal(t, marked, reply.Content)

	failing := tutorReply("a1", "讲解：\n> "+stagedAudit+"\n\n译文：略。", readStep("call-1", "chunk-audit"))
	newStoredQuoter((&quoteReader{err: errors.New("the store is down")}).read).read(tagTargetContext(),
		[]*types.Message{failing})
	require.Equal(t, marked, failing.Content)

	// The conversation has since read the passage: reading it again places the quote.
	reply.AgentSteps = types.AgentSteps{searchStep("call-2", stagedChunk("chunk-audit", stagedAudit))}
	newStoredQuoter(nil).read(tagTargetContext(), []*types.Message{reply})
	require.Equal(t, "讲解：\n> "+stagedAudit+" "+citedChunk("chunk-audit")+"\n\n译文：略。", reply.Content)
}

// A conversation whose replies quote nothing bare costs no reading.
func TestCiteStoredQuotesReadsNothingForAConversationWithoutBareQuotes(t *testing.T) {
	cited := tutorReply("a1", "讲解：\n> "+stagedABI+" "+citedChunk("chunk-abi")+"\n", searchStep("call-1"))
	plain := tutorReply("a2", "讲解：宿主、交叉编译、chroot。\n", readStep("call-2", "chunk-audit"))
	reader := &quoteReader{chunks: []*types.SearchResult{{ID: "chunk-audit", Content: stagedAudit}}}

	newStoredQuoter(reader.read).read(tagTargetContext(), []*types.Message{cited, plain})

	require.Empty(t, reader.asked)
	require.Equal(t, "讲解：\n> "+stagedABI+" "+citedChunk("chunk-abi")+"\n", cited.Content)
}

// The tutor reads its own conversation with every quoted passage cited: what
// it quotes again from an earlier reply it sees the source of, and it cites
// its own the same way.
func TestLoadAgentHistoryRepliesWithTheirQuotesCited(t *testing.T) {
	rows := storedTurns(2)
	rows[1].AgentID = types.BuiltinMasteryTutorID
	rows[1].Content = "讲解：\n> " + stagedABI + "\n\n译文：略。"
	rows[1].AgentSteps = types.AgentSteps{searchStep("call-1", stagedChunk("chunk-abi", stagedABI))}
	rows[3].AgentID = types.BuiltinMasteryTutorID
	rows[3].Content = "还是那句话：\n> " + stagedABI + "\n\n译文：略。"

	got, _, err := LoadAgentHistory(context.Background(), &historyRepo{rows: rows}, "s1", unlimitedBudget, false,
		WithQuoteCiter(newStoredQuoter(nil).read))
	require.NoError(t, err)

	replies := 0
	for _, message := range got {
		if message.Role == "assistant" && message.Content != "" {
			replies++
			require.Contains(t, message.Content, "> "+stagedABI+" "+citedChunk("chunk-abi"))
		}
	}
	require.Equal(t, 2, replies)
}

// A quote is read back only as the tenant's own enabled text, with the name
// of the document it stands in; one that is gone is not among those read.
func TestQuoteReaderReadsBackTheTenantsTextChunks(t *testing.T) {
	repo := &quoteChunkRepo{chunks: []*types.Chunk{
		stagedChunk("chunk-audit", stagedAudit),
		{ID: "chunk-off", Content: "disabled", IsEnabled: false},
		{ID: "chunk-image", Content: "caption", IsEnabled: true, ChunkType: types.ChunkTypeImageCaption},
	}}
	knowledge := &quoteKnowledgeService{documents: map[string]*types.Knowledge{
		"doc-1": {Title: "LFS Book", FileName: "lfs.pdf"},
	}}

	found, err := quoteReaderOf(&quoteChunkService{repo: repo}, knowledge)(tagTargetContext(), []string{"chunk-audit", "chunk-off", "chunk-image"})

	require.NoError(t, err)
	require.Equal(t, []string{"chunk-audit", "chunk-off", "chunk-image"}, repo.ids)
	require.Equal(t, uint64(100), repo.tenant, "only the caller's own chunks are read")
	require.Equal(t, []*types.SearchResult{{
		ID: "chunk-audit", Content: stagedAudit, KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1",
		KnowledgeTitle: "LFS Book", KnowledgeFilename: "lfs.pdf", ChunkIndex: 3,
		ChunkType: types.ChunkTypeText,
	}}, found)

	// Without services, nothing is read and nothing fails.
	found, err = quoteReaderOf(nil, nil)(tagTargetContext(), []string{"chunk-audit"})
	require.NoError(t, err)
	require.Empty(t, found)
}

// quoteChunkRepo answers the one query a quote's source is read back with.
type quoteChunkRepo struct {
	interfaces.ChunkRepository
	chunks []*types.Chunk
	ids    []string
	tenant uint64
}

func (r *quoteChunkRepo) ListChunksByID(_ context.Context, tenantID uint64, ids []string) ([]*types.Chunk, error) {
	r.ids, r.tenant = ids, tenantID
	return r.chunks, nil
}

type quoteChunkService struct {
	interfaces.ChunkService
	repo *quoteChunkRepo
}

func (s *quoteChunkService) GetRepository() interfaces.ChunkRepository { return s.repo }

// quoteKnowledgeService names the documents it holds.
type quoteKnowledgeService struct {
	interfaces.KnowledgeService
	documents map[string]*types.Knowledge
}

func (s *quoteKnowledgeService) GetKnowledgeByID(_ context.Context, id string) (*types.Knowledge, error) {
	if document, ok := s.documents[id]; ok {
		return document, nil
	}
	return nil, errors.New("no such document")
}
