package modelcontext

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The mark of a quote found nowhere comes off as it went on, so that the quote
// is looked for again — and a real citation is no mark.
func TestStripUnlocatedCitations(t *testing.T) {
	inline := "> a quoted passage " + UnlocatedCitationTag + "\n"
	require.Equal(t, "> a quoted passage\n", StripUnlocatedCitations(inline))
	below := "> quoted\n> ```\n> ```\n> " + UnlocatedCitationTag + "\n\n译文\n"
	require.Equal(t, "> quoted\n> ```\n> ```\n\n译文\n", StripUnlocatedCitations(below))
	require.Equal(t, "> a quoted passage\r\n", StripUnlocatedCitations("> a quoted passage "+UnlocatedCitationTag+"\r\n"))

	cited := "> passage <kb doc=\"Book\" chunk_id=\"c1\" kb_id=\"kb\" />\n"
	require.Equal(t, cited, StripUnlocatedCitations(cited))
	require.Equal(t, "", StripUnlocatedCitations(""))

	require.True(t, IsUnlocatedCitation(UnlocatedCitationTag))
	require.False(t, IsUnlocatedCitation(`<kb doc="Book" chunk_id="c1" />`))
}

// The registry gives a reply's quotes what the turn read: the text of the
// chunks its tools returned, the ids of every chunk the conversation names,
// and a citation for a chunk the application read back and matched itself.
func TestRegistryGivesAReplysQuotesWhatTheTurnRead(t *testing.T) {
	registry := NewRegistry(true)
	read := registry.RegisterChunk(ChunkReference{
		ChunkID: "c-read", KnowledgeBaseID: "kb", DocumentTitle: "Book", Content: "passage",
	})
	named := registry.RegisterChunk(ChunkReference{ChunkID: "c-named", KnowledgeBaseID: "kb", DocumentTitle: "Book"})
	require.Equal(t, "chunk://1", read)
	require.Equal(t, "chunk://2", named)

	require.True(t, registry.CitationsEnabled())
	require.Equal(t, []ChunkReference{{
		ChunkID: "c-read", KnowledgeBaseID: "kb", DocumentTitle: "Book", Content: "passage",
	}}, registry.EvidenceChunks(), "a chunk named by id alone holds no text")
	require.Equal(t, []string{"c-read", "c-named"}, registry.ChunkIDs(), "in the order they were named")

	require.Equal(t, `<kb doc="Book" chunk_id="c-named" kb_id="kb" />`,
		registry.CiteChunk(ChunkReference{ChunkID: "c-named", KnowledgeBaseID: "kb", DocumentTitle: "Book"}))
	// Named again without its text, a chunk keeps the text already held of it.
	registry.RegisterChunk(ChunkReference{ChunkID: "c-read"})
	require.Equal(t, "passage", registry.EvidenceChunks()[0].Content)
	require.Empty(t, registry.CiteChunk(ChunkReference{}), "no chunk, no citation")

	off := NewRegistry(false)
	require.False(t, off.CitationsEnabled())
	off.RegisterChunk(ChunkReference{ChunkID: "c", Content: "passage"})
	require.Empty(t, off.CiteChunk(ChunkReference{ChunkID: "c"}))
}

// The model never reads a mark back, and a stored reply's public citations
// are folded into the protocol as handles the conversation may name.
func TestMarksAreFoldedAwayForTheModel(t *testing.T) {
	registry := NewRegistry(true)
	text := "讲解\n> passage " + UnlocatedCitationTag + "\n"
	require.Equal(t, "讲解\n> passage \n", registry.sources.CompactPublicCitations(text, false))

	history := "> passage <kb doc=\"Book\" chunk_id=\"chunk-1\" kb_id=\"kb\" />"
	require.Equal(t, `> passage <ref id="chunk://1"/>`, registry.sources.CompactPublicCitations(history, false))
	require.Equal(t, []string{"chunk-1"}, registry.ChunkIDs())
	require.Empty(t, registry.EvidenceChunks(), "a citation of an earlier turn names a chunk; it is no evidence")
}
