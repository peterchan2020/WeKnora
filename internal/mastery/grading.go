package mastery

import (
	"strings"
	"unicode"
)

/*
Deterministic answer grading + coarse error classification for Mastery Path.

Ported from DeepTutor (https://github.com/HKUDS/DeepTutor), file
deeptutor/learning/grading.py, commit a3bbcc70b (v1.7.5).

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

// GradeAnswer grades user answer against expected answer. questionType is one
// of "choice", "short", "open"; anything else grades false. Returns whether
// the answer is correct.
func GradeAnswer(userAnswer, expectedAnswer, questionType string) bool {
	user := PyLower(PyStrip(userAnswer))
	expected := PyLower(PyStrip(expectedAnswer))

	if expected == "" {
		return false
	}

	switch questionType {
	case "choice":
		return strings.ReplaceAll(user, " ", "") == strings.ReplaceAll(expected, " ", "")

	case "short":
		if user == expected {
			return true
		}
		// A numeric key is never fuzzy-matched: "1250.60" is not "1250.50".
		// Without a verdict, ambiguous readings fail closed like every miss.
		if numericParts(expected) != nil {
			return NumericEquivalent(user, expected).Correct
		}
		// A changed digit is never a typo: "1.240,-" is not "1.250,-".
		if stripNonDigits(user) != stripNonDigits(expected) {
			return false
		}
		// len compares characters, not bytes.
		if len([]rune(expected)) <= 30 {
			return SimilarityRatio(user, expected) >= 0.85
		}
		return false

	case "open":
		keywords := openKeywords(expected)
		if len(keywords) == 0 {
			return false
		}
		matched := 0
		for _, keyword := range keywords {
			if strings.Contains(user, keyword) {
				matched++
			}
		}
		return float64(matched)/float64(len(keywords)) >= 0.6
	}
	return false
}

// openKeywords splits an expected answer on commas, semicolons, CJK
// punctuation, and newlines.
func openKeywords(expected string) []string {
	keywords := []string{}
	for _, field := range strings.FieldsFunc(expected, func(r rune) bool {
		return r == ',' || r == ';' || r == '，' || r == '；' || r == '。' || r == '\n'
	}) {
		keyword := PyStrip(field)
		if keyword != "" {
			keywords = append(keywords, keyword)
		}
	}
	return keywords
}

// stripNonDigits removes everything that is not a decimal digit, mirroring
// re.sub(r"\D", "", text) with Python's Unicode \d semantics.
func stripNonDigits(text string) string {
	var b strings.Builder
	for _, r := range text {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ClassifyError is the coarse error classification for a wrong answer. A
// blank answer signals the student did not know (metacognitive); anything
// else is treated as a wrong application. The richer four-type taxonomy is
// assigned later by the LLM in the error-diagnosis stage.
func ClassifyError(userAnswer string) ErrorType {
	if PyStrip(userAnswer) == "" {
		return ErrorMetacognitive
	}
	return ErrorApplication
}
