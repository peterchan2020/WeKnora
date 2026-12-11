package agent

// Every passage of the learner's material a tutor's reply quotes leads back to
// where it stands in the source file.
//
// The tutor's prompt asks for a citation on each quote; a model does not
// always put one there. In the reported conversation three quotes in ten stood
// bare: one had its citation after the translation instead of on the quoted
// words, and two were passages the tutor took from an earlier turn — their
// citation named a chunk no tool of the turn had returned, so the citation
// protocol dropped it, and nothing said so. So the turn does not rely on the
// model: once the reply is written, every quoted passage without a citation is
// looked for by its own words — first in what the turn's tools returned, then
// in the chunks the conversation has named before — and cited where they are
// found. One that is found nowhere is marked so, never left looking sourced
// when it is not.

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mastery"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// quoteLeastRunes is how many characters a quoted passage has to have to
	// be given a source: a shorter one — a label, a sign — places nothing.
	quoteLeastRunes = 8
	// quoteLabelRunes is how long the line above a quote may be and still be
	// its label, whose citation stands for the quote.
	quoteLabelRunes = 40
	// quoteReadMax bounds the chunks one reply has read back for its quotes.
	quoteReadMax = 200
)

// How the reply came by a passage a quote is looked for in. A chunk a tool
// returned this turn is what the model was shown; one read back from storage
// is named by the conversation only — cited earlier, or returned in an earlier
// turn — and is read for the quote's sake.
const (
	QuoteFromTool = iota
	QuoteReadBack
)

var (
	quoteTagRE       = regexp.MustCompile(`(?i)<(?:ref|kb)\b[^>]*>`)
	quoteChunkAttrRE = regexp.MustCompile(`(?i)\bchunk_id\s*=\s*"([^"]+)"`)
	quoteWikiLinkRE  = regexp.MustCompile(`\[\[[^\]]+\]\]`)
	quoteHeadingRE   = regexp.MustCompile(`^ {0,3}#{1,6}\s`)
	quoteFenceRE     = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	quoteImageRE     = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	quoteLinkRE      = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	quoteMarkupRE    = regexp.MustCompile(`<[^>]+>`)
	// quoteLabelEndRE is a label line that ends on a citation: "原文：<ref/>".
	quoteLabelEndRE = regexp.MustCompile(`(?:[：:]|[(（])\s*(?:<(?:ref|kb)\b[^>]*>\s*)+$`)
	// quoteTagStartRE is a line that opens on a citation.
	quoteTagStartRE = regexp.MustCompile(`^\s*(?:<(?:ref|kb)\b[^>]*>\s*)+`)
)

// QuotePassage is a passage of the learner's material as a quote is looked
// for in it.
type QuotePassage struct {
	Ref      modelcontext.ChunkReference
	Skeleton string
	Near     int
}

// QuotePassageOf is a chunk, with the text read of it, as a passage quotes are
// looked for in: one the application read back for their sake.
func QuotePassageOf(chunk *types.SearchResult) QuotePassage {
	return QuotePassage{Ref: passageReference(chunk), Skeleton: mastery.TextSkeleton(chunk.Content), Near: QuoteReadBack}
}

// CiteQuotes is answer with every passage of the learner's material it quotes
// given its source — for a reply read back from storage, where no registry
// builds the tags (a turn in progress goes through the engine). passages are
// the material the quotes are looked for in, known the ids of chunks to read
// for the ones they do not place, and read fetches those by id; it may be nil.
// The chunks cited are returned, and a quote found nowhere is marked.
func CiteQuotes(ctx context.Context, answer string, passages []QuotePassage, known []string,
	read types.MasteryQuoteReader,
) (string, []*types.SearchResult) {
	cited, text, _ := citeQuotes(ctx, answer, passages, known, read, modelcontext.CitationTag)
	return text, cited
}

// QuotesUncited reports whether answer quotes a passage that stands without a
// source — or with the mark of one found nowhere, which is looked for again
// wherever more of the material may be held. A caller reads nothing back for
// an answer that has none.
func QuotesUncited(answer string) bool {
	if !strings.Contains(answer, ">") {
		return false
	}
	_, quotes := uncitedQuotes(modelcontext.StripUnlocatedCitations(answer))
	return len(quotes) > 0
}

