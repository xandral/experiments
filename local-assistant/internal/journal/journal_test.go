package journal

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/xandral/experiments/local-assistant/internal/ollama"
)

func TestNewJournal(t *testing.T) {
	j, err := NewJournal("")
	if err != nil {
		t.Fatalf("failed to create journal: %v", err)
	}

	if j.dir == "" {
		t.Fatal("expected journal directory to be set")
	}

	if _, err := os.Stat(j.dir); err != nil {
		t.Fatalf("expected dir %q to exist: %v", j.dir, err)
	}
	if j.topics == nil {
		t.Fatal("expected topics map to be initialized, got nil")
	}

}

func TestNewJournal_CustomPath(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "myjournal")

	j, err := NewJournal(tmp)
	if err != nil {
		t.Fatalf("NewJournal(%q): %v", tmp, err)
	}
	if j.dir != tmp {
		t.Errorf("dir = %q, want %q", j.dir, tmp)
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("expected dir %q to exist: %v", tmp, err)
	}
}

func TestRenderTopics(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	j.topics["Goroutine"] = Topic{
		Name:       "Goroutine",
		FirstSeen:  "2026-05-06",
		Definition: "Funzione che gira in concorrenza, schedulata dal runtime Go.",
	}
	j.topics["Streaming HTTP"] = Topic{
		Name:       "Streaming HTTP",
		FirstSeen:  "2026-05-06",
		Definition: "Lettura di una response a chunks man mano che arrivano.",
	}

	got := j.renderTopics()

	want := `# Topics

## Goroutine
First seen: 2026-05-06

Funzione che gira in concorrenza, schedulata dal runtime Go.

## Streaming HTTP
First seen: 2026-05-06

Lettura di una response a chunks man mano che arrivano.

`

	if got != want {
		t.Errorf("renderTopics mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestSaveTopics(t *testing.T) {
	dir := t.TempDir()
	j, err := NewJournal(dir)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	j.topics["goroutine"] = Topic{
		Name:       "Goroutine",
		FirstSeen:  "2026-05-06",
		Definition: "Funzione che gira in concorrenza, schedulata dal runtime Go.",
	}

	if err := j.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "topics.md"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	want := "# Topics\n\n" +
		"## Goroutine\n" +
		"First seen: 2026-05-06\n\n" +
		"Funzione che gira in concorrenza, schedulata dal runtime Go.\n\n"

	if string(got) != want {
		t.Errorf("file content mismatch\n--- got ---\n%q\n--- want ---\n%q", got, want)
	}
}

func TestRenderTimeline(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	j.sessions = []SessionEntry{
		{Date: "2026-05-08", Session: "lavoro", Topics: []string{"Sentinel error", "Interface implicita"}},
		{Date: "2026-05-06", Session: "session-2026-05-06-101522", Topics: []string{"Goroutine", "Streaming HTTP"}},
		{Date: "2026-05-06", Session: "chat-streaming-test", Topics: []string{"Streaming HTTP"}},
	}

	got := j.renderTimeline()

	want := "# Timeline\n\n" +
		"## 2026-05-06\n" +
		"- session-2026-05-06-101522: Goroutine, Streaming HTTP\n" +
		"- chat-streaming-test: Streaming HTTP\n" +
		"\n" +
		"## 2026-05-08\n" +
		"- lavoro: Sentinel error, Interface implicita\n" +
		"\n"

	if got != want {
		t.Errorf("renderTimeline mismatch\n--- got ---\n%q\n--- want ---\n%q", got, want)
	}
}

func TestRenderSessions(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	j.sessions = []SessionEntry{
		{Date: "2026-05-08", Session: "lavoro", Summary: "Discusso sentinel errors e traduzione di os.ErrNotExist."},
		{Date: "2026-05-06", Session: "session-2026-05-06-101522", Summary: "Esplorato lo streaming NDJSON di Ollama."},
		{Date: "2026-05-06", Session: "chat-streaming-test", Summary: "Smoke test del client streaming."},
	}

	got := j.renderSessions()

	want := "# Sessions\n\n" +
		"## 2026-05-06 -- session-2026-05-06-101522\n" +
		"Esplorato lo streaming NDJSON di Ollama.\n\n" +
		"## 2026-05-06 -- chat-streaming-test\n" +
		"Smoke test del client streaming.\n\n" +
		"## 2026-05-08 -- lavoro\n" +
		"Discusso sentinel errors e traduzione di os.ErrNotExist.\n\n"

	if got != want {
		t.Errorf("renderSessions mismatch\n--- got ---\n%q\n--- want ---\n%q", got, want)
	}
}

func TestSave_AllThreeFiles(t *testing.T) {
	dir := t.TempDir()
	j, err := NewJournal(dir)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	j.topics["goroutine"] = Topic{
		Name:       "Goroutine",
		FirstSeen:  "2026-05-06",
		Definition: "Funzione che gira in concorrenza.",
	}
	j.sessions = []SessionEntry{
		{Date: "2026-05-06", Session: "test", Topics: []string{"Goroutine"}, Summary: "Smoke test."},
	}

	if err := j.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	for _, name := range []string{"topics.md", "timeline.md", "sessions.md"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("expected %s to exist: %v", name, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("%s is empty", name)
		}
	}
}

func TestRoundtrip_Topics(t *testing.T) {
	dir := t.TempDir()

	j1, err := NewJournal(dir)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	j1.topics["goroutine"] = Topic{
		Name:       "Goroutine",
		FirstSeen:  "2026-05-06",
		Definition: "Funzione che gira in concorrenza.",
	}
	j1.topics["streaming http"] = Topic{
		Name:       "Streaming HTTP",
		FirstSeen:  "2026-05-06",
		Definition: "Lettura di una response a chunks.",
	}
	if err := j1.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	j2, err := NewJournal(dir)
	if err != nil {
		t.Fatalf("NewJournal (reload): %v", err)
	}
	if err := j2.LoadOrInit(); err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}

	if len(j2.topics) != 2 {
		t.Fatalf("expected 2 topics, got %d", len(j2.topics))
	}
	for key, want := range j1.topics {
		got, ok := j2.topics[key]
		if !ok {
			t.Errorf("missing topic %q", key)
			continue
		}
		if got.Name != want.Name || got.Definition != want.Definition || got.FirstSeen != want.FirstSeen {
			t.Errorf("topic %q mismatch:\ngot:  %+v\nwant: %+v", key, got, want)
		}
	}
}

func TestLoadOrInit_NoFiles(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	if err := j.LoadOrInit(); err != nil {
		t.Errorf("LoadOrInit on empty dir should return nil, got: %v", err)
	}
	if len(j.topics) != 0 {
		t.Errorf("expected empty topics, got %d", len(j.topics))
	}
}

func TestAddTopic(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	added := j.AddTopic(Topic{Name: "Goroutine", FirstSeen: "2026-05-06", Definition: "Prima def."})
	if !added {
		t.Error("expected first AddTopic to return true")
	}
	if len(j.topics) != 1 {
		t.Errorf("expected 1 topic, got %d", len(j.topics))
	}

	added = j.AddTopic(Topic{Name: "goroutine", FirstSeen: "2026-05-10", Definition: "Seconda def."})
	if added {
		t.Error("expected second AddTopic with same key (case-insensitive) to return false")
	}
	if len(j.topics) != 1 {
		t.Errorf("expected still 1 topic after dedup, got %d", len(j.topics))
	}

	got := j.topics["goroutine"]
	if got.Definition != "Prima def." {
		t.Errorf("expected definition unchanged, got %q", got.Definition)
	}
}

func TestAddSession(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	j.AddSession(SessionEntry{Date: "2026-05-06", Session: "a"})
	j.AddSession(SessionEntry{Date: "2026-05-06", Session: "b"})
	j.AddSession(SessionEntry{Date: "2026-05-08", Session: "a"})

	if len(j.sessions) != 3 {
		t.Errorf("expected 3 sessions, got %d", len(j.sessions))
	}

	j.AddSession(SessionEntry{Date: "2026-05-06", Session: "a"})
	if len(j.sessions) != 4 {
		t.Errorf("expected 4 sessions after duplicate add (append-only), got %d", len(j.sessions))
	}
}

func TestTopicSessionBacklinks(t *testing.T) {
	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}

	// Struttura identica al journal reale: topic B-tree, sessione B-trees che lo referenzia.
	j.AddTopic(Topic{Name: "B-tree", Definition: "Struttura dati ad albero bilanciato.", FirstSeen: "2026-05-18"})
	j.AddSession(SessionEntry{Date: "2026-05-18", Session: "B-trees", Topics: []string{"B-tree"}})
	j.AddSession(SessionEntry{Date: "2026-05-26", Session: "session-2026-05-26-213243", Topics: []string{}}) // senza topic

	got := j.topics["b-tree"].Sessions
	if len(got) != 1 || got[0] != "B-trees" {
		t.Errorf("B-tree.Sessions: want [B-trees], got %v", got)
	}
}

