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
	if pt, en := len(s.List("pt")), len(s.List("en")); pt < 15 || pt != en {
		t.Fatalf("%d pages in pt, %d in en", pt, en)
	}

	// The protocol page includes docs/protocol.md; the include must be resolved.
	p, ok := s.Get("referencia/protocolo", "pt")
	if !ok || strings.Contains(p.Body, "<include>") || !strings.Contains(p.Body, "Runner-Signature") {
		t.Fatalf("protocol page not resolved: ok=%v %.200q", ok, p.Body)
	}
	if strings.HasPrefix(p.Body, "# ") {
		t.Fatal("included h1 kept")
	}
	if en, _ := s.Get("/en/docs/guias/passos", "en"); en.Title != "Durable steps" {
		t.Fatalf("en title %q", en.Title)
	}
	if idx, ok := s.Get("", "pt"); !ok || idx.Title != "Introdução" {
		t.Fatalf("index: %+v", idx)
	}

	// Accents and case do not matter.
	hits := s.Search("IDEMPOTENCIA", "pt", 3)
	if len(hits) == 0 || hits[0].Path != "guias/deduplicacao" {
		t.Fatalf("search: %+v", hits)
	}
	if hits[0].Snippet == "" {
		t.Fatal("no snippet")
	}
	if got := s.Search("agendar para depois", "pt", 1); len(got) != 1 || got[0].Path != "guias/agendar" {
		t.Fatalf("common words outweighed the rare one: %+v", got)
	}
	if got := s.Search("sleep step", "en", 1); len(got) != 1 || got[0].Path != "guias/passos" {
		t.Fatalf("en search: %+v", got)
	}
}
