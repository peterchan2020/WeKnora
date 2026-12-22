package mastery

// What a route may not say where the learner reads it.
//
// A route is read before anything is answered: its description, its module
// names and objectives, its objective names, and the title of every card a
// question travels on. A design that writes there what a question on the
// objective comes to — the handling to choose and the balances it leaves —
// hands the learner the answer before the question is asked. So a design
// keeps, beside each objective, what a question on it comes to and what makes
// an answer right (KnowledgePoint.KeyAnswer and GradingBasis): the server's
// alone, never on a card and never in a route. Every learner-facing text of
// the route is read against them; one that states a key is sent back to be
// written again and, failing that, shown without the sentences that say it.

import "strings"

// KeyAnswerRunes and GradingBasisRunes bound what a design keeps of an
// objective's private key and of the basis an answer on it is judged by.
const (
	KeyAnswerRunes    = 120
	GradingBasisRunes = 300
	// guardableKeyRunes is how long a private key has to be, normalized, to
	// be read in a learner-facing text. A word or two — "回滚", "commit" —
	// is on every page of the material as something else, and a route that
	// named an objective by it would be refused for nothing.
	guardableKeyRunes = 6
)

// ObjectiveKeys is what a design kept of one objective for the server alone:
// what a question on it comes to, and what makes an answer right. Only the
// keys specific enough to be read in a text are returned; the rest stay on
// the objective and guard nothing.
func ObjectiveKeys(kp *KnowledgePoint) []string {
	if kp == nil {
		return nil
	}
	var keys []string
	for _, key := range []string{kp.KeyAnswer, kp.GradingBasis} {
		key = PyStrip(key)
		if len([]rune(normalizeAnswer(key))) >= guardableKeyRunes {
			keys = append(keys, key)
		}
	}
	return keys
}

// RouteKeys is every guardable key of a route's objectives, each once.
func RouteKeys(modules []*LearningModule) []string {
	var keys []string
	seen := map[string]bool{}
	for _, module := range modules {
		if module == nil {
			continue
		}
		for _, kp := range module.KnowledgePoints {
			for _, key := range ObjectiveKeys(kp) {
				if normalized := normalizeAnswer(key); !seen[normalized] {
					seen[normalized] = true
					keys = append(keys, key)
				}
			}
		}
	}
	return keys
}

// keyNumbers is every number of two or more digits a key names, each once.
func keyNumbers(key string) []string {
	var numbers []string
	seen := map[string]bool{}
	for _, number := range questionDigits.FindAllString(key, -1) {
		if len(strings.ReplaceAll(number, ".", "")) < guardableDigits || seen[number] {
			continue
		}
		seen[number] = true
		numbers = append(numbers, number)
	}
	return numbers
}

// keyStated reports whether text states a private key or a question's key.
// As it is written, it is stated (AnswerStated). A key that names numbers is
// stated wherever every one of them is stated as a result — "余额恢复为
// A=500、B=300" gives away "整笔回退，A=500、B=300" whatever words stand
// around the numbers. A key said again in other words is stated where the
// text carries enough of its pairs of neighbouring characters; a key that
// names numbers has to carry them as numbers too, since a unit word alone
// ("minutes", "percentage") is most of such a key and says nothing of it.
func keyStated(text, key string) bool {
	if AnswerStated(text, key) {
		return true
	}
	numbers := keyNumbers(key)
	if len(numbers) == 0 {
		return answerRestated(text, key)
	}
	stated, present := true, true
	for _, number := range numbers {
		if !numberStatedAsResult(text, number) {
			stated = false
		}
		if !statesNumber(text, number) {
			present = false
		}
	}
	return stated || (present && answerRestated(text, key))
}

// RouteLeak is one learner-facing text of a route that states a private key.
type RouteLeak struct {
	// Field names where the learner reads it: "description", a module's
	// "name", "objective", "stage" or "stage_goal", or an objective's "name".
	Field string
	// Text is what it says.
	Text string
	// Key is the private key it states.
	Key string
}

// RouteLeaks is every learner-facing text of a route that states one of the
// keys — the route's own private keys and any others handed in (the worked
// answer of a route cut from a problem).
func RouteLeaks(modules []*LearningModule, description string, extra []string) []RouteLeak {
	keys := append(RouteKeys(modules), extra...)
	if len(keys) == 0 {
		return nil
	}
	var leaks []RouteLeak
	read := func(field, text string) {
		text = PyStrip(text)
		if text == "" {
			return
		}
		for _, key := range keys {
			if keyStated(text, key) {
				leaks = append(leaks, RouteLeak{Field: field, Text: text, Key: key})
				return
			}
		}
	}
	read("description", description)
	for _, module := range modules {
		if module == nil {
			continue
		}
		read("module name", module.Name)
		read("module objective", module.Objective)
		read("module stage", module.Stage)
		read("module stage goal", module.StageGoal)
		for _, kp := range module.KnowledgePoints {
			read("objective name", kp.Name)
		}
	}
	return leaks
}

