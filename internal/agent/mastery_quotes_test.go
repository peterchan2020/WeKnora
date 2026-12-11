package agent

// Every passage of the material a tutor's reply quotes gets its source. The
// reported conversation: a reply quoted the book three times in a block quote
// and cited once — after the translation — and a quote taken from an earlier
// turn stood bare, because the chunk it came from was not among the turn's
// search results and the citation naming it was dropped.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
)

// Two passages of the book, as a search returned them.
const (
	quotedABI = "The instructions above disabled obsolete API functions since no package installed by " +
		"compiling from sources would link against them at runtime. However, the only known binary-only " +
		"applications that link against these functions require ABI version 1."
	quotedAudit = "Another advantage of a custom built Linux system is security. By compiling the entire " +
		"system from source code, you are empowered to audit everything and apply all the security " +
		"patches you want."
)

// passage is a chunk of the book as a search result names it.
func passage(id, content string) *types.SearchResult {
	return &types.SearchResult{
		ID: id, Content: content, KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1",
		KnowledgeTitle: "LFS Book", ChunkType: types.ChunkTypeText,
	}
}

// citation is the public tag a chunk of the book is cited with.
func citation(id string) string {
	return modelcontext.CitationTag(modelcontext.ChunkReference{
		ChunkID: id, DocumentTitle: "LFS Book", KnowledgeBaseID: "kb-1",
	})
}

// reportedReply is the reply as the model wrote it: the first quote's citation
// named a chunk no search of the turn returned and was dropped, the second's
// stands after the translation instead of on the quoted words.
const reportedReply = "**原文**：\n> By compiling the entire system from source code, you are empowered to audit " +
	"everything and apply all the security patches you want.\n\n**译文**：通过从源代码编译整个系统，你才有能力审计所有内容。\n\n" +
	"**正文里的一个佐证**（出自第 6 章工具链部分）：\n> " + quotedABI + "\n\n**译文**：上面的构建指令禁用了一些过时 API 函数。" +
	"<kb doc=\"LFS Book\" chunk_id=\"chunk-abi\" kb_id=\"kb-1\" />\n\n**讲解**：注意 LFS 的行文假设。\n"

// The citation the reply sets after the translation says where the model read
// the passage: the quote is cited there, on its own words.
func TestCiteQuotesCitesTheQuoteWhereTheReplySaidItWasFrom(t *testing.T) {
	held := []QuotePassage{QuotePassageOf(passage("chunk-abi", quotedABI))}

	text, read := CiteQuotes(context.Background(), reportedReply, held, nil, nil)

	require.Empty(t, read, "nothing was read back")
	require.Contains(t, text, "> "+quotedABI+" "+citation("chunk-abi")+"\n")
	// Still cited where the model put it too: nothing of the reply is removed.
	require.Contains(t, text, "过时 API 函数。<kb doc=\"LFS Book\" chunk_id=\"chunk-abi\" kb_id=\"kb-1\" />")
	// The first quote is in none of what the turn's tools returned.
	require.Contains(t, text, "security patches you want. "+modelcontext.UnlocatedCitationTag)
}

// A quote of a passage an earlier turn read is located in the chunk the
// conversation names, read back for it — and that chunk is returned as a
// source of the reply no tool of the turn returned.
func TestCiteQuotesReadsBackAnEarlierTurnsChunk(t *testing.T) {
	held := []QuotePassage{QuotePassageOf(passage("chunk-abi", quotedABI))}
	var asked [][]string
	readBack := func(_ context.Context, ids []string) ([]*types.SearchResult, error) {
		asked = append(asked, ids)
		return []*types.SearchResult{passage("chunk-audit", quotedAudit)}, nil
	}

	text, cited := CiteQuotes(context.Background(), reportedReply, held, []string{"chunk-abi", "chunk-audit"}, readBack)

	// Only what is not held is read back.
	require.Equal(t, [][]string{{"chunk-audit"}}, asked)
	require.Equal(t, []*types.SearchResult{passage("chunk-audit", quotedAudit)}, cited)
	require.Contains(t, text, "security patches you want. "+citation("chunk-audit"))
	require.NotContains(t, text, modelcontext.UnlocatedCitationTag)
}

