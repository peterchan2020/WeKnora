package mastery

import (
	"math/big"
	"strings"
	"unicode"

	"github.com/dlclark/regexp2"
)

/*
Numeric answer equivalence for short answers.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/grading.py (the numeric-equivalence section), commit
a3bbcc70b (v1.7.5). Python's Fraction arithmetic is replicated with
math/big.Rat so rounding boundaries stay exact beyond double precision.

Copyright The DeepTutor Authors (HKUDS)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// textFoldReplacements mirrors _TEXT_FOLD: unicode minus, dashes, spaces, and
// the typographic apostrophe fold to their ASCII shapes before parsing.
var textFoldReplacements = map[rune]string{
	'\u2212': "-",
	'\u2013': "-",
	'\u00a0': " ",
	'\u202f': " ",
	'\u2009': " ",
	'\u2019': "'",
}

func textFold(text string) string {
	changed := false
	for r := range textFoldReplacements {
		if strings.ContainsRune(text, r) {
			changed = true
			break
		}
	}
	if !changed {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if replacement, ok := textFoldReplacements[r]; ok {
			b.WriteString(replacement)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// pyWord and pyWordStart spell out Python's \w and [^\W\d_]: str.isalnum()
// plus the underscore, so non-decimal numerics ("½", "²") are word characters
// and combining marks are not. regexp2's \w draws the line the other way
// round.
const (
	pyWord      = `[\p{L}\p{N}_]`
	pyWordStart = `[\p{L}\p{Nl}\p{No}]`
)

// labelPattern matches "a)", "1)", or "Goodwill:" part labels. The lookbehind
// accepts start-of-string, whitespace, comma, or semicolon before the label;
// IgnoreCase mirrors re.IGNORECASE. Whitespace is Python's \s (see pySpace).
const labelPattern = `(?<![^\s\x1c-\x1f,;])[\s\x1c-\x1f]*(?:\(?(?<item>[a-z]{1,3}|[0-9]{1,2})\)|` +
	`(?<name>` + pyWordStart + `[\p{L}\p{N}_'\[\]]{0,15})[\s\x1c-\x1f]*[=:])`

// numberPattern captures prefix / digits / optional fraction-or-exponent /
// suffix of one numeric token; Singleline mirrors re.DOTALL for post.
const numberPattern = `(?<pre>[^0-9]*?)(?<num>[0-9](?:[0-9.,' ]*[0-9])?)` +
	`(?:[\s\x1c-\x1f]*/[\s\x1c-\x1f]*(?<den>[0-9]{1,15})|[eE](?<exp>[+-]?[0-9]{1,2}))?(?<post>.*)`

// prefixPattern is the tolerated numeric prefix: approximation, sign, currency.
const prefixPattern = `(?:≈|~|ca\.?|approx\.?)?[\s\x1c-\x1f]*[+-]?[\s\x1c-\x1f]*` +
	`(?:€|\$|£|eur|usd|gbp|chf)?[\s\x1c-\x1f]*[+-]?`

var currencyByName = map[string]string{
	"€":    "eur",
	"euro": "eur",
	"$":    "usd",
	"£":    "gbp",
	"eur":  "eur",
	"usd":  "usd",
	"gbp":  "gbp",
	"chf":  "chf",
}

// fixedUnits are words that change the magnitude or meaning and so may never
// be dropped.
var fixedUnits = map[string]bool{
	"tsd": true, "teur": true, "mio": true, "mrd": true, "bn": true, "pi": true,
	"dozen": true, "dutzend": true, "hundred": true, "hundert": true,
	"thousand": true, "tausend": true, "million": true, "millionen": true,
	"milliarde": true, "milliarden": true, "billion": true, "billionen": true,
}

// maxDigits bounds an answer-sized number.
const maxDigits = 30

// reading is one (value, decimals) pair; hasDecimals distinguishes a null
// decimals field from zero places.
type reading struct {
	value       *big.Rat
	decimals    int
	hasDecimals bool
}

// numericToken is one parsed number with its per-decimal-mark readings.
type numericToken struct {
	readings   map[string]reading
	implied    string
	hasImplied bool
	percent    bool
	currency   string
	unit       string
	text       string
}

// closeOutcome values mirror _close: False, True, and the non-final
// "rounded" verdict.
type closeOutcome int

const (
	closeFalse closeOutcome = iota
	closeTrue
	closeRounded
)

func (c closeOutcome) isTrue() bool  { return c == closeTrue }
func (c closeOutcome) truthy() bool  { return c != closeFalse }
func (c closeOutcome) isFalse() bool { return c == closeFalse }

// NumericPart reports one part of a multi-part comparison.
type NumericPart struct {
	Label    *string `json:"label"`
	Expected string  `json:"expected"`
	Given    string  `json:"given"`
	Correct  bool    `json:"correct"`
}

// NumericResult is the outcome of comparing two numeric answers.
// Comparable is false when either side is not a plain numeric answer.
// Ambiguous marks an answer that matches under some reading but not under the
// decisive one; callers issuing final verdicts must treat it as neither
// correct nor incorrect.
type NumericResult struct {
	Comparable bool          `json:"comparable"`
	Correct    bool          `json:"correct"`
	Ambiguous  bool          `json:"ambiguous"`
	Parts      []NumericPart `json:"parts"`
}

// isUnitWord matches letters with an optional abbreviation dot and one "/":
// "Stk.", "m/s" — but not algebra or "3²".
func isUnitWord(word string) bool {
	if !fullMatchString(pyWordStart+`+\.?(?:/`+pyWordStart+`+)?`, word) {
		return false
	}
	stripped := strings.ReplaceAll(strings.ReplaceAll(word, ".", ""), "/", "")
	if stripped == "" {
		return false
	}
	for _, r := range stripped {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// ratFromGroups builds value/10^len(frac) from digit groups, replicating
// _value's grouping and size validation.
func ratFromGroups(groups []string, frac string) (*big.Rat, int, error) {
	if len(groups) > 1 {
		if len(groups[0]) > 3 {
			return nil, 0, errInvalidGrouping
		}
		for _, group := range groups[1:] {
			if len(group) != 3 {
				return nil, 0, errInvalidGrouping
			}
		}
	}
	digits := 0
	for _, group := range groups {
		digits += len(group)
	}
	if digits+len(frac) > maxDigits {
		return nil, 0, errNotAnswerSized
	}
	var all strings.Builder
	for _, group := range groups {
		all.WriteString(group)
	}
	all.WriteString(frac)
	numerator, ok := new(big.Int).SetString(all.String(), 10)
	if !ok {
		return nil, 0, errInvalidGrouping
	}
	denominator := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(frac))), nil)
	return new(big.Rat).SetFrac(numerator, denominator), len(frac), nil
}

// readingsOf parses the digit block into per-decimal-mark readings and reports
// which decimal mark (if any) this token proves.
func readingsOf(raw string) (map[string]reading, string, bool, error) {
	seps := make([]string, 0, len(raw))
	groups := make([]string, 0, 4)
	var current strings.Builder
	for _, r := range raw {
		if r == '.' || r == ',' || r == '\'' || r == ' ' {
			seps = append(seps, string(r))
			groups = append(groups, current.String())
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	groups = append(groups, current.String())

	mark, hasMark := "", false
	if len(seps) > 0 {
		last := seps[len(seps)-1]
		countLast := 0
		for _, sep := range seps {
			if sep == last {
				countLast++
			}
		}
		if last == "." || last == "," {
			if countLast == 1 {
				head := groups[0]
				if len(seps) == 1 && len(groups[1]) == 3 && len(head) <= 3 && head[0] != '0' {
					// "125.000" / "1,250": decimal under one convention,
					// grouping under the other.
					decimalValue, decimalPlaces, err := ratFromGroups(groups[:1], groups[1])
					if err != nil {
						return nil, "", false, err
					}
					groupValue, _, err := ratFromGroups(groups, "")
					if err != nil {
						return nil, "", false, err
					}
					other := ","
					if last == "," {
						other = "."
					}
					return map[string]reading{
						last:  {value: decimalValue, decimals: decimalPlaces, hasDecimals: true},
						other: {value: groupValue, decimals: 0, hasDecimals: true},
					}, "", false, nil
				}
				if countDistinct(seps[:len(seps)-1]) > 1 {
					return nil, "", false, errMixedGrouping
				}
				decimalValue, decimalPlaces, err := ratFromGroups(groups[:len(groups)-1], groups[len(groups)-1])
				if err != nil {
					return nil, "", false, err
				}
				shared := reading{value: decimalValue, decimals: decimalPlaces, hasDecimals: true}
				return map[string]reading{
					".": shared,
					",": shared,
				}, last, true, nil
			}
		}
		if countDistinct(seps) > 1 {
			return nil, "", false, errMixedSeparators
		}
		mark = seps[0]
	}
	value, _, err := ratFromGroups(groups, "")
	if err != nil {
		return nil, "", false, err
	}
	if mark == "." || mark == "," {
		// Grouping separator implies the other mark is the decimal mark.
		other := ","
		if mark == "," {
			other = "."
		}
		mark, hasMark = other, true
	} else {
		hasMark = false
	}
	// Every reading parsed from digits carries its decimal-place count; only
	// fraction/exponent division clears it (see the den/exp branches below).
	shared := reading{value: value, decimals: 0, hasDecimals: true}
	return map[string]reading{".": shared, ",": shared}, mark, hasMark, nil
}

func countDistinct(values []string) int {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		seen[value] = true
	}
	return len(seen)
}

// parseNumber parses one numeric token, or nil when the text is not a number.
func parseNumber(text string) *numericToken {
	m, err := firstMatch(numberPattern, textFold(text), regexp2.Singleline)
	if err != nil || m == nil {
		return nil
	}
	return parseNumberFromGroups(m, text)
}

func parseNumberFromGroups(m *regexp2.Match, text string) *numericToken {
	pre := groupText(m, 1)
	num := groupText(m, 2)
	den := groupText(m, 3)
	exp := groupText(m, 4)
	post := groupText(m, 5)
	if !fullMatchString(prefixPattern, PyStrip(pre), regexp2.IgnoreCase) {
		return nil
	}
	if strings.Count(pre, "+")+strings.Count(pre, "-") > 1 || firstRuneIsAlpha(post) {
		return nil // "--5"; "3x" is algebra, not a unit
	}
	postTrimmed := PyStrip(post)
	lowerPost := PyLower(postTrimmed)
	percent := strings.HasPrefix(postTrimmed, "%") ||
		firstSpaceWord(lowerPost) == "prozent" || firstSpaceWord(lowerPost) == "percent"
	if percent {
		if strings.HasPrefix(postTrimmed, "%") {
			postTrimmed = postTrimmed[1:]
		} else {
			postTrimmed = afterFirstSpace(postTrimmed)
		}
	}
	words := splitWords(PyLower(strings.ReplaceAll(postTrimmed, "€", " € ")))
	currencies := map[string]bool{}
	if matched, err := firstMatch(`[€$£]|eur|usd|gbp|chf`, pre, regexp2.IgnoreCase); err == nil && matched != nil {
		currencies[currencyByName[PyLower(matched.String())]] = true
	}
	units := make([]string, 0, len(words))
	for _, word := range words {
		if name, ok := currencyByName[word]; ok {
			currencies[name] = true
			continue
		}
		units = append(units, word)
	}
	if len(currencies) > 1 || len(units) > 1 {
		return nil // prose such as "5 or six", or symbols such as "3²"
	}
	for _, word := range units {
		if !isUnitWord(word) {
			return nil
		}
	}
	readings, implied, hasImplied, err := readingsOf(num)
	if err != nil {
		return nil
	}
	if den != "" {
		denValue, ok := new(big.Int).SetString(den, 10)
		if !ok {
			return nil
		}
		if denValue.Sign() == 0 {
			return nil
		}
		shifted := make(map[string]reading, len(readings))
		for key, r := range readings {
			shifted[key] = reading{value: new(big.Rat).Quo(r.value, new(big.Rat).SetInt(denValue))}
		}
		readings = shifted
	}
	if exp != "" {
		e := parseSignedInt(exp)
		power := pow10Rat(e)
		shifted := make(map[string]reading, len(readings))
		for key, r := range readings {
			next := reading{value: new(big.Rat).Mul(r.value, power)}
			if r.hasDecimals {
				next.decimals = maxInt(0, r.decimals-e)
				next.hasDecimals = true
			}
			shifted[key] = next
		}
		readings = shifted
	}
	sign := 1
	if strings.Contains(pre, "-") {
		sign = -1
	}
	scale := big.NewRat(1, 1)
	if percent {
		scale = big.NewRat(1, 100)
	}
	scaled := make(map[string]reading, len(readings))
	for key, r := range readings {
		value := new(big.Rat).Mul(r.value, scale)
		value.Mul(value, big.NewRat(int64(sign), 1))
		scaled[key] = reading{value: value, decimals: r.decimals, hasDecimals: r.hasDecimals}
	}
	unit := ""
	if len(units) == 1 {
		unit = strings.TrimRight(units[0], ".")
	}
	currencyList := make([]string, 0, len(currencies))
	for name := range currencies {
		currencyList = append(currencyList, name)
	}
	return &numericToken{
		readings:   scaled,
		implied:    implied,
		hasImplied: hasImplied,
		percent:    percent,
		currency:   strings.Join(currencyList, ""),
		unit:       unit,
		text:       PyStrip(text),
	}
}

// labeledNumber pairs an optional part label with its parsed token.
type labeledNumber struct {
	label *string
	token *numericToken
}

// numericParts splits an answer into numeric parts, or nil if any part is not
// numeric. Match offsets are rune-based, so chunking slices runes.
func numericParts(text string) []labeledNumber {
	parts := []labeledNumber{}
	for _, chunk := range splitOnSemicolonNewline(text) {
		runes := []rune(chunk)
		matches := findAllMatches(labelPattern, chunk, regexp2.IgnoreCase)
		if len(matches) > 0 && PyStrip(string(runes[:matches[0].Index])) != "" {
			return nil
		}
		type labeledBody struct {
			label *string
			body  string
		}
		bodies := []labeledBody{{label: nil, body: chunk}}
		if len(matches) > 0 {
			bodies = bodies[:0]
			for i, m := range matches {
				name := groupText(m, 1)
				if name == "" {
					name = groupText(m, 2)
				}
				name = PyLower(name)
				end := len(runes)
				if i+1 < len(matches) {
					end = matches[i+1].Index
				}
				labelCopy := name
				bodies = append(bodies, labeledBody{
					label: &labelCopy,
					body:  string(runes[m.Index+m.Length : end]),
				})
			}
		}
		for _, labeled := range bodies {
			body := PyStrip(strings.TrimRight(PyStrip(labeled.body), ","))
			if body == "" && labeled.label == nil {
				continue
			}
			token := parseNumber(body)
			if token == nil {
				return nil
			}
			parts = append(parts, labeledNumber{label: labeled.label, token: token})
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return parts
}

// convention returns the single implied decimal mark across tokens, if any.
func convention(numbers []*numericToken) (string, bool) {
	marks := map[string]bool{}
	for _, number := range numbers {
		if number.hasImplied {
			marks[number.implied] = true
		}
	}
	if len(marks) == 1 {
		for mark := range marks {
			return mark, true
		}
	}
	return "", false
}

// roundsTo reports whether value rounded half away from zero to decimals
// places equals target.
func roundsTo(value, target *big.Rat, decimals int) bool {
	// half = 1 / (2 * 10^decimals)
	half := new(big.Rat).SetFrac(big.NewInt(1),
		new(big.Int).Mul(big.NewInt(2), pow10Big(int64(decimals))))
	diff := new(big.Rat).Sub(value, target)
	diff.Abs(diff)
	cmp := diff.Cmp(half)
	if cmp < 0 {
		return true
	}
	if cmp > 0 {
		return false
	}
	absValue := new(big.Rat).Abs(value)
	absTarget := new(big.Rat).Abs(target)
	return absValue.Cmp(absTarget) < 0
}

// shift moves a decimals count by n, clamped at zero; nil stays nil.
func shift(decimals int, hasDecimals bool, by int) (int, bool) {
	if !hasDecimals {
		return 0, false
	}
	return maxInt(0, decimals+by), true
}

// close compares a value against a key with rounding tolerance, mirroring
// _close: True, False, or the non-final "rounded" outcome.
func near(value, key *big.Rat, decimals int, hasDecimals bool,
	keyDecimals int, hasKeyDecimals bool,
) closeOutcome {
	if value.Cmp(key) == 0 {
		return closeTrue
	}
	// A key with two or more places accepts answers that round to it; a
	// fraction key must round to the answer's two or more places ("0,13" for
	// 1/8).
	if !hasKeyDecimals {
		if hasDecimals && decimals >= 2 && roundsTo(key, value, decimals) {
			return closeTrue
		}
	} else if keyDecimals >= 2 && roundsTo(value, key, keyDecimals) {
		return closeTrue
	}
	// "3,48" for "3,4833": the question may ask for two decimals. A key with
	// fewer than two places ("12.5" stored from 12.50, "417") cannot settle a
	// finer answer that rounds to it.
	coarser := hasDecimals && (!hasKeyDecimals || decimals < keyDecimals)
	finer := hasDecimals && hasKeyDecimals && decimals > keyDecimals
	if (coarser && roundsTo(key, value, decimals)) ||
		(finer && roundsTo(value, key, keyDecimals)) {
		return closeRounded
	}
	// "1250" for "-1250": the question may ask for the amount of a loss.
	if value.Sign() != 0 && (value.Sign() < 0) != (key.Sign() < 0) {
		negated := new(big.Rat).Neg(value)
		if near(negated, key, decimals, hasDecimals, keyDecimals, hasKeyDecimals).truthy() {
			return closeRounded
		}
	}
	return closeFalse
}

// matchesNumber decides whether the given token answers the key token under
// one (given, key) decimal-mark pair. ok is false when the tokens are not
// comparable under those readings.
func matchesNumber(given, key *numericToken, markGiven, markKey string) (closeOutcome, bool) {
	loneUnit := given.unit
	if loneUnit == "" {
		loneUnit = key.unit
	}
	if given.currency != "" && key.currency != "" && given.currency != key.currency {
		return 0, false
	}
	if given.unit != key.unit && ((given.unit != "" && key.unit != "") ||
		len([]rune(loneUnit)) < 2 || fixedUnits[loneUnit] ||
		given.currency != "" || key.currency != "") {
		return 0, false
	}
	keyValue := key.readings[markKey]
	value := given.readings[markGiven]
	// Compare in the key's written units; a bare "12.5" answers a "12.5%" key.
	scale := 1
	if key.percent {
		scale = 100
	}
	shiftBy := 2*boolToInt(given.percent) - 2*boolToInt(key.percent)
	shiftedDecimals, shiftedHas := shift(value.decimals, value.hasDecimals, shiftBy)
	scaledValue := mulRatInt(value.value, int64(scale))
	scaledKey := mulRatInt(keyValue.value, int64(scale))
	outcome := near(scaledValue, scaledKey, shiftedDecimals, shiftedHas,
		keyValue.decimals, keyValue.hasDecimals)
	if !outcome.isFalse() {
		return outcome, true
	}
	if key.percent && !given.percent {
		outcome = near(value.value, scaledKey, value.decimals, value.hasDecimals,
			keyValue.decimals, keyValue.hasDecimals)
		if outcome.truthy() && new(big.Rat).Abs(value.value).Cmp(big.NewRat(1, 1)) < 0 {
			return closeRounded, true
		}
		return outcome, true
	}
	if given.percent && !key.percent {
		hundred := mulRatInt(value.value, 100)
		if near(hundred, keyValue.value, value.decimals, value.hasDecimals,
			keyValue.decimals, keyValue.hasDecimals).truthy() {
			return 0, false // "50%" for "50" may be right; leave it to the caller
		}
	}
	if !given.percent && !key.percent {
		keyHundred := mulRatInt(keyValue.value, 100)
		valueHundred := mulRatInt(value.value, 100)
		keyShifted, keyShiftedHas := shift(keyValue.decimals, keyValue.hasDecimals, -2)
		valueShifted, valueShiftedHas := shift(value.decimals, value.hasDecimals, -2)
		absKey := new(big.Rat).Abs(keyValue.value)
		absValue := new(big.Rat).Abs(value.value)
		one := big.NewRat(1, 1)
		if (absKey.Sign() > 0 && absKey.Cmp(one) < 0 &&
			near(value.value, keyHundred, value.decimals, value.hasDecimals,
				keyShifted, keyShiftedHas).truthy()) ||
			(absValue.Sign() > 0 && absValue.Cmp(one) < 0 &&
				near(valueHundred, keyValue.value, valueShifted, valueShiftedHas,
					keyValue.decimals, keyValue.hasDecimals).truthy()) {
			return closeRounded, true
		}
		// "1.250.000" for "1.250": the question may state the key in TEUR or Mio.
		if given.unit == "" && key.unit == "" && value.value.Sign() != 0 {
			for _, k := range []int64{1, 2, 3} {
				factor := new(big.Rat).SetInt(pow1000Big(k))
				if value.value.Cmp(new(big.Rat).Mul(keyValue.value, factor)) == 0 ||
					keyValue.value.Cmp(new(big.Rat).Mul(value.value, factor)) == 0 {
					return closeRounded, true
				}
			}
		}
	}
	return closeFalse, true
}

// conventionPair is one (given, key) decimal-mark reading pair.
type conventionPair struct {
	given string
	key   string
}

// conventions returns the decisive (given, key) decimal marks, then every
// other reading. Only the key's own notation fixes how the key is read.
func conventions(given, keys []*numericToken) (decisive, all []conventionPair) {
	ownGiven, hasGiven := convention(given)
	ownKey, hasKey := convention(keys)
	marksGiven := []string{".", ","}
	if hasGiven {
		marksGiven = []string{ownGiven}
	}
	marksKey := []string{".", ","}
	if hasKey {
		marksKey = []string{ownKey}
	}
	for _, mark := range marksKey {
		g := mark
		if hasGiven {
			g = ownGiven
		}
		decisive = append(decisive, conventionPair{g, mark})
	}
	for _, g := range marksGiven {
		for _, k := range marksKey {
			pair := conventionPair{g, k}
			found := false
			for _, d := range decisive {
				if d == pair {
					found = true
					break
				}
			}
			if !found {
				all = append(all, pair)
			}
		}
	}
	return decisive, append(decisive, all...)
}

// NumericEquivalent compares numeric answers deterministically; see the
// upstream docstring for the full format contract. The golden vectors in
// testdata/numeric_answers.json pin every rule.
func NumericEquivalent(userAnswer, expectedAnswer string) NumericResult {
	keys := numericParts(expectedAnswer)
	given := numericParts(userAnswer)
	if keys == nil || given == nil {
		return NumericResult{Comparable: false}
	}
	if len(keys) != len(given) {
		return NumericResult{Comparable: true}
	}
	labelled := true
	seenKeyLabels := map[string]bool{}
	for i := range keys {
		if keys[i].label == nil || given[i].label == nil {
			labelled = false
		}
		if keys[i].label != nil {
			seenKeyLabels[*keys[i].label] = true
		}
	}
	if labelled && len(seenKeyLabels) != len(keys) {
		labelled = false
	}
	if labelled {
		givenLabels := map[string]bool{}
		for i := range given {
			givenLabels[*given[i].label] = true
		}
		if len(givenLabels) != len(seenKeyLabels) {
			return NumericResult{Comparable: false}
		}
		for label := range seenKeyLabels {
			if !givenLabels[label] {
				return NumericResult{Comparable: false}
			}
		}
	}
	byLabel := map[string]*numericToken{}
	for i := range given {
		if given[i].label != nil {
			byLabel[*given[i].label] = given[i].token
		}
	}
	type pair struct {
		label *string
		given *numericToken
		key   *numericToken
	}
	pairs := make([]pair, 0, len(keys))
	for i := range keys {
		keyLabel := keys[i].label
		givenToken := given[i].token
		if labelled {
			givenToken = byLabel[*keyLabel]
		}
		pairLabel := keyLabel
		if pairLabel == nil {
			pairLabel = given[i].label
		}
		pairs = append(pairs, pair{pairLabel, givenToken, keys[i].token})
	}
	givenTokens := make([]*numericToken, 0, len(pairs))
	keyTokens := make([]*numericToken, 0, len(pairs))
	for _, p := range pairs {
		givenTokens = append(givenTokens, p.given)
		keyTokens = append(keyTokens, p.key)
	}
	decisive, options := conventions(givenTokens, keyTokens)
	var outcomes [][]closeOutcome
	for _, option := range options {
		outcome := make([]closeOutcome, 0, len(pairs))
		for _, p := range pairs {
			result, ok := matchesNumber(p.given, p.key, option.given, option.key)
			if !ok {
				return NumericResult{Comparable: false}
			}
			outcome = append(outcome, result)
		}
		outcomes = append(outcomes, outcome)
	}
	partOK := make([]bool, len(pairs))
	for i := range partOK {
		partOK[i] = true
	}
	for _, outcome := range outcomes[:len(decisive)] {
		for i, result := range outcome {
			if !result.isTrue() {
				partOK[i] = false
			}
		}
	}
	correct := true
	for _, ok := range partOK {
		if !ok {
			correct = false
			break
		}
	}
	ambiguous := false
	if !correct {
		for _, outcome := range outcomes {
			allTruthy := true
			for _, result := range outcome {
				if !result.truthy() {
					allTruthy = false
					break
				}
			}
			if allTruthy {
				ambiguous = true
				break
			}
		}
	}
	parts := make([]NumericPart, 0, len(pairs))
	for i, p := range pairs {
		parts = append(parts, NumericPart{
			Label:    p.label,
			Expected: p.key.text,
			Given:    p.given.text,
			Correct:  partOK[i],
		})
	}
	return NumericResult{Comparable: true, Correct: correct, Ambiguous: ambiguous, Parts: parts}
}

// ── small helpers ────────────────────────────────────────────────────────────

func mulRatInt(value *big.Rat, factor int64) *big.Rat {
	return new(big.Rat).Mul(value, big.NewRat(factor, 1))
}

func pow10Big(exp int64) *big.Int {
	if exp < 0 {
		panic("pow10Big: negative exponent")
	}
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(exp), nil)
}

func pow1000Big(exp int64) *big.Int {
	base := big.NewInt(1000)
	return new(big.Int).Exp(base, big.NewInt(exp), nil)
}

func pow10Rat(exp int) *big.Rat {
	if exp >= 0 {
		return new(big.Rat).SetInt(pow10Big(int64(exp)))
	}
	return new(big.Rat).SetFrac(big.NewInt(1), pow10Big(int64(-exp)))
}

func parseSignedInt(text string) int {
	negative := strings.HasPrefix(text, "-")
	trimmed := strings.TrimPrefix(strings.TrimPrefix(text, "-"), "+")
	value := 0
	for _, d := range trimmed {
		value = value*10 + int(d-'0')
	}
	if negative {
		return -value
	}
	return value
}

func firstSpaceWord(text string) string {
	if idx := strings.Index(text, " "); idx >= 0 {
		return text[:idx]
	}
	return text
}

func afterFirstSpace(text string) string {
	if idx := strings.Index(text, " "); idx >= 0 {
		return text[idx+1:]
	}
	return ""
}

func splitWords(text string) []string {
	return strings.FieldsFunc(text, isPySpace)
}

func splitOnSemicolonNewline(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return r == ';' || r == '\n'
	})
}

func findAllMatches(pattern string, text string, options ...regexp2.RegexOptions) []*regexp2.Match {
	compiled := lazyPattern(pattern, options...)
	var matches []*regexp2.Match
	m, err := compiled.FindStringMatch(text)
	if err != nil {
		return nil
	}
	for ; m != nil; m, err = compiled.FindNextMatch(m) {
		if err != nil {
			break
		}
		matches = append(matches, m)
	}
	return matches
}

func firstRuneIsAlpha(text string) bool {
	for _, r := range text {
		return unicode.IsLetter(r)
	}
	return false
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

type numericError string

func (e numericError) Error() string { return string(e) }

const (
	errInvalidGrouping = numericError("invalid digit grouping")
	errNotAnswerSized  = numericError("not an answer-sized number")
	errMixedGrouping   = numericError("mixed grouping")
	errMixedSeparators = numericError("mixed separators")
)
