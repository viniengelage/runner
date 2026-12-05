// Package docs serves the documentation site's pages from the binary, so an
// agent reads the docs of the version it is talking to, with or without the
// site online.
package docs

import (
	"fmt"
	"io/fs"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Page is one page in one language.
type Page struct {
	Path        string `json:"path"` // "guides/steps", "" for the index
	Lang        string `json:"lang"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Body        string `json:"-"`
}

type Set struct {
	pages map[string]Page // lang + "|" + path
	order []string        // English paths, in the order of the files
}

const root = "site/content/docs"

var (
	frontRe   = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n`)
	includeRe = regexp.MustCompile(`<include>([^<]+)</include>`)
)

// Load reads every page of fsys (the module's embed.FS). English is x.mdx,
// Portuguese x.pt.mdx; a page missing in Portuguese falls back to English,
// as on the site.
func Load(fsys fs.FS) (*Set, error) {
	s := &Set{pages: map[string]Page{}}
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".mdx") {
			return err
		}
		raw, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(p, root+"/"), ".mdx")
		lang := "en"
		if base, ok := strings.CutSuffix(rel, ".pt"); ok {
			rel, lang = base, "pt"
		}
		if rel == "index" {
			rel = ""
		}
		page := Page{Path: rel, Lang: lang}
		body := string(raw)
		if m := frontRe.FindStringSubmatch(body); m != nil {
			for _, line := range strings.Split(m[1], "\n") {
				k, v, _ := strings.Cut(line, ":")
				switch strings.TrimSpace(k) {
				case "title":
					page.Title = strings.TrimSpace(v)
				case "description":
					page.Description = strings.TrimSpace(v)
				}
			}
			body = body[len(m[0]):]
		}
		page.Body, err = resolveIncludes(fsys, path.Dir(p), body)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		s.pages[lang+"|"+rel] = page
		if lang == "en" {
			s.order = append(s.order, rel)
		}
		return nil
	})
	return s, err
}

func resolveIncludes(fsys fs.FS, dir, body string) (string, error) {
	var failed error
	out := includeRe.ReplaceAllStringFunc(body, func(tag string) string {
		target := path.Clean(path.Join(dir, includeRe.FindStringSubmatch(tag)[1]))
		b, err := fs.ReadFile(fsys, target)
		if err != nil {
			failed = err
			return tag
		}
		// The included file's own h1 repeats the page title.
		text := string(b)
		if strings.HasPrefix(text, "# ") {
			_, text, _ = strings.Cut(text, "\n")
		}
		return strings.TrimSpace(text)
	})
	return out, failed
}

func normLang(lang string) string {
	if strings.HasPrefix(strings.ToLower(lang), "pt") {
		return "pt"
	}
	return "en"
}

// Get returns a page; Portuguese falls back to English when untranslated.
func (s *Set) Get(p, lang string) (Page, bool) {
	p = strings.Trim(strings.TrimSuffix(strings.TrimSuffix(p, ".mdx"), ".md"), "/")
	p = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(p, "en/"), "pt/"), "docs/")
	if p == "index" || p == "docs" {
		p = ""
	}
	lang = normLang(lang)
	if pg, ok := s.pages[lang+"|"+p]; ok {
		return pg, true
	}
	pg, ok := s.pages["en|"+p]
	return pg, ok
}

// List returns every page in one language.
func (s *Set) List(lang string) []Page {
	out := make([]Page, 0, len(s.order))
	for _, p := range s.order {
		if pg, ok := s.Get(p, lang); ok {
			out = append(out, pg)
		}
	}
	return out
}

// Hit is a search result: the page and the passage that matched.
type Hit struct {
	Page
	Snippet string  `json:"snippet"`
	Score   float64 `json:"score"`
}

// Search ranks pages by how often the query's words appear, each word weighed
// by how rare it is across pages (so "para" barely counts and "agendar"
// decides), titles counting more. Accents and case are ignored
// ("idempotencia" finds "idempotência").
// The docs are a few hundred kilobytes: a scan is fast enough, and needs no
// index to keep in step.
func (s *Set) Search(query, lang string, limit int) []Hit {
	terms := strings.Fields(fold(query))
	if len(terms) == 0 {
		return nil
	}
	pages := s.List(lang)
	titles, bodies := make([]string, len(pages)), make([]string, len(pages))
	df := make([]int, len(terms))
	for i, pg := range pages {
		titles[i], bodies[i] = fold(pg.Title+" "+pg.Description), fold(pg.Body)
		for j, t := range terms {
			if strings.Contains(titles[i], t) || strings.Contains(bodies[i], t) {
				df[j]++
			}
		}
	}
	var hits []Hit
	for i, pg := range pages {
		score, matched := 0.0, 0
		for j, t := range terms {
			n := strings.Count(bodies[i], t)
			inTitle := strings.Contains(titles[i], t)
			if n == 0 && !inTitle {
				continue
			}
			matched++
			// Count dampened: the tenth mention says less than the first.
			tf := math.Log1p(float64(n))
			if inTitle {
				tf += 3
			}
			score += tf * math.Log(1+float64(len(pages))/float64(df[j]))
		}
		if matched == 0 {
			continue
		}
		// Pages with every word beat pages with many copies of one.
		score *= float64(matched) / float64(len(terms))
		hits = append(hits, Hit{Page: pg, Score: score, Snippet: snippet(pg.Body, terms)})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// snippet returns the line around the first match, up to ~240 characters.
func snippet(body string, terms []string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		f := fold(line)
		for _, t := range terms {
			if i := strings.Index(f, t); i >= 0 {
				r := []rune(line)
				if len(r) <= 240 {
					return line
				}
				// fold keeps one rune per rune, so the index carries over.
				at := len([]rune(f[:i]))
				start := max(0, at-80)
				end := min(len(r), start+240)
				return "…" + string(r[start:end]) + "…"
			}
		}
	}
	return ""
}

var folder = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// fold lowercases and drops accents, rune for rune.
func fold(s string) string {
	out, _, err := transform.String(folder, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}
