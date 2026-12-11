package mastery

import (
	"math"
	"sync"

	"github.com/dlclark/regexp2"
)

/*
Shared regular-expression infrastructure for the ported engine. DeepTutor's
grading and answer-parsing patterns use lookbehind, backreferences, and
Unicode \w/\s semantics, so they run under github.com/dlclark/regexp2 (.NET
syntax) instead of the standard library. Patterns are compiled once.

Python's re.DOTALL corresponds to regexp2's Singleline flag; Python and .NET
both let $ match before a trailing newline, so anchors translate directly.

Complements DeepTutor (https://github.com/HKUDS/DeepTutor), commit a3bbcc70b
(v1.7.5), where the Python runtime runs these patterns through its own re
module.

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

// lazyPattern compiles a regexp2 pattern once and caches it.
func lazyPattern(pattern string, options ...regexp2.RegexOptions) *regexp2.Regexp {
	return compiledPattern(pattern, joinOptions(options...))
}

func joinOptions(options ...regexp2.RegexOptions) regexp2.RegexOptions {
	merged := regexp2.None
	for _, option := range options {
		merged |= option
	}
	return merged
}

var (
	patternCacheMu sync.Mutex
	patternCache   = map[string]*regexp2.Regexp{}
)

func compiledPattern(pattern string, options regexp2.RegexOptions) *regexp2.Regexp {
	key := string(rune(options)) + "\x00" + pattern
	patternCacheMu.Lock()
	defer patternCacheMu.Unlock()
	if cached, ok := patternCache[key]; ok {
		return cached
	}
	compiled := regexp2.MustCompile(pattern, options)
	patternCache[key] = compiled
	return compiled
}

// matchString reports whether pattern matches the whole string, replicating
// re.fullmatch via \A(?:…)\z anchoring.
func fullMatchString(pattern string, value string, options ...regexp2.RegexOptions) bool {
	compiled := lazyPattern(`\A(?:`+pattern+`)\z`, options...)
	matched, err := compiled.MatchString(value)
	return err == nil && matched
}

// firstMatch runs pattern against value and returns the match or nil.
func firstMatch(pattern string, value string, options ...regexp2.RegexOptions) (*regexp2.Match, error) {
	return lazyPattern(pattern, options...).FindStringMatch(value)
}

// matchAnchored runs pattern against value anchored at the start, replicating
// re.match (match need not consume the whole string).
func matchAnchored(pattern string, value string, options ...regexp2.RegexOptions) (*regexp2.Match, error) {
	return lazyPattern(`\A(?:`+pattern+`)`, options...).FindStringMatch(value)
}

// searchDynamic is firstMatch for a pattern built at runtime around
// caller-supplied text, such as an option label. It is deliberately not
// cached: labels are model output, so the set of such patterns has no bound,
// and each one is used for the single call that built it.
func searchDynamic(pattern string, value string, options ...regexp2.RegexOptions) (*regexp2.Match, error) {
	compiled, err := regexp2.Compile(pattern, joinOptions(options...))
	if err != nil {
		return nil, err
	}
	return compiled.FindStringMatch(value)
}

// fullMatchDynamic is searchDynamic anchored at both ends, like re.fullmatch.
func fullMatchDynamic(pattern string, value string, options ...regexp2.RegexOptions) (bool, error) {
	compiled, err := regexp2.Compile(`\A(?:`+pattern+`)\z`, joinOptions(options...))
	if err != nil {
		return false, err
	}
	matched, err := compiled.MatchString(value)
	return matched, err
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
