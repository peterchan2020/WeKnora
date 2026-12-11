package mastery

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

/*
This file complements the ported engine with helpers that replicate Python
standard-library semantics the engine relies on.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5), where these behaviours are provided by the Python runtime itself.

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

// PyRound replicates Python's round(value, digits): correct rounding of the
// exact binary value to digits decimal places, ties resolved to the even
// multiple. Go's strconv formats the exact decimal expansion of a float64 and
// applies the same half-to-even rule, so round-tripping through it reproduces
// CPython's _Py_dg_dtoa result. Golden vectors in testdata/golden lock this in.
func PyRound(value float64, digits int) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	if digits < 0 {
		return pyRoundToPowerOfTen(value, -digits)
	}
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', digits, 64), 64)
	if err != nil {
		return value
	}
	return rounded
}

// pyRoundToPowerOfTen is round(value, -places): the multiple of 10**places
// nearest to the exact value, half to even. strconv has no mode for a positive
// power of ten, so the quotient is rounded in exact arithmetic and converted
// back with Go's nearest-even conversion, the same one CPython applies.
func pyRoundToPowerOfTen(value float64, places int) float64 {
	exact := new(big.Rat).SetFloat64(value)
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(places)), nil)
	divisor := new(big.Int).Mul(exact.Denom(), scale)
	quotient, remainder := new(big.Int).QuoRem(new(big.Int).Abs(exact.Num()), divisor, new(big.Int))
	twice := new(big.Int).Mul(remainder, big.NewInt(2))
	if twice.Cmp(divisor) > 0 || twice.Cmp(divisor) == 0 && quotient.Bit(0) == 1 {
		quotient.Add(quotient, big.NewInt(1))
	}
	quotient.Mul(quotient, scale)
	if exact.Sign() < 0 {
		quotient.Neg(quotient)
	}
	result, _ := new(big.Float).SetInt(quotient).Float64()
	if result == 0 && math.Signbit(value) {
		return math.Copysign(0, -1)
	}
	return result
}

// PyRoundToInt replicates Python's one-argument round(value), which returns an
// int via the same half-to-even rule. Values outside the int range saturate:
// the engine only rounds small day/hour counts, and Python would return an
// arbitrary-precision int there anyway.
func PyRoundToInt(value float64) int {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	rounded, err := strconv.Atoi(strconv.FormatFloat(value, 'f', 0, 64))
	if err == nil {
		return rounded
	}
	if math.Signbit(value) {
		return math.MinInt
	}
	return math.MaxInt
}

// PyLower replicates Python str.lower() (Unicode lowercase mapping, e.g.
// "Straße" keeps "ß"). Used where the engine calls str.lower().
func PyLower(value string) string {
	// A fresh Caser per call: a Caser carries per-call state and must not be
	// shared between goroutines.
	return cases.Lower(language.Und).String(value)
}

// PyFold replicates Python str.casefold() (full case folding, e.g. "ß" →
// "ss"). Used where the engine calls str.casefold().
func PyFold(value string) string {
	return strings.Map(cherokeeFolded, cases.Fold().String(value))
}

// cherokeeFolded rewrites the Cherokee results of x/text's folding onto the
// characters str.casefold() returns. Cherokee is the one script that folds
// the other way round from every other: since Unicode 8.0 its case-folded
// form is the capital (U+13A0–U+13F5), while x/text folds it to the small
// letters. The six capitals U+13F0–U+13F5 it lowers onto their small letters
// (U+13F8–U+13FD) instead; those fold back up to the capital as well.
func cherokeeFolded(r rune) rune {
	switch {
	case r >= 0x13F8 && r <= 0x13FD:
		return r - (0x13F8 - 0x13F0)
	case r >= 0xAB70 && r <= 0xABBF:
		return r + (0x13A0 - 0xAB70)
	}
	return r
}

// PyUpper replicates Python str.upper() (Unicode uppercase mapping).
func PyUpper(value string) string {
	return cases.Upper(language.Und).String(value)
}

// isPySpace reports the characters str.strip(), str.split() and \s treat as
// whitespace: Go's unicode.IsSpace set plus the four C0 separators
// U+001C–U+001F, which Python counts as whitespace and regexp2's \s does not.
func isPySpace(r rune) bool {
	return unicode.IsSpace(r) || r >= 0x1C && r <= 0x1F
}

// PyStrip replicates str.strip(): leading and trailing Unicode whitespace,
// in Python's definition (see isPySpace).
func PyStrip(value string) string {
	return strings.TrimFunc(value, isPySpace)
}

// pyTruthy reports whether a decoded JSON value is truthy the way Python sees
// it: None, False, an empty string or container, and a zero number are falsy.
func pyTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case float64:
		return typed != 0
	case int:
		return typed != 0
	case json.Number:
		// Only the value matters, so a literal that overflows or underflows
		// float64 still classifies by where it tends.
		number, _ := typed.Float64()
		return number != 0
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	case *OrderedObject:
		return typed.Len() > 0
	}
	return true
}

// pyInt replicates int(value) for a decoded JSON value: a bool counts as 0 or
// 1, a number truncates toward zero, and a string has to be an integer
// literal. Anything else is an error, as it raises upstream. The result
// saturates at the int range, where Python would keep a bigger integer.
func pyInt(value any) (int, error) {
	switch typed := value.(type) {
	case bool:
		if typed {
			return 1, nil
		}
		return 0, nil
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, fmt.Errorf("cannot convert %s to an integer", pyFloatStr(typed))
		}
		if typed >= math.MaxInt {
			return math.MaxInt, nil
		}
		if typed <= math.MinInt {
			return math.MinInt, nil
		}
		return int(typed), nil
	case int:
		return typed, nil
	case json.Number:
		text := typed.String()
		if !strings.ContainsAny(text, ".eE") {
			integer, err := strconv.ParseInt(text, 10, 64)
			if err == nil {
				return int(integer), nil
			}
			if strings.HasPrefix(text, "-") {
				return math.MinInt, nil
			}
			return math.MaxInt, nil
		}
		number, _ := typed.Float64()
		return pyInt(number)
	case string:
		integer, err := strconv.Atoi(PyStrip(typed))
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return 0, fmt.Errorf("invalid literal for int() with base 10: %q", typed)
		}
		return integer, nil
	}
	return 0, fmt.Errorf("cannot convert %T to an integer", value)
}

// PyStripChars replicates str.strip(chars): removes every leading/trailing
// character whose rune is in chars.
func PyStripChars(value, chars string) string {
	return strings.Trim(value, chars)
}

// PyAlnum reports whether the (single-rune) string is alphanumeric, matching
// str.isalnum() for the engine's inputs (letters, digits, and other numerics).
func PyAlnum(value string) bool {
	runes := []rune(value)
	if len(runes) != 1 {
		return false
	}
	r := runes[0]
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsNumber(r)
}

// pyEscapeSpecial lists the characters re.escape backslash-escapes; every
// other character passes through unchanged (Python 3.7+).
const pyEscapeSpecial = `()[]{}?*+-|^$\.&~# ` + "\t\n\r\v\f"

// PyEscape replicates Python re.escape: only characters that can carry a
// special meaning in a pattern are escaped, so non-ASCII text such as a
// Chinese option label is quoted verbatim.
func PyEscape(value string) string {
	var b strings.Builder
	for _, r := range value {
		if strings.ContainsRune(pyEscapeSpecial, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