func TestTopicSessionBacklinks_Roundtrip(t *testing.T) {
	dir := t.TempDir()
	j1, err := NewJournal(dir)
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	j1.AddTopic(Topic{Name: "B-tree", Definition: "Struttura dati ad albero bilanciato.", FirstSeen: "2026-05-18"})
	j1.AddSession(SessionEntry{Date: "2026-05-18", Session: "B-trees", Topics: []string{"B-tree"}})
	j1.AddSession(SessionEntry{Date: "2026-05-26", Session: "session-2026-05-26-213243", Topics: []string{}})
	if err := j1.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	j2, err := NewJournal(dir)
	if err != nil {
		t.Fatalf("NewJournal reload: %v", err)
	}
	if err := j2.LoadOrInit(); err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}

	got := j2.topics["b-tree"].Sessions
	if len(got) != 1 || got[0] != "B-trees" {
		t.Errorf("after reload, B-tree.Sessions: want [B-trees], got %v", got)
	}
	// La sessione senza topic non deve comparire
	for _, s := range j2.topics["b-tree"].Sessions {
		if s == "session-2026-05-26-213243" {
			t.Error("sessione senza topic non dovrebbe essere backlinkata")
		}
	}
}

func TestSummarize_Manual(t *testing.T) {
	if os.Getenv("RUN_LLM_TESTS") == "" {
		t.Skip("set RUN_LLM_TESTS=1 to run this test against a live Ollama instance")
	}

	ctx := context.Background()
	client := ollama.NewClient("")

	messages := []ollama.Message{
		{Role: "user", Content: "Mi spieghi le goroutine in Go?"},
		{Role: "assistant", Content: "Una goroutine è una funzione che gira in concorrenza con altre, schedulata dal runtime Go su un pool di OS thread. Si lancia con `go funzione()`."},
		{Role: "user", Content: "E come comunicano tra loro?"},
		{Role: "assistant", Content: "Principalmente via channel. Un channel è un canale tipizzato che permette a una goroutine di inviare un valore e a un'altra di riceverlo, con sincronizzazione automatica."},
		{Role: "user", Content: "Ok grazie, e i deadlock?"},
		{Role: "assistant", Content: "I deadlock avvengono quando due o più goroutine si bloccano in attesa l'una dell'altra. Go ha un detector statico per casi semplici."},
	}

	j, err := NewJournal(t.TempDir())
	if err != nil {
		t.Fatalf("NewJournal: %v", err)
	}
	summary, err := Summarize(ctx, client, "phi4", messages, j)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if summary == nil {
		t.Fatal("expected non-nil summary")
	}

	t.Logf("Raw LLM response:\n%s", summary.SessionSummary)
}
