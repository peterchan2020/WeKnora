// Package config loads WeKnora runtime configuration.
package config

import (
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// ResolveCustomAgentPrompts resolves inherited references at request time. Explicit
// text always wins, including legacy saved prompts; never rewrite user content.
// References are scoped to their field/mode so a context template cannot become
// system instructions just because it has a matching ID.
func (c *Config) ResolveCustomAgentPrompts(agent *types.CustomAgent) (system, context string) {
	if agent == nil {
		return "", ""
	}
	system, context = agent.Config.SystemPrompt, agent.Config.ContextTemplate
	if c == nil || c.PromptTemplates == nil {
		return
	}
	resolve := func(body, id string, templates []PromptTemplate) string {
		if body != "" || id == "" {
			return body
		}
		for _, template := range templates {
			if template.ID == id {
				return template.Content
			}
		}
		return ""
	}
	list := c.PromptTemplates.SystemPrompt
	if agent.IsAgentMode() {
		list = c.PromptTemplates.AgentSystemPrompt
	}
	system = resolve(system, agent.Config.SystemPromptID, list)
	context = resolve(context, agent.Config.ContextTemplateID, c.PromptTemplates.ContextTemplate)
	return
}

// ResolveCustomAgentPromptsInLanguage is ResolveCustomAgentPrompts for a reader
// of the given language. An agent that uses a system prompt template as it
// ships — by its id, or as the template's own text, which is what a seeded or
// saved built-in agent carries — reads the text the template holds for that
// language, when it holds one. Text the agent's owner wrote or changed stays
// theirs in every language.
func (c *Config) ResolveCustomAgentPromptsInLanguage(
	agent *types.CustomAgent, language string,
) (system, context string) {
	system, context = c.ResolveCustomAgentPrompts(agent)
	if agent == nil || !agent.IsAgentMode() || language == "" || c == nil || c.PromptTemplates == nil {
		return system, context
	}
	template := templateInUse(c.PromptTemplates.AgentSystemPrompt, agent.Config.SystemPromptID, system)
	if template == nil {
		return system, context
	}
	if localized := localizedTemplateContent(template.I18n, language); localized != "" {
		system = localized
	}
	return system, context
}

// templateInUse is the template an agent's system prompt comes from unmodified:
// the one its id names while the agent's own text is empty or is that
// template's, or else the one whose text the agent carries. nil when the text
// is the agent's own, and for a template nothing names.
func templateInUse(templates []PromptTemplate, id, body string) *PromptTemplate {
	if body == "" && id == "" {
		return nil
	}
	for i := range templates {
		if id != "" && templates[i].ID == id && (body == "" || body == templates[i].Content) {
			return &templates[i]
		}
	}
	if body == "" {
		return nil
	}
	// Several templates may share a text; which one is named makes no
	// difference to what it says.
	for i := range templates {
		if templates[i].Content != "" && templates[i].Content == body {
			return &templates[i]
		}
	}
	return nil
}

// localizedTemplateContent is the text a template holds for a language: the
// locale's own, else that of another locale in the same language. Never
// another language's — a template with no text for this one is read in its
// default content.
func localizedTemplateContent(i18n map[string]PromptTemplateI18n, language string) string {
	if entry, ok := i18n[language]; ok && entry.Content != "" {
		return entry.Content
	}
	base, _, _ := strings.Cut(language, "-")
	if base == "" {
		return ""
	}
	// "zh", "zh-TW" and "zh-HK" read the zh-CN text rather than the English one.
	var locales []string
	for locale, entry := range i18n {
		if strings.HasPrefix(locale, base) && entry.Content != "" {
			locales = append(locales, locale)
		}
	}
	sort.Strings(locales)
	if len(locales) == 0 {
		return ""
	}
	return i18n[locales[0]].Content
}