// CleanRoute takes out of a route's learner-facing texts every sentence that
// states a key, and reports what it took out. The route is changed in place.
// A name left with nothing is named for what it is — the objective or the
// module — in the language the route is written in, so that nothing stored
// is ever nameless; every other text left with nothing is left empty.
func CleanRoute(modules []*LearningModule, description string, extra []string, language string) (string, []RouteLeak) {
	keys := append(RouteKeys(modules), extra...)
	if len(keys) == 0 {
		return description, nil
	}
	leaks := RouteLeaks(modules, description, extra)
	if len(leaks) == 0 {
		return description, nil
	}
	clean := func(text string) string { return withoutStated(text, keys, keyStated) }
	named := func(text, fallback string) string {
		if kept := PyStrip(clean(text)); kept != "" {
			return kept
		}
		return fallback
	}
	description = clean(description)
	for _, module := range modules {
		if module == nil {
			continue
		}
		module.Name = named(module.Name, pickText("本模块", "This module", language))
		module.Objective = clean(module.Objective)
		module.Stage = clean(module.Stage)
		module.StageGoal = clean(module.StageGoal)
		for _, kp := range module.KnowledgePoints {
			kp.Name = named(kp.Name, pickText("本目标", "This objective", language))
		}
	}
	return description, leaks
}

// LeakMessage is what a design whose route states a key is told: where the
// learner reads it, and what it has to say instead.
func LeakMessage(leaks []RouteLeak) string {
	var told []string
	for _, leak := range leaks {
		told = append(told, "the "+leak.Field+" \""+clampRunes(leak.Text, 80)+"\"")
	}
	return "The learner reads " + strings.Join(told, "; ") + " before answering anything, and it states " +
		"what a question on the route comes to — the answer, the final values or the handling to choose. " +
		"Write in every name, objective and description what the learner has to be able to do or judge, " +
		"never what it comes to: no final values, no chosen handling, no outcome. Keep what a question " +
		"comes to in key_answer and grading_basis alone."
}

// ── what the learner reads of a stored route ─────────────────────────────────

// PrivateKeys is every private key of the path's route.
func (p *LearningProgress) PrivateKeys() []string {
	if p == nil {
		return nil
	}
	return RouteKeys(p.Modules)
}

// SafeText is learner-facing text as the learner may read it: without the
// sentences that state one of the route's private keys. Text that states
// none is returned as it is, and so is every text of a route that keeps none.
func (p *LearningProgress) SafeText(text string) string {
	keys := p.PrivateKeys()
	if PyStrip(text) == "" || len(keys) == 0 {
		return text
	}
	return withoutStated(text, keys, keyStated)
}

// SafeName is SafeText for a text that has to say something: what is left
// when the key was all it said, else the fallback — which is itself read, so
// that a fallback can never be the leak.
func (p *LearningProgress) SafeName(text, fallback string) string {
	safe := PyStrip(p.SafeText(text))
	if safe != "" {
		return safe
	}
	if safe := PyStrip(p.SafeText(fallback)); safe != "" {
		return safe
	}
	return fallback
}

// ObjectiveFallback and ModuleFallback name an objective and a module whose
// own name stated nothing but a key, in the language the learner writes in.
func (p *LearningProgress) ObjectiveFallback() string {
	return pickText("本目标", "This objective", p.LearnerLanguage)
}

func (p *LearningProgress) ModuleFallback() string {
	return pickText("本模块", "This module", p.LearnerLanguage)
}

// ── what a question finds already said ───────────────────────────────────────

// LearnerReadTexts is what the learner has read of a route around one
// objective: the module it stands in and the objective itself, as the route
// card, the status and the question card name them.
func LearnerReadTexts(progress *LearningProgress, kpID string) []string {
	if progress == nil {
		return nil
	}
	var texts []string
	for _, module := range progress.Modules {
		for _, kp := range module.KnowledgePoints {
			if kp.ID != kpID {
				continue
			}
			texts = append(texts, module.Name, module.Objective, module.Stage, module.StageGoal, kp.Name)
			if kp.Page != nil {
				texts = append(texts, kp.Page.Idea, kp.Page.Summary)
			}
			return texts
		}
	}
	return texts
}

// QuestionKeySeen reports whether the route the learner has read already
// states the key of a question posed on it: the route named the handling or
// the values the question asks for, so answering it shows nothing the
// learner could not read off their own route. Such a question is practice
// with the answer in view — the dialogues showed a route whose objective was
// named "一条更新失败时整笔转账回退，余额恢复为 A=500、B=300" and a first
// question asking for exactly that — and is never an independent attempt.
func QuestionKeySeen(progress *LearningProgress, question *PendingQuestion) bool {
	if progress == nil || question == nil {
		return false
	}
	keys := QuestionAnswerKeys(question)
	if len(keys) == 0 {
		return false
	}
	for _, text := range LearnerReadTexts(progress, question.KnowledgePointID) {
		if PyStrip(text) == "" {
			continue
		}
		for _, key := range keys {
			if keyStated(text, key) {
				return true
			}
		}
	}
	return false
}
