package docs_test

import (
	"strings"
	"testing"

	"github.com/viniengelage/runner"
	"github.com/viniengelage/runner/internal/docs"
)

func TestDocs(t *testing.T) {
	s, err := docs.Load(runner.Docs)
	if err != nil {
		t.Fatal(err)
	}
	if en, pt := len(s.List("en")), len(s.List("pt")); en < 15 || pt != en {
		t.Fatalf("%d pages in pt, %d in en", pt, en)
	}

	// Both protocol pages include docs/protocol(.pt-BR).md; the include must be resolved.
	for lang, word := range map[string]string{"en": "Overview", "pt": "Visão geral"} {
		p, ok := s.Get("reference/protocol", lang)
		if !ok || strings.Contains(p.Body, "<include>") || !strings.Contains(p.Body, "Runner-Signature") || !strings.Contains(p.Body, word) {
			t.Fatalf("%s protocol page not resolved: ok=%v %.200q", lang, ok, p.Body)
		}
		if strings.HasPrefix(p.Body, "# ") {
			t.Fatal("included h1 kept")
		}
	}
	if en, _ := s.Get("/en/docs/guides/steps", "en"); en.Title != "Durable steps" {
		t.Fatalf("en title %q", en.Title)
	}
	if pt, _ := s.Get("guides/steps", "pt-BR"); pt.Title != "Passos duráveis" {
		t.Fatalf("pt title %q", pt.Title)
	}
	if idx, ok := s.Get("", ""); !ok || idx.Lang != "en" {
		t.Fatalf("index: %+v", idx)
	}

	// Accents and case do not matter.
	hits := s.Search("IDEMPOTENCIA", "pt", 3)
	if len(hits) == 0 || hits[0].Path != "guides/deduplication" {
		t.Fatalf("search: %+v", hits)
	}
	if hits[0].Snippet == "" {
		t.Fatal("no snippet")
	}
	if got := s.Search("agendar para depois", "pt", 1); len(got) != 1 || got[0].Path != "guides/schedule" {
		t.Fatalf("common words outweighed the rare one: %+v", got)
	}
	if got := s.Search("sleep step", "en", 1); len(got) != 1 || got[0].Path != "guides/steps" {
		t.Fatalf("en search: %+v", got)
	}
}
