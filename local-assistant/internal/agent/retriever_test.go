package agent

import (
	"testing"

	"github.com/xandral/experiments/local-assistant/internal/journal"
)

func TestSessionsForTopics(t *testing.T) {
	// Struttura identica al journal reale.
	allSessions := []journal.SessionEntry{
		{Session: "B-trees", Topics: []string{"B-tree"}},
		{Session: "session-2026-05-26-213243", Topics: []string{}},
	}

	// Topic con backlink già popolato (come farebbe rebuildTopicSessions).
	topics := []journal.Topic{
		{Name: "B-tree", Sessions: []string{"B-trees"}},
	}

	got := sessionsForTopics(topics, allSessions)
	if len(got) != 1 {
		t.Fatalf("want 1 session, got %d: %v", len(got), got)
	}
	if got[0].Session != "B-trees" {
		t.Errorf("want B-trees, got %q", got[0].Session)
	}
}

func TestSessionsForTopics_NoMatch(t *testing.T) {
	allSessions := []journal.SessionEntry{
		{Session: "B-trees", Topics: []string{"B-tree"}},
	}
	// Topic senza backlink (nessuna sessione lo ha discusso).
	topics := []journal.Topic{
		{Name: "Go concorrenza", Sessions: []string{}},
	}

	got := sessionsForTopics(topics, allSessions)
	if len(got) != 0 {
		t.Errorf("want 0 sessions, got %d", len(got))
	}
}

func TestSessionsForTopics_Empty(t *testing.T) {
	got := sessionsForTopics(nil, nil)
	if got != nil {
		t.Errorf("want nil, got %v", got)
	}
}