// citeMasteryQuotes gives every passage of the learner's material the answer
// of a tutoring turn quotes its source, as the turn ends (see the file's
// note). state.FinalAnswer is replaced by the reply with its quotes cited or
// marked, and the chunks read back for them join the turn's references: they
// are sources of the reply that no tool of the turn returned. Those chunks are
// returned, to travel to the client before the turn completes. A tutor that
// quoted nothing, or citations switched off, changes nothing.
func (e *AgentEngine) citeMasteryQuotes(ctx context.Context, state *types.AgentState) []*types.SearchResult {
	if !e.tutorsMastery() || !e.modelContext.CitationsEnabled() ||
		strings.TrimSpace(state.FinalAnswer) == "" {
		return nil
	}
	evidence := e.modelContext.EvidenceChunks()
	passages := make([]QuotePassage, 0, len(evidence))
	for _, ref := range evidence {
		passages = append(passages, QuotePassage{
			Ref: ref, Skeleton: mastery.TextSkeleton(ref.Content), Near: QuoteFromTool,
		})
	}
	cited, answer, err := citeQuotes(ctx, state.FinalAnswer, passages, e.modelContext.ChunkIDs(),
		e.masteryQuoteReader, e.modelContext.CiteChunk)
	if err != nil {
		logger.Warnf(ctx, "[Mastery] the sources of the reply's quotes could not all be read back: %v", err)
	}
	if answer == state.FinalAnswer {
		return nil
	}
	state.FinalAnswer = answer
	for _, chunk := range cited {
		if chunk == nil || chunkReferenced(state.KnowledgeRefs, chunk.ID) {
			continue
		}
		state.KnowledgeRefs = append(state.KnowledgeRefs, chunk)
	}
	return cited
}

// chunkReferenced reports whether refs already names the chunk.
func chunkReferenced(refs []*types.SearchResult, id string) bool {
	for _, ref := range refs {
		if ref != nil && ref.ID == id {
			return true
		}
	}
	return false
}

// sourceQuote is a passage of the learner's material as the reply quotes it,
// in a block quote, with no source standing with it.
type sourceQuote struct {
	first, last int
	text        string
	quote       *mastery.Quote
	// hint is the chunk the reply itself cites first after the quote: where
	// the model read the passage, when it put the citation after the
	// translation rather than on the quoted words.
	hint   string
	source *QuotePassage
}

// citeQuotes is answer with every passage of the learner's material it quotes
// given its source, and the chunks it cited that no tool of the turn returned.
// passages are what is already held of the material and known the ids of the
// chunks the conversation has named; read fetches more of them by id for the
// quotes none of those places, and may be nil. cite is the tag a chunk is
// cited with, and nil when citations are off — then answer is returned as it
// is. A quote that stays without a source is marked unlocated.
func citeQuotes(ctx context.Context, answer string, passages []QuotePassage, known []string,
	read types.MasteryQuoteReader, cite func(modelcontext.ChunkReference) string,
) ([]*types.SearchResult, string, error) {
	if cite == nil {
		return nil, answer, nil
	}
	// A quote marked unlocated before is looked for again: the conversation
	// may hold its source now.
	written := answer
	answer = modelcontext.StripUnlocatedCitations(answer)
	if !strings.Contains(answer, ">") {
		return nil, written, nil
	}
	lines, quotes := uncitedQuotes(answer)
	if len(quotes) == 0 {
		return nil, written, nil
	}
	for _, quote := range quotes {
		quote.source = quoteSource(quote, passages)
	}
	var cited []*types.SearchResult
	var err error
	if read != nil {
		cited, err = readQuotes(ctx, quotes, passages, known, read, &passages)
	}
	return cited, quoteAnswer(lines, quotes, cite), err
}

