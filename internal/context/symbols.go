package context

import (
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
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
		if score < 5 && intent.ActionVerb != "test" && (strings.HasPrefix(name, "Test") || strings.Contains(module, "_test.")) {
			score *= 0.6
		}
		if hits > 0 && len(words) >= 2 && score < 4 {
			// Prefer definitions in a module named for the subject.
			for _, word := range words {
				if strings.Contains(module, word) {
					score += 0.1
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
