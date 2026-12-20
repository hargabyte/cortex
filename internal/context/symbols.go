package context

import (
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/parser"
	"github.com/anthropics/cx/internal/store"
)

// Normalize whole identifier tokens. Partial words never count as exact hits.
var concepts = func() map[string]string {
	m := map[string]string{}
	for _, group := range []string{
		"dependency dependencies dep deps", "auth authentication authenticate", "login signin",
		"change changes changed drift diff modified", "delete deleted removed remove",
		"test tests testing", "scan scanning scanned scanner", "detect detection compare comparison",
		"extract extracted extraction extracting", "exclude excludes excluding skip ignore ignored",
		"config configuration settings", "auto automatic automatically", "refresh update refreshing",
		"parse parsing parsed parser", "save saved saving persist", "search searching lookup",
		"retry retries backoff", "delay wait waiting pause", "load loading loaded", "store storage storing", "create creation",
		"suggest suggested suggestions recommend recommendations related", "score scoring ranking rank",
		"setup install installing installation", "start startup initialization initialize",
		"dir directory folder folders", "response output result results", "limit limits max maximum",
		"page pages paging pagination offset", "bytes byte", "write writes writing writable",
		"serve server serving", "download downloads downloaded downloading", "task tasks",
		"session sessions", "file files", "symbol symbols", "call calls calling", "user users",
		"token tokens", "parseerror syntaxerror", "build builder", "validate validation validating",
		"wildcard wildcards glob globs", "remember bookmark bookmarks remembered", "model models",
		"embedding embeddings vector vectors", "previous earlier older prior historical", "revision revisions commit commits",
		"patch patches edit edits", "query queries", "child subprocess", "instance process processes",
		"expand expanded expansion", "launch launching spawn spawning", "hash hashes hashing",
		"uninstall uninstalling removing", "continuation continue", "large bulk", "fallback incomplete invalid",
		"permission permissions", "reserve reservation", "request requests", "index indexing indexed",
	} {
		words := strings.Fields(group)
		for _, word := range words {
			m[word] = words[0]
		}
	}
	return m
}()

func concept(word string) string {
	if c, ok := concepts[word]; ok {
		return c
	}
	return word
}

type symbolQuery struct {
	terms, keys     []string
	explicit        map[string]bool
	phrase, acronym string
	tests           bool
}

func newSymbolQuery(intent *Intent) symbolQuery {
	q := symbolQuery{explicit: map[string]bool{}, tests: wantsTests(intent)}
	for _, mention := range intent.EntityMentions {
		q.explicit[strings.ToLower(mention)] = true
	}
	seen := map[string]bool{}
	terms := intent.Keywords
	// Also try package-qualified operations (LoadConfig -> config.Load).
	if len(intent.EntityMentions) == 1 {
		if parts := splitCamelCase(intent.EntityMentions[0]); len(parts) > 1 {
			terms = append(parts, terms...)
			seen[strings.ToLower(intent.EntityMentions[0])] = true
		}
	}
	for _, term := range terms {
		// Conversational filler should not dilute evidence from actual code terms.
		switch term {
		case "please", "decide", "decides", "belongs", "easier", "shown", "showing", "type", "allowing", "above", "when", "last", "existing", "failure", "failures", "fails", "wrong", "using", "used", "find", "code", "does", "work", "working", "want", "where", "make", "get", "should":
			continue
		}
		if seen[term] {
			continue
		}
		seen[term] = true
		q.terms = append(q.terms, term)
		q.keys = append(q.keys, concept(term))
		if len(q.terms) == 12 {
			break
		}
	}
	if len(q.terms) == 0 && len(intent.Keywords) > 0 {
		q.terms = []string{intent.Keywords[0]}
		q.keys = []string{concept(q.terms[0])}
	}
	q.phrase = strings.Join(q.terms, "")
	if len(q.terms) >= 3 {
		for _, term := range q.terms {
			r, _ := utf8.DecodeRuneInString(term)
			q.acronym += string(r)
		}
	}
	return q
}

type evidence struct {
	score  float64
	reason string
	exact  bool
}