// readQuotes reads back the chunks the conversation has named for the quotes
// nothing of what is held places, cites each where one of them holds it, and
// returns the chunks that were cited — they are references of the reply that
// no tool of the turn returned. A chunk whose text is already held is not read
// again. An error leaves the quotes as they stood.
func readQuotes(ctx context.Context, quotes []*sourceQuote, passages []QuotePassage, known []string,
	read types.MasteryQuoteReader, all *[]QuotePassage,
) ([]*types.SearchResult, error) {
	var missing []*sourceQuote
	held := make(map[string]bool, len(passages))
	for _, quote := range quotes {
		if quote.source == nil {
			missing = append(missing, quote)
		}
	}
	for _, passage := range passages {
		if passage.Skeleton != "" {
			held[passage.Ref.ChunkID] = true
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(known)+len(missing))
	for _, quote := range missing {
		if quote.hint != "" && !held[quote.hint] && !slices.Contains(ids, quote.hint) {
			ids = append(ids, quote.hint)
		}
	}
	// The chunks named latest are the likeliest to be quoted from, so when the
	// bound cuts, it cuts the oldest.
	for i := len(known) - 1; i >= 0; i-- {
		if id := known[i]; !held[id] && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > quoteReadMax {
		ids = ids[:quoteReadMax]
	}
	if len(ids) == 0 {
		return nil, nil
	}
	chunks, err := read(ctx, ids)
	if err != nil || len(chunks) == 0 {
		return nil, err
	}
	readBack := make([]QuotePassage, 0, len(chunks))
	byID := make(map[string]*types.SearchResult, len(chunks))
	for _, chunk := range chunks {
		if chunk == nil || chunk.ID == "" || strings.TrimSpace(chunk.Content) == "" || byID[chunk.ID] != nil {
			continue
		}
		byID[chunk.ID] = chunk
		readBack = append(readBack, QuotePassageOf(chunk))
	}
	*all = append(*all, readBack...)
	var cited []*types.SearchResult
	for _, quote := range missing {
		quote.source = quoteSource(quote, readBack)
		if quote.source != nil {
			cited = append(cited, byID[quote.source.Ref.ChunkID])
		}
	}
	return cited, nil
}

// passageReference is a chunk as a quote's passage names it.
func passageReference(chunk *types.SearchResult) modelcontext.ChunkReference {
	return modelcontext.ChunkReference{
		ChunkID: chunk.ID, KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: chunk.KnowledgeBaseID,
		DocumentTitle: chunk.KnowledgeTitle, ChunkIndex: chunk.ChunkIndex, ChunkType: chunk.ChunkType,
		Content: chunk.Content,
	}
}

// quoteSource is the passage the quote is from: the one that holds the most of
// its words, and of two that hold the same, the one the reply itself named
// after the quote, then one a tool returned this turn, then the earliest in
// its document. nil when no passage holds enough of the quote.
func quoteSource(quote *sourceQuote, passages []QuotePassage) *QuotePassage {
	var best *QuotePassage
	bestFound, bestFull := 0, false
	for i := range passages {
		if passages[i].Skeleton == "" {
			continue
		}
		found := quote.quote.LocateIn(passages[i].Skeleton)
		if !quote.quote.Holds(found) {
			continue
		}
		full := found == quote.quote.Total
		if best == nil || closerPassage(best, bestFound, bestFull, &passages[i], found, full, quote.hint) {
			best, bestFound, bestFull = &passages[i], found, full
		}
	}
	return best
}

// closerPassage reports whether candidate places the quote better than best
// does.
func closerPassage(best *QuotePassage, bestFound int, bestFull bool, candidate *QuotePassage,
	found int, full bool, hint string,
) bool {
	if full != bestFull {
		return full
	}
	// The reply's own attribution, where its words do hold the quote.
	if mine, theirs := candidate.Ref.ChunkID == hint, best.Ref.ChunkID == hint; mine != theirs {
		return mine
	}
	if candidate.Near != best.Near {
		return candidate.Near < best.Near
	}
	if found != bestFound {
		return found > bestFound
	}
	if candidate.Ref.ChunkIndex != best.Ref.ChunkIndex {
		return candidate.Ref.ChunkIndex < best.Ref.ChunkIndex
	}
	return candidate.Ref.ChunkID < best.Ref.ChunkID
}

// uncitedQuotes is the reply's lines, and every passage it quotes in a block
// quote that has no source standing with it — no citation or wiki link in the
// quote, nor a citation on the line that labels it or opens right after it.
// A quoted code block is left alone: lines inside a fence are not quoted prose.
func uncitedQuotes(answer string) ([]string, []*sourceQuote) {
	lines := strings.Split(answer, "\n")
	quotes := []*sourceQuote{}
	var fence string
	open := false
	first, last := 0, 0
	var texts []string
	close := func() {
		if !open {
			return
		}
		open = false
		text := quoteWords(strings.Join(texts, "\n"))
		quote := mastery.NewQuote(text)
		if quote == nil || quote.Len() < quoteLeastRunes || quoteCited(lines, first, last) {
			return
		}
		quotes = append(quotes, &sourceQuote{
			first: first, last: last, text: text, quote: quote, hint: quoteHint(lines, last),
		})
	}
	for i, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		if fence != "" {
			if closesQuoteFence(line, fence) {
				fence = ""
			}
			continue
		}
		if marker := opensQuoteFence(line); marker != "" {
			close()
			fence = marker
			continue
		}
		content, quoted := quoteLine(line)
		if !quoted || strings.TrimSpace(content) == "" {
			close()
			continue
		}
		if !open {
			open, first, texts = true, i, nil
		}
		last = i
		texts = append(texts, content)
	}
	close()
	return lines, quotes
}

// quoteLine is a block quote line's content: what stands after its marker.
func quoteLine(line string) (string, bool) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	// Four spaces of indentation is a code block, not a quote.
	if indent > 3 || indent >= len(line) || line[indent] != '>' {
		return "", false
	}
	content := line[indent+1:]
	if content != "" && (content[0] == ' ' || content[0] == '\t') {
		content = content[1:]
	}
	return content, true
}