// A quote whose words are nowhere is marked so, on the quote; the mark is not
// multiplied by another pass, and gives way to a source once one is held.
func TestCiteQuotesMarksAQuoteFoundNowhere(t *testing.T) {
	bare := "讲解：\n> " + quotedAudit + "\n\n译文：略。\n"
	marked, _ := CiteQuotes(context.Background(), bare, nil, nil, nil)
	require.Equal(t, "讲解：\n> "+quotedAudit+" "+modelcontext.UnlocatedCitationTag+"\n\n译文：略。\n", marked)
	require.True(t, QuotesUncited(marked), "a marked quote is still one to place")

	again, _ := CiteQuotes(context.Background(), marked, nil, nil, nil)
	require.Equal(t, marked, again, "a second pass adds no second mark")

	placed, _ := CiteQuotes(context.Background(), marked,
		[]QuotePassage{QuotePassageOf(passage("chunk-audit", quotedAudit))}, nil, nil)
	require.Equal(t, "讲解：\n> "+quotedAudit+" "+citation("chunk-audit")+"\n\n译文：略。\n", placed)
	require.False(t, QuotesUncited(placed))
}

// What already has a source standing with it is left as it is.
func TestCiteQuotesLeavesACitedQuoteAlone(t *testing.T) {
	reply := "原文：\n> " + quotedABI + " " + citation("chunk-abi") + "\n\n" +
		"原文：\n> " + quotedABI + " [[concept/toolchain]]\n\n" +
		"原文（[[concept/toolchain]]）：\n> " + quotedABI + "\n\n" +
		"> " + quotedABI + "\n" + citation("chunk-abi") + "\n"
	text, _ := CiteQuotes(context.Background(), reply,
		[]QuotePassage{QuotePassageOf(passage("chunk-abi", quotedABI))}, nil, nil)
	require.Equal(t, reply, text)
	require.False(t, QuotesUncited(reply))
}

// Lines inside a code block are not quoted prose, a quote of a few characters
// places nothing, and a reply without a quote is returned as it is.
func TestCiteQuotesSkipsWhatIsNoPassageToPlace(t *testing.T) {
	code := "命令如下：\n```bash\n> cd $LFS\n> make\n```\n"
	text, _ := CiteQuotes(context.Background(), code, []QuotePassage{QuotePassageOf(passage("c", "cd $LFS make"))}, nil, nil)
	require.Equal(t, code, text)

	short := "> chroot\n"
	text, _ = CiteQuotes(context.Background(), short, nil, nil, nil)
	require.Equal(t, short, text)

	plain := "讲解：宿主、交叉编译、chroot。\n"
	text, _ = CiteQuotes(context.Background(), plain, nil, nil, nil)
	require.Equal(t, plain, text)
}

// A quoted passage that ends in a code block gets its source on a line of its
// own, below, where it closes no fence.
func TestCiteQuotesCitesBelowAQuotedCodeBlock(t *testing.T) {
	reply := "> " + quotedABI + "\n> ```bash\n> make install\n> ```\n\n译文：略。\n"
	text, _ := CiteQuotes(context.Background(), reply,
		[]QuotePassage{QuotePassageOf(passage("chunk-abi", quotedABI))}, nil, nil)
	require.Equal(t, "> "+quotedABI+"\n> ```bash\n> make install\n> ```\n> "+citation("chunk-abi")+"\n\n译文：略。\n", text)
	require.False(t, QuotesUncited(text))
}

