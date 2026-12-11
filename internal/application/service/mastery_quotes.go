package service

// Where the passages a tutor's reply quotes come from, when no tool of the
// turn returned them: the chunks the conversation has named before, read back
// by id. And what a stored reply — written before a turn cited its own quotes
// — is given as the conversation is read: the same lookup, on what the stored
// turns still hold of the material.

import (
	"context"
	"html"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// quoteReaderOf is how a mastery path reads back the chunks a reply quotes
// that no tool of the turn returned: whole, with the name of the document each
// stands in. Only the tenant's own chunks are read, and only text a learner
// may be shown the place of; one that is gone, or another workspace's, is
// simply not among them, and its quote is marked unlocated.
func quoteReaderOf(chunks interfaces.ChunkService, knowledge interfaces.KnowledgeService) types.MasteryQuoteReader {
	return func(ctx context.Context, ids []string) ([]*types.SearchResult, error) {
		if chunks == nil || len(ids) == 0 {
			return nil, nil
		}
		tenantID, _ := types.TenantIDFromContext(ctx)
		stored, err := chunks.GetRepository().ListChunksByID(ctx, tenantID, ids)
		if err != nil {
			return nil, err
		}
		titles := map[string]*types.Knowledge{}
		var found []*types.SearchResult
		for _, chunk := range stored {
			if chunk == nil || chunk.ID == "" || !chunk.IsEnabled ||
				(chunk.ChunkType != "" && chunk.ChunkType != types.ChunkTypeText) ||
				strings.TrimSpace(chunk.Content) == "" {
				continue
			}
			document := titles[chunk.KnowledgeID]
			if document == nil && knowledge != nil {
				if read, err := knowledge.GetKnowledgeByID(ctx, chunk.KnowledgeID); err == nil {
					document, titles[chunk.KnowledgeID] = read, read
				}
			}
			found = append(found, &types.SearchResult{
				ID: chunk.ID, Content: chunk.Content,
				KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: chunk.KnowledgeBaseID,
				KnowledgeTitle: documentTitle(document), KnowledgeFilename: documentFileName(document),
				ChunkIndex: chunk.ChunkIndex, ChunkType: string(types.ChunkTypeText),
				SourceLocators: chunk.SourceLocators,
			})
		}
		return found, nil
	}
}

// documentFileName is a document's file as the learner uploaded it, "" for
// none.
func documentFileName(document *types.Knowledge) string {
	if document == nil {
		return ""
	}
	return strings.TrimSpace(document.FileName)
}

// CiteStoredQuotes gives every passage of the learner's material that a
// stored tutoring reply quotes its source, for replies written before a turn
// did that itself. Nothing is written back: the reply is read with its quotes
// cited, and read the same way again next time. The material is what the given
// messages hold of it — the chunks their tool results returned, and those
// their citations name — read back by id where a result carried no text.
// Nothing is read for a page whose replies quote nothing bare, and a reply
// with no quote to place is not touched.
func (s *agentService) CiteStoredQuotes(ctx context.Context, messages []*types.Message) {
	newStoredQuoter(s.masteryQuoteReader()).read(ctx, messages)
}

// masteryQuoteReader is where a turn on a mastery path reads back the chunks
// its reply quotes.
func (s *agentService) masteryQuoteReader() types.MasteryQuoteReader {
	return quoteReaderOf(s.chunkService, s.knowledgeService)
}

// storedQuoter places the quotes of the tutoring replies of one reading of a
// conversation, holding across its pages what they name of the material: a
// reply read after the page its source was named in finds it still.
type storedQuoter struct {
	readBack types.MasteryQuoteReader
	material storedMaterial
}

func newStoredQuoter(read types.MasteryQuoteReader) *storedQuoter {
	return &storedQuoter{readBack: read}
}

// read takes what the messages hold of the material, and gives their replies
// the sources of the passages they quote bare. What the tutor itself reads of
// its conversation goes through here too, so that it sees where every quoted
// passage is from, and cites its own the same way.
func (q *storedQuoter) read(ctx context.Context, messages []*types.Message) {
	var bare []*types.Message
	for _, message := range messages {
		if !isStoredTutorReply(message) {
			continue
		}
		q.material.read(message)
		if agent.QuotesUncited(message.Content) {
			bare = append(bare, message)
		}
	}
	if len(bare) == 0 {
		return
	}
	q.material.load(ctx, q.readBack)
	passages := q.material.passages()
	for _, message := range bare {
		before := citedChunks(message.Content)
		text, _ := agent.CiteQuotes(ctx, message.Content, passages, nil, nil)
		if text == message.Content {
			continue
		}
		message.Content = text
		// A chunk the reply cites only now is a source of it that none of its
		// tool results returned: it joins its references for the client.
		for _, citation := range citedChunks(text) {
			chunk := q.material.chunks[citation.chunk]
			if cited(before, citation.chunk) || chunk == nil ||
				referencesChunk(message.KnowledgeReferences, citation.chunk) {
				continue
			}
			message.KnowledgeReferences = append(message.KnowledgeReferences, chunk)
		}
	}
}

// storedMaterial is what the stored messages hold of the learner's material:
// the chunks their tool results returned and their citations named — each with
// the name of the document it stands in, where the conversation gives it — and
// the text of those a result still carries or a read back gave.
type storedMaterial struct {
	chunks map[string]*types.SearchResult // by id, those whose text is held
	titles map[string]string              // chunk id → document title
	order  []string                       // ids in the order first named
}

// read takes what a stored tutoring reply holds of the material: the chunks
// its tool results returned, and those its citations name. Storage strips the
// body of a document read, so many are only named here, and read back later.
func (m *storedMaterial) read(message *types.Message) {
	m.cited(message.Content)
	for _, step := range message.AgentSteps {
		for _, call := range step.ToolCalls {
			if call.Result == nil {
				continue
			}
			m.list(call.Result.Data["results"])
			m.list(call.Result.Data["chunks"])
			m.list(call.Result.Data["chunk_ids"])
		}
	}
}

// cited is the chunks a reply's citations name, each with the document its
// citation calls it.
func (m *storedMaterial) cited(text string) {
	for _, citation := range citedChunks(text) {
		m.name(citation.chunk, citation.document)
	}
}

// list takes the chunks a tool result names: rows of a search or a document
// read, or a list of ids.
func (m *storedMaterial) list(value any) {
	items, _ := value.([]any)
	for _, item := range items {
		switch typed := item.(type) {
		case string:
			m.name(typed, "")
		case map[string]any:
			m.row(typed)
		}
	}
}

// row is a chunk as a stored tool result gives it: its id, the document it
// stands in, and its text where the result still holds it.
func (m *storedMaterial) row(row map[string]any) {
	id := strings.TrimSpace(rowString(row, "chunk_id"))
	if id == "" {
		return
	}
	title := firstNonEmptyString(rowString(row, "knowledge_title"), rowString(row, "knowledge_filename"))
	m.name(id, title)
	content := rowString(row, "content")
	if strings.TrimSpace(content) == "" {
		return
	}
	if m.chunks == nil {
		m.chunks = map[string]*types.SearchResult{}
	}
	if m.chunks[id] == nil {
		m.chunks[id] = &types.SearchResult{
			ID: id, Content: content,
			KnowledgeID:     rowString(row, "knowledge_id"),
			KnowledgeBaseID: firstNonEmptyString(rowString(row, "knowledge_base_id"), rowString(row, "knowledge_base")),
			KnowledgeTitle:  title,
			ChunkIndex:      rowInt(row, "chunk_index"),
			ChunkType:       firstNonEmptyString(rowString(row, "chunk_type"), types.ChunkTypeText),
		}
	}
}

// name is a chunk the conversation names, with the document it stands in.
func (m *storedMaterial) name(id, title string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	if m.titles == nil {
		m.titles = map[string]string{}
	}
	if _, named := m.titles[id]; !named {
		m.order = append(m.order, id)
	}
	if m.titles[id] == "" {
		m.titles[id] = strings.TrimSpace(title)
	}
}

// storedQuoteReadMax bounds the chunks one reading of a conversation reads
// back for its quotes; past it, the latest named are the ones read.
const storedQuoteReadMax = 400

// load reads back the chunks the conversation names whose text nothing of the
// stored replies holds, so their passages can be looked through.
func (m *storedMaterial) load(ctx context.Context, read types.MasteryQuoteReader) {
	if read == nil {
		return
	}
	var ids []string
	for _, id := range m.order {
		if m.chunks[id] == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	if len(ids) > storedQuoteReadMax {
		ids = ids[len(ids)-storedQuoteReadMax:]
	}
	chunks, err := read(ctx, ids)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the stored replies' quotes could not all be read back: %v", err)
		return
	}
	if m.chunks == nil {
		m.chunks = map[string]*types.SearchResult{}
	}
	for _, chunk := range chunks {
		if chunk == nil || chunk.ID == "" || m.chunks[chunk.ID] != nil {
			continue
		}
		if chunk.KnowledgeTitle == "" {
			chunk.KnowledgeTitle = m.titles[chunk.ID]
		}
		m.chunks[chunk.ID] = chunk
	}
}

// passages is the held material, in the order the conversation named it.
func (m *storedMaterial) passages() []agent.QuotePassage {
	var passages []agent.QuotePassage
	for _, id := range m.order {
		if chunk := m.chunks[id]; chunk != nil {
			passages = append(passages, agent.QuotePassageOf(chunk))
		}
	}
	return passages
}

// isStoredTutorReply reports whether message is a reply of the mastery tutor.
func isStoredTutorReply(message *types.Message) bool {
	return message != nil && message.Role == "assistant" && message.AgentID == types.BuiltinMasteryTutorID
}

// referencesChunk reports whether refs already names the chunk.
func referencesChunk(refs types.References, id string) bool {
	for _, ref := range refs {
		if ref != nil && ref.ID == id {
			return true
		}
	}
	return false
}

var (
	storedCitationTagRE = regexp.MustCompile(`(?i)<kb\b[^\n>]*>`)
	storedChunkAttrRE   = regexp.MustCompile(`(?i)\bchunk_id\s*=\s*"([^"]+)"`)
	storedDocAttrRE     = regexp.MustCompile(`(?i)\bdoc\s*=\s*"([^"]*)"`)
)

// storedCitation is a chunk a stored reply cites, as its citation names it.
type storedCitation struct {
	chunk, document string
}

// citedChunks is the chunks text cites, in order. The mark of a quote found
// nowhere names none.
func citedChunks(text string) []storedCitation {
	var citations []storedCitation
	for _, tag := range storedCitationTagRE.FindAllString(text, -1) {
		chunk := storedChunkAttrRE.FindStringSubmatch(tag)
		if len(chunk) != 2 {
			continue
		}
		document := ""
		if named := storedDocAttrRE.FindStringSubmatch(tag); len(named) == 2 {
			document = html.UnescapeString(named[1])
		}
		citations = append(citations, storedCitation{chunk: html.UnescapeString(chunk[1]), document: document})
	}
	return citations
}

// cited reports whether citations names the chunk.
func cited(citations []storedCitation, id string) bool {
	for _, citation := range citations {
		if citation.chunk == id {
			return true
		}
	}
	return false
}

// rowString is a stored tool result row's text field.
func rowString(row map[string]any, key string) string {
	text, _ := row[key].(string)
	return text
}

// rowInt is a stored tool result row's number field: JSON keeps it a float.
func rowInt(row map[string]any, key string) int {
	number, _ := row[key].(float64)
	return int(number)
}
