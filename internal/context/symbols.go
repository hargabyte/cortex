package context

import (
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/parser"
	"github.com/anthropics/cx/internal/store"
)

// Search both identifiers and their enclosing module. A task often
// names the module and the operation in the opposite order to the code.
func (sc *SmartContext) symbolSeeds(intent *Intent) ([]*EntryPoint, error) {
	terms := intent.Keywords
	if len(terms) == 0 {
		return nil, nil
	}
	terms = terms[:min(len(terms), 8)]
	phrase := strings.Join(terms, "")
	words := append([]string(nil), terms...)
	for _, mention := range intent.EntityMentions {
		if strings.EqualFold(mention, phrase) {
			parts := splitCamelCase(mention)
			if len(parts) > 1 {
				words = parts
			}
			break
		}
	}
	for i, word := range words {
		for _, suffix := range []string{"ation", "ion", "ing", "age", "s"} {
			if len(word) >= 4+len(suffix) && strings.HasSuffix(word, suffix) {
				word = strings.TrimSuffix(word, suffix)
				break
			}
		}
		// Common long terms have abbreviated counterparts in identifiers.
		if utf8.RuneCountInString(word) >= 8 {
			word = string([]rune(word)[:4])
		}
		words[i] = word
	}
	type candidate struct {
		id     string
		score  float64
		reason string
	}
	var matches []candidate
	acronym := ""
	if len(terms) >= 3 {
		for _, term := range terms {
			r, _ := utf8.DecodeRuneInString(term)
			acronym += string(r)
		}
	}
	err := sc.store.VisitSymbols(func(id, name, path string) {
		lower := strings.ToLower(name)
		flat := strings.ReplaceAll(lower, "_", "")
		module := strings.ToLower(path)
		hits, contextHits := 0, 0
		for _, word := range words {
			if strings.Contains(flat, word) {
				hits++
			} else if strings.Contains(module, word) {
				contextHits++
			}
		}
		base := strings.TrimSuffix(filepath.Base(module), filepath.Ext(module))
		var score float64
		reason := "symbol and file match"
		switch {
		case lower == phrase || flat == phrase:
			score = 5
			reason = "exact symbol"
		case len(terms) > 1 && strings.Contains(flat, phrase):
			score = 4
			reason = "symbol phrase"
		case acronym != "" && (flat == acronym || strings.TrimSuffix(filepath.Base(module), filepath.Ext(module)) == acronym && strings.Contains(flat, terms[len(terms)-1])):
			score = 3.6
			reason = "acronym matches task"
		case len(words) > 1 && hits == len(words):
			score = 3.5
			reason = "all terms in symbol"
		case hits > 0 && hits+contextHits == len(words):
			score = 3
		case len(words) > 1 && hits > 0 && matchesConcept(words, flat, module):
			score = 2.8
			reason = "related operation in matching module"
		case len(words) >= 3 && hits >= 2:
			score = 2.5
			reason = "multiple terms in symbol"
		default:
			for _, term := range terms {
				if lower == term {
					score = 2
					reason = "exact term"
					break
				}
			}
		}
		if score == 0 {
			return
		}
		if score < 5 && !wantsTests(intent) && (strings.HasPrefix(name, "Test") || testPath(module)) {
			score *= 0.6
		}
		if hits > 0 && len(words) >= 2 && score < 4 {
			// Prefer definitions in a module named for the subject.
			for _, word := range words {
				if strings.HasPrefix(base, word) || (len(base) >= 3 && strings.HasPrefix(word, strings.TrimSuffix(base, "s"))) {
					score += 0.38
				} else if strings.Contains(module, word) {
					score += 0.1
				}
			}
		}
		if score < 4 {
			for _, term := range terms {
				if strings.Contains(flat, term) {
					score += 0.08
				}
			}
		}
		score += 0.1 / float64(1+len(name))
		matches = append(matches, candidate{id, score, reason})
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].id < matches[j].id
	})
	var points []*EntryPoint
	for _, m := range matches[:min(10, len(matches))] {
		e, err := sc.store.GetEntity(m.id)
		if err != nil {
			return nil, err
		}
		if e == nil {
			continue
		}
		points = append(points, &EntryPoint{Entity: e, ID: e.ID, Name: e.Name, Type: e.EntityType, Location: formatLocation(e), Relevance: m.score, Reason: m.reason, Source: SourceExplicitMention})
	}
	return points, nil
}

func testPath(file string) bool {
	return extract.IsTestFile(file, string(parser.LanguageFromExtension(filepath.Ext(file))))
}

func wantsTests(intent *Intent) bool {
	if intent.ActionVerb == "test" {
		return true
	}
	for _, word := range intent.Keywords {
		if word == "test" || word == "tests" {
			return true
		}
	}
	return false
}

// Common task vocabulary often differs from code vocabulary. Require a
// literal hit too, so a synonym alone cannot pull an unrelated module in.
func matchesConcept(words []string, name, path string) bool {
	for _, word := range words {
		if strings.Contains(name, word) || strings.Contains(path, word) {
			continue
		}
		var aliases []string
		switch word {
		case "change", "changes", "changed":
			aliases = []string{"diff", "drift", "modified"}
		case "detect", "detection":
			aliases = []string{"compare", "check", "discover"}
		case "login", "signin":
			aliases = []string{"authenticate", "signin", "login"}
		case "remove", "delete":
			aliases = []string{"delete", "remove"}
		case "retry", "retries":
			aliases = []string{"retry", "backoff"}
		default:
			return false
		}
		found := false
		for _, a := range aliases {
			if strings.Contains(name, a) || strings.Contains(path, a) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func textEvidence(e *store.Entity, intent *Intent) float64 {
	if len(intent.Keywords) == 0 {
		return 0
	}
	name := strings.ToLower(e.Name)
	body := strings.ToLower(e.DocComment + " " + e.BodyText)
	var hits float64
	for _, term := range intent.Keywords {
		if strings.Contains(name, term) {
			hits += 1.5
		} else if strings.Contains(body, term) {
			hits++
		}
	}
	score := hits / float64(len(intent.Keywords))
	if !wantsTests(intent) && testPath(e.FilePath) {
		score -= 0.8
	}
	return score
}

// Reserve some of the first page for alternate locations on ambiguous
// searches. Preserve exact matches and the strongest result in each file.
func diversify(points []*EntryPoint, intent *Intent) []*EntryPoint {
	if len(points) < 3 || len(intent.Keywords) < 2 {
		return points
	}
	seen := map[string]bool{}
	var first, rest []*EntryPoint
	for _, ep := range points {
		if ep.Entity == nil {
			first = append(first, ep)
			continue
		}
		path := ep.Entity.FilePath
		if seen[path] && ep.Reason != "exact symbol" {
			rest = append(rest, ep)
		} else {
			first = append(first, ep)
		}
		seen[path] = true
	}
	// Keep additional strong hits ahead of low-confidence alternatives.
	n := min(3, len(first))
	head := append([]*EntryPoint{}, first[:n]...)
	return append(append(head, rest...), first[n:]...)
}
