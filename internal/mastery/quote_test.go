package mastery

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A quote is looked for by its letters and digits: the punctuation, spacing
// and emphasis a reply adds around quoted words are not what it is found by.
func TestTextSkeletonKeepsLettersAndDigits(t *testing.T) {
	require.Equal(t, "bycompilingtheentiresystem", TextSkeleton("By **compiling** the entire system."))
	require.Equal(t, "lfs131", TextSkeleton("ＬＦＳ-13１!"))
	require.Equal(t, "中文abc", TextSkeleton("中文，abc！"))
	require.Equal(t, "", TextSkeleton("……——"))
}

// A quote is cut where its text was left out or a sentence ends; what a cut
// leaves of an abbreviation belongs with the clause it was cut from.
func TestQuoteIsCutWhereTheTextWasLeftOut(t *testing.T) {
	quote := NewQuote("First sentence here. Second one follows … and the last one.")
	require.Equal(t, [][]rune{
		[]rune("firstsentencehere"), []rune("secondonefollows"), []rune("andthelastone"),
	}, quote.Clauses)
	require.Equal(t, 46, quote.Len())

	// "e.g." would otherwise leave "e" and "g", found in every passage.
	require.Equal(t, [][]rune{[]rune("egthisoneandthatone")}, NewQuote("e.g. this one and that one").Clauses)
	require.Nil(t, NewQuote("— … —"))
}

// A passage holds a quote by all of it, or — when the quote is long enough to
// be placed by a part — by enough of it: where a chunk ends, or a word was
// altered as it was copied.
func TestQuoteIsHeldByAWholeOrEnoughOfIt(t *testing.T) {
	quote := NewQuote("First sentence here. Second one follows … and the last one.")
	two := TextSkeleton("First sentence here. Second one follows.")
	require.Equal(t, 33, quote.LocateIn(two))
	require.True(t, quote.HeldIn(two), "two clauses of three place it")
	require.True(t, quote.HeldIn(TextSkeleton("prefix "+two+" suffix")))
	require.False(t, quote.HeldIn(TextSkeleton("First sentence here only.")))

	// A clause the passage stops in the middle of counts from its start, down
	// to a run long enough to be more than a coincidence.
	require.Equal(t, 17+12, quote.LocateIn(TextSkeleton("First sentence here. Second one fol")))
	require.Equal(t, 17, quote.LocateIn(TextSkeleton("First sentence here. Second x")))
	require.Equal(t, 13, quote.LocateIn(TextSkeleton("First sentence xere.")))

	// A short phrase is too common in a document for a part of it to place it.
	short := NewQuote("entering the chroot environment")
	require.Equal(t, 16, short.LocateIn(TextSkeleton("entering the chroo")))
	require.False(t, short.Holds(short.LocateIn(TextSkeleton("entering the chroo"))))
	require.True(t, short.HeldIn(TextSkeleton("Upon entering the chroot environment, the tools")))
}

// The search for the longest held opening of a clause counts every character
// the passage holds from its start, and no run that starts further in.
func TestClauseFoundInCountsTheOpeningThePassageHolds(t *testing.T) {
	clause := []rune(TextSkeleton("the linker would generate both the GNU-style hash table"))
	for held := 0; held <= len(clause); held++ {
		want := 0
		if held >= quoteFragmentMin {
			want = held
		}
		require.Equal(t, want, clauseFoundIn(clause, string(clause[:held])), "passage holds %d of %d", held, len(clause))
	}
	require.Zero(t, clauseFoundIn(clause, string(clause[1:18])))
	// A long clause in a long passage is found wherever it stands.
	require.Len(t, clause, clauseFoundIn(clause, strings.Repeat("x", 300)+string(clause)+"y"))
}