func (q symbolQuery) rank(name, file string) evidence {
	if len(q.terms) == 0 {
		return evidence{}
	}
	lower := strings.ToLower(name)
	flat := strings.ReplaceAll(lower, "_", "")
	if lower == q.phrase || flat == q.phrase || q.explicit[lower] {
		return evidence{8, "exact symbol", true}
	}
	words := splitCamelCase(name)
	module := strings.ToLower(file)
	base := strings.TrimSuffix(path.Base(module), path.Ext(module))
	dirs := strings.Split(strings.TrimSuffix(module, path.Ext(module)), "/")
	hits, literal, contextHits, baseHits := 0, 0, 0, 0
	var matched []string
	for i, key := range q.keys {
		inName := false
		for _, word := range words {
			if word == q.terms[i] {
				literal++
			}
			if concept(word) == key || (len(key) >= 4 && strings.HasPrefix(word, key)) {
				inName = true
				break
			}
		}
		inPath := false
		for _, part := range dirs {
			if concept(part) == key || len(key) >= 4 && strings.HasPrefix(part, key) {
				inPath = true
				break
			}
		}
		if concept(base) == key || (len(key) >= 4 && strings.HasPrefix(base, key)) {
			baseHits++
		}
		if inName {
			hits++
			matched = append(matched, q.terms[i])
		} else if inPath {
			contextHits++
		}
	}
	n := len(q.terms)
	score := float64(hits)*1.4 + float64(contextHits)*0.95 + float64(baseHits)*0.38 + float64(literal)*0.22
	reason := "symbol and file match"
	switch {
	case n > 1 && literal == n && strings.Contains(flat, q.phrase):
		score += 1.7
		reason = "symbol phrase"
	case n > 1 && literal == n:
		score += 1
		reason = "all terms in symbol"
	case q.acronym != "" && (flat == q.acronym || (base == q.acronym && hits > 0)):
		score += 3.2
		reason = "acronym matches task"
	case hits == 0:
		return evidence{}
	case hits+contextHits == n:
		score += 0.8
		if contextHits == 0 {
			reason = "related symbol terms"
		}
	case hits+contextHits >= 2:
		reason = "partial match: " + strings.Join(matched, ", ")
	case n == 1:
		reason = "identifier token"
	default:
		return evidence{}
	}
	if !q.tests && (strings.HasPrefix(name, "Test") || testPath(module)) {
		score *= 0.33
	}
	// Avoid promoting a local variable above the operation it describes.
	score += 0.25 / float64(1+len(words))
	return evidence{min(7.5, score), reason, false}
}

// A comment can identify behavior even when the operation has a short
// generic name. Count distinct whole concepts and keep exact symbols ahead.
func (q symbolQuery) documented(name, file, doc string) evidence {
	m := q.rank(name, file)
	if m.exact || len(q.keys) < 3 || doc == "" {
		return m
	}
	var mask uint16
	var hits int
	for _, word := range strings.FieldsFunc(strings.ToLower(doc), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		key := concept(word)
		for i, k := range q.keys {
			if k == key {
				if mask&(1<<i) == 0 {
					mask |= 1 << i
					hits++
				}
				break
			}
		}
	}
	if hits >= 2 && (q.tests || !testPath(file)) {
		score := float64(hits) * 1.38
		if score > m.score {
			m.reason = "documentation matches task"
		}
		m.score = min(7.8, max(m.score, score)+min(m.score, score)*0.25)
	}
	return m
}

func strongEvidence(points []*EntryPoint) bool {
	if len(points) == 0 {
		return false
	}
	p := points[0]
	return p.Source == SourceExplicitMention || p.Reason == "symbol phrase" || p.Reason == "all terms in symbol" || p.Relevance >= 4.5
}

func (sc *SmartContext) symbolSeeds(intent *Intent) ([]*EntryPoint, error) {
	q := newSymbolQuery(intent)
	if len(q.terms) == 0 {
		return nil, nil
	}
	type candidate struct {
		id    string
		match evidence
		live  *store.Entity
	}
	var matches []candidate
	err := sc.store.VisitSymbols(len(q.keys) >= 3, func(id, name, file, doc string) {
		if sc.options.Overlay.replaced(file) {
			return
		}
		m := q.documented(name, file, doc)
		if m.score > 0 {
			matches = append(matches, candidate{id, m, nil})
		}
	})
	if err != nil {
		return nil, err
	}
	for _, e := range sc.options.Overlay.rows() {
		m := q.documented(e.Name, e.FilePath, e.DocComment)
		if m.score > 0 {
			matches = append(matches, candidate{e.ID, m, e})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.match.score != b.match.score {
			return a.match.score > b.match.score
		}
		if (a.live != nil) != (b.live != nil) {
			return a.live != nil
		}
		return a.id < b.id
	})
	var points []*EntryPoint
	for _, m := range matches[:min(14, len(matches))] {
		e := m.live
		if e == nil {
			e, err = sc.store.GetEntity(m.id)
			if err != nil {
				return nil, err
			}
			if e == nil {
				continue
			}
		}
		source := SourceKeywordMatch
		if m.match.exact {
			source = SourceExplicitMention
		}
		score := m.match.score
		if !m.match.exact && (e.EntityType == "var" || e.EntityType == "const") {
			score *= 0.65
		}
		points = append(points, &EntryPoint{Entity: e, ID: e.ID, Name: e.Name, Type: e.EntityType, Location: formatLocation(e), Relevance: score, Reason: m.match.reason, Source: source})
	}
	return points, nil
}

func testPath(file string) bool {
	return extract.IsTestFile(file, string(parser.LanguageFromExtension(filepath.Ext(file))))
}

func wantsTests(intent *Intent) bool {
	for _, w := range intent.Keywords {
		if w == "production" {
			return false
		}
	}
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

// diversify adjusts search ranking for ambiguous tasks. Keep exact results
// first and prevent tests or multiple symbols in one file from crowding out
// alternative production code locations.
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
