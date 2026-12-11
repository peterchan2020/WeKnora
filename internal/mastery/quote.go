package mastery

// Locating a passage a tutor quoted in the material it was quoted from.
//
// A quote is looked for by its letters and digits only: whitespace, punctuation
// and the emphasis a reply adds around quoted words are not what the learner
// checks a quote by. What matters is that the words occur, in their order, in
// one passage of the material — and where the material was cut, or a word was
// altered as it was copied, in enough of the passage to stand as where the
// quote is from.

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	// QuotePartialFloor is the share of a quote's characters a passage has to
	// hold to stand as where the quote is from when it does not hold all of
	// them: a passage cut off where a chunk ends, or a word altered as it was
	// copied.
	QuotePartialFloor = 0.6
	// QuotePartialMin is how long a quote has to be, in characters, to be
	// located by a part of it. A short phrase is too common in a document for
	// part of it to place it, and is located only where it is held whole.
	QuotePartialMin = 40
	// quoteFragmentMin is the shortest run of a clause's opening characters
	// that counts as found: a couple of letters occur in every passage.
	quoteFragmentMin = 12
	// quoteScrapRunes is a clause shorter than this many characters, kept with
	// the clause it was cut from.
	quoteScrapRunes = 3
)

// quoteCutRE is where a quote is cut into clauses: an ellipsis standing for
// text left out, a sentence's end, a line break.
var quoteCutRE = regexp.MustCompile(`(?:\.\s*\.\s*\.|…+|[.!?;。！？；](?:["'”’」』)\]]*))(?:\s+|$)|\n+`)

// Quote is a passage of source text as a reply quoted it, ready to be looked
// for in the material.
type Quote struct {
	// Clauses are the quote's clauses as they are matched: each its letters
	// and digits, lowercased.
	Clauses [][]rune
	// Total is how many characters the quote is matched by.
	Total int
}

// TextSkeleton is text as a quote is looked for in it: its letters and digits,
// lowercased and in a normal form, and nothing else.
func TextSkeleton(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range norm.NFKC.String(text) {
		if unicode.IsLetter(r) {
			out.WriteRune(unicode.ToLower(r))
		} else if unicode.IsDigit(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// NewQuote is the quote text holds, nil when it holds nothing to look for.
func NewQuote(text string) *Quote {
	clauses := [][]rune{}
	for _, clause := range quoteCutRE.Split(text, -1) {
		if skeleton := []rune(TextSkeleton(clause)); len(skeleton) > 0 {
			clauses = append(clauses, skeleton)
		}
	}
	// A cut inside an abbreviation leaves a clause of a letter or two, found
	// in every passage: it belongs with the clause it was cut from.
	quote := &Quote{}
	for _, clause := range clauses {
		if len(quote.Clauses) > 0 && len(clause) < quoteScrapRunes {
			quote.Clauses[len(quote.Clauses)-1] = append(quote.Clauses[len(quote.Clauses)-1], clause...)
			continue
		}
		quote.Clauses = append(quote.Clauses, clause)
	}
	if len(quote.Clauses) > 1 && len(quote.Clauses[0]) < quoteScrapRunes {
		quote.Clauses[1] = append(quote.Clauses[0], quote.Clauses[1]...)
		quote.Clauses = quote.Clauses[1:]
	}
	for _, clause := range quote.Clauses {
		quote.Total += len(clause)
	}
	if quote.Total == 0 {
		return nil
	}
	return quote
}

// Len is how many characters the quote is matched by.
func (q *Quote) Len() int {
	if q == nil {
		return 0
	}
	return q.Total
}

// HeldIn reports whether the passage — given as TextSkeleton made of it —
// holds the quote.
func (q *Quote) HeldIn(passage string) bool {
	return q.Holds(q.LocateIn(passage))
}

// LocateIn is how many of the quote's characters the passage holds: each
// clause, from its start up to where the passage stops following it.
func (q *Quote) LocateIn(passage string) int {
	if q == nil {
		return 0
	}
	found := 0
	for _, clause := range q.Clauses {
		found += clauseFoundIn(clause, passage)
	}
	return found
}

// Holds is whether found characters of the quote — as LocateIn counts them —
// place it in the passage: all of them, or, of a quote long enough to be
// placed by a part, enough of them.
func (q *Quote) Holds(found int) bool {
	if q == nil || found <= 0 {
		return false
	}
	return found == q.Total ||
		(q.Total >= QuotePartialMin && float64(found) >= QuotePartialFloor*float64(q.Total))
}

// clauseFoundIn is how many characters of the clause open a run the passage
// holds, from its start: the whole clause where it occurs, and else the
// longest of its openings that does — none shorter than quoteFragmentMin.
func clauseFoundIn(clause []rune, passage string) int {
	if strings.Contains(passage, string(clause)) {
		return len(clause)
	}
	if len(clause) <= quoteFragmentMin ||
		!strings.Contains(passage, string(clause[:quoteFragmentMin])) {
		return 0
	}
	// Every opening shorter than one the passage holds is held too, so the
	// longest held is where the search's two ends meet.
	low, high := quoteFragmentMin, len(clause)-1
	for low < high {
		mid := (low + high + 1) / 2
		if strings.Contains(passage, string(clause[:mid])) {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return low
}