// A quote the model set in markup is looked for by its own words.
func TestCiteQuotesSeesThroughTheMarkup(t *testing.T) {
	reply := "> By **compiling the entire system** from [source code](https://example.com), you are empowered to audit everything."
	text, _ := CiteQuotes(context.Background(), reply,
		[]QuotePassage{QuotePassageOf(passage("chunk-audit", quotedAudit))}, nil, nil)
	require.Contains(t, text, citation("chunk-audit"))
}

// searchRound is a search_knowledge call.
func searchRound(callID string) mockResponse {
	args, _ := json.Marshal(map[string]any{"query": "why build from source", "limit": 8})
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer,
		ToolCalls: []types.LLMToolCall{{ID: callID, Type: "function",
			Function: types.FunctionCall{Name: agenttools.ToolSearchKnowledge, Arguments: string(args)}}},
		Done: true, FinishReason: "tool_calls",
	}}}
}

// registerTutorSearch offers the tools that make an engine a tutor, with a
// search that returns the given chunks.
func registerTutorSearch(engine *AgentEngine, results ...*types.SearchResult) {
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolMasteryStatus, "", json.RawMessage(`{"type":"object"}`)),
		run:      func(context.Context) *types.ToolResult { return &types.ToolResult{Success: true} },
	})
	rows := make([]any, 0, len(results))
	for _, result := range results {
		rows = append(rows, map[string]any{
			"chunk_id": result.ID, "content": result.Content, "chunk_index": result.ChunkIndex,
			"chunk_type": result.ChunkType, "knowledge_id": result.KnowledgeID,
			"knowledge_base_id": result.KnowledgeBaseID, "knowledge_title": result.KnowledgeTitle,
		})
	}
	engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: agenttools.NewBaseTool(agenttools.ToolSearchKnowledge, "", json.RawMessage(`{"type":"object"}`)),
		run: func(context.Context) *types.ToolResult {
			return &types.ToolResult{Success: true, Output: "found",
				Data: map[string]any{"display_type": "search_results", "results": rows}}
		},
	})
}

// turnEvents is what a run told the event bus as it ended.
type turnEvents struct {
	order      []event.EventType
	references []event.AgentReferencesData
	completed  event.AgentCompleteData
}

// watch subscribes to the references and the completion a run emits.
func (watched *turnEvents) watch(bus *event.EventBus) {
	bus.On(event.EventAgentReferences, func(_ context.Context, evt event.Event) error {
		watched.order = append(watched.order, evt.Type)
		watched.references = append(watched.references, evt.Data.(event.AgentReferencesData))
		return nil
	})
	bus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		watched.order = append(watched.order, evt.Type)
		watched.completed = evt.Data.(event.AgentCompleteData)
		return nil
	})
}

