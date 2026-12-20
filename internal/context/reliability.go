package context

import (
	"strings"
	"unicode"
)

// A body-only match is a lead, not evidence that the requested feature exists.
// Account for whole tokens so Redis isn't supported by "redistribute".
func (b *Brief) assess(task string) {
	if task == "" {
		return
	}
	var tokens = map[string]bool{}
	if len(b.Matches) > 0 {
		m := b.Matches[0]
		if m.Pending != "" || m.Confidence == "high" {
			return
		}
		e := m.entity
		for _, word := range splitCamelCase(e.Name + " " + e.FilePath + " " + e.DocComment) {
			tokens[concept(word)] = true
		}
		for _, w := range strings.FieldsFunc(strings.ToLower(e.BodyText), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			tokens[concept(w)] = true
		}
	}
	q := newSymbolQuery(ExtractIntent(task))
	for i, k := range q.keys {
		if tokens[k] {
			b.Matched = append(b.Matched, q.terms[i])
		} else {
			b.Missing = append(b.Missing, q.terms[i])
		}
	}
	if len(b.Matches) > 0 && (len(b.Missing) == 0 || len(b.Matched) >= 2 && b.Matches[0].Confidence != "low") {
		b.Matched, b.Missing = nil, nil
		return
	}
	b.Status = "uncertain"
	b.Next = nil
	b.Warnings = append(b.Warnings, "Insufficient evidence. Verify missing terms in source before editing.")
	if len(b.Matches) > 0 {
		b.Matches[0].Confidence = "low"
	}
}