// opensQuoteFence is the marker of the fence a line opens, "" for any other
// line. The info string of a backtick fence holds no backtick.
func opensQuoteFence(line string) string {
	match := quoteFenceRE.FindStringSubmatch(line)
	if len(match) != 3 || (match[1][0] == '`' && strings.Contains(match[2], "`")) {
		return ""
	}
	return match[1]
}

// closesQuoteFence reports whether line closes the fence marker opened.
func closesQuoteFence(line, marker string) bool {
	match := quoteFenceRE.FindStringSubmatch(line)
	return len(match) == 3 && strings.TrimSpace(match[2]) == "" && match[1][0] == marker[0] &&
		len(match[1]) >= len(marker)
}

// quoteCited reports whether a source already stands with the quoted passage
// on lines first to last.
func quoteCited(lines []string, first, last int) bool {
	for i := first; i <= last; i++ {
		if quoteTagRE.MatchString(lines[i]) || quoteWikiLinkRE.MatchString(lines[i]) {
			return true
		}
	}
	// The label above it carries the source: ends on a citation ("原文：<ref/>"),
	// or names the page in a wiki link ("原文（[[page]]）：").
	if first > 0 {
		label := strings.TrimSuffix(lines[first-1], "\r")
		if utf8.RuneCountInString(quoteTagRE.ReplaceAllString(label, "")) <= quoteLabelRunes &&
			(quoteLabelEndRE.MatchString(label) || quoteWikiLinkRE.MatchString(label)) {
			return true
		}
	}
	// A citation opening the line right after it, with no blank line between.
	if last+1 < len(lines) {
		next := strings.TrimSuffix(lines[last+1], "\r")
		if _, quoted := quoteLine(next); !quoted && strings.TrimSpace(next) != "" &&
			quoteTagStartRE.MatchString(next) {
			return true
		}
	}
	return false
}

// quoteHint is the first chunk the reply cites after the quoted passage, up to
// the next quote or heading: "" when it cites none there.
func quoteHint(lines []string, last int) string {
	for i := last + 1; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if _, quoted := quoteLine(line); quoted || quoteHeadingRE.MatchString(line) {
			return ""
		}
		if match := quoteChunkAttrRE.FindStringSubmatch(line); len(match) == 2 {
			return match[1]
		}
	}
	return ""
}

// quoteWords is a quoted passage as it is looked for: its own words, without
// the markup a reply may set them in — links and images, inline HTML, and the
// titles of wiki links in place of their slugs.
func quoteWords(text string) string {
	text = quoteImageRE.ReplaceAllString(text, " ")
	text = quoteWikiLinkRE.ReplaceAllStringFunc(text, func(link string) string {
		inner := strings.TrimSpace(link[2 : len(link)-2])
		if _, title, found := strings.Cut(inner, "|"); found {
			return " " + title + " "
		}
		parts := strings.Split(inner, "/")
		return " " + parts[len(parts)-1] + " "
	})
	text = quoteLinkRE.ReplaceAllString(text, "$1")
	return quoteMarkupRE.ReplaceAllString(text, " ")
}

// quoteAnswer is the reply's lines with each quote's source set at the end of
// the quoted passage, or the mark of a quote whose words were found nowhere.
// A passage that ends in a code block gets it on a line of its own below, where
// it closes no fence.
func quoteAnswer(lines []string, quotes []*sourceQuote, cite func(modelcontext.ChunkReference) string) string {
	suffix := make(map[int]string, len(quotes))
	below := make(map[int]string, len(quotes))
	for _, quote := range quotes {
		tag := modelcontext.UnlocatedCitationTag
		if quote.source != nil {
			if tag = cite(quote.source.Ref); tag == "" {
				continue
			}
		}
		content, _ := quoteLine(lines[quote.last])
		if opensQuoteFence(content) != "" {
			below[quote.last] = tag
		} else {
			suffix[quote.last] = tag
		}
	}
	if len(suffix)+len(below) == 0 {
		return strings.Join(lines, "\n")
	}
	var out strings.Builder
	for i, raw := range lines {
		if i > 0 {
			out.WriteByte('\n')
		}
		line := strings.TrimSuffix(raw, "\r")
		if tag, set := suffix[i]; set {
			line = quoteEnded(line, tag)
		}
		out.WriteString(line)
		if tag, set := below[i]; set {
			out.WriteString("\n> " + tag)
		}
	}
	return out.String()
}

// quoteEnded is a block quote line with tag set after its text.
func quoteEnded(line, tag string) string {
	content, _ := quoteLine(line)
	if strings.TrimSpace(content) == "" {
		return line[:len(line)-len(content)] + " " + tag
	}
	return strings.TrimRight(line, " \t") + " " + tag
}