// The reported turn, as the engine now runs it: the reply quotes what the
// search returned and one passage from an earlier turn. As the turn ends,
// every quote carries its source, in what is stored and in what the client
// last receives, and the chunk read back reaches the client as a reference.
func TestTurnEndsWithEveryQuoteCited(t *testing.T) {
	// The reply as the model writes it through the protocol: the second
	// quote's citation names the handle the search gave its chunk (the chunk
	// of the earlier turn's reply was named first, and holds the first handle).
	reply := strings.Replace(reportedReply,
		`<kb doc="LFS Book" chunk_id="chunk-abi" kb_id="kb-1" />`, `<ref id="chunk://2"/>`, 1)
	model := &mockChat{responses: []mockResponse{
		searchRound("call-1"),
		textRound(reply),
	}}
	engine := newTestEngine(t, model)
	registerTutorSearch(engine, passage("chunk-abi", quotedABI))
	var read [][]string
	engine.SetMasteryQuoteReader(func(_ context.Context, ids []string) ([]*types.SearchResult, error) {
		read = append(read, ids)
		return []*types.SearchResult{passage("chunk-audit", quotedAudit)}, nil
	})
	// The earlier turn's reply cited the chunk its search returned.
	engine.modelContext.RegisterChunk(modelcontext.ChunkReference{ChunkID: "chunk-audit"})
	var watched turnEvents
	watched.watch(engine.eventBus)

	state, err := engine.Execute(context.Background(), "sess-1", "msg-1", "继续讲", emptyMessages())
	require.NoError(t, err)
	require.Equal(t, [][]string{{"chunk-audit"}}, read, "the quote no tool of the turn returned is read back")
	require.Equal(t, "chunk://2", engine.modelContext.ChunkHandle("chunk-abi"))

	for _, text := range []string{state.FinalAnswer, watched.completed.FinalAnswer} {
		require.Contains(t, text, "> "+quotedABI+" "+citation("chunk-abi"))
		// Where the model set it as well, the protocol's own tag.
		require.Contains(t, text, "过时 API 函数。"+citation("chunk-abi"))
		require.Contains(t, text, "security patches you want. "+citation("chunk-audit"))
		require.NotContains(t, text, modelcontext.UnlocatedCitationTag)
	}
	require.True(t, chunkReferenced(state.KnowledgeRefs, "chunk-audit"), "the read-back chunk is a source of the reply")
	// The references reach the client before the reply that cites them completes.
	require.Equal(t, []event.EventType{event.EventAgentReferences, event.EventAgentComplete}, watched.order)
	require.Equal(t, []event.AgentReferencesData{{References: []*types.SearchResult{passage("chunk-audit", quotedAudit)}}},
		watched.references)
}

// A quote found nowhere is marked in the stored reply; a tutor with citations
// switched off writes its reply as the model wrote it. (The engine closes a
// reply on its last line, without the newline.)
func TestTurnMarksAQuoteFoundNowhereAndRespectsCitationsOff(t *testing.T) {
	reply := "讲解：\n> " + quotedAudit + "\n\n译文：略。\n"

	marking := newTestEngine(t, &mockChat{responses: []mockResponse{textRound(reply)}})
	registerTutorSearch(marking)
	state, err := marking.Execute(context.Background(), "sess-1", "msg-1", "继续讲", emptyMessages())
	require.NoError(t, err)
	require.Equal(t, "讲解：\n> "+quotedAudit+" "+modelcontext.UnlocatedCitationTag+"\n\n译文：略。", state.FinalAnswer)

	plain := newTestEngine(t, &mockChat{responses: []mockResponse{textRound(reply)}}, withCitationsEnabled(false))
	registerTutorSearch(plain)
	state, err = plain.Execute(context.Background(), "sess-1", "msg-1", "继续讲", emptyMessages())
	require.NoError(t, err)
	require.Equal(t, strings.TrimSuffix(reply, "\n"), state.FinalAnswer)
}

// An agent that is no tutor writes its reply as the model wrote it.
func TestOtherAgentsQuotesAreLeftToTheModel(t *testing.T) {
	engine := newTestEngine(t, &mockChat{responses: []mockResponse{textRound("讲解：\n> " + quotedAudit + "\n")}})
	state := &types.AgentState{FinalAnswer: "讲解：\n> " + quotedAudit + "\n"}
	require.Nil(t, engine.citeMasteryQuotes(context.Background(), state))
	require.Equal(t, "讲解：\n> "+quotedAudit+"\n", state.FinalAnswer)
}

// A quote is located by the words it shares with a passage up to where the
// passage was cut, and not by too few of them.
func TestQuoteIsLocatedByEnoughOfItsWords(t *testing.T) {
	whole := mastery.NewQuote(quotedAudit)
	cut := mastery.TextSkeleton(quotedAudit[:len(quotedAudit)-60])
	require.True(t, whole.Holds(whole.LocateIn(cut)))
	require.False(t, whole.Holds(whole.LocateIn(mastery.TextSkeleton(strings.Repeat("x", 200)))))
	require.Equal(t, "bycompilingtheentiresystem", mastery.TextSkeleton("By **compiling** the entire system."))
}
