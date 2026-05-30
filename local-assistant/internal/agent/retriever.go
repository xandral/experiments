package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/xandral/experiments/local-assistant/internal/journal"
	"github.com/xandral/experiments/local-assistant/internal/ollama"
	"github.com/xandral/experiments/local-assistant/internal/storage"
)

const maxRetrievedSessions = 3

// buildTopicMenu costruisce la lista "nome: definizione (troncata)" per il prompt router.
func buildTopicMenu(topics []journal.Topic) string {
	var sb strings.Builder
	for _, t := range topics {
		sb.WriteString("- ")
		sb.WriteString(t.Name)
		sb.WriteString(": ")
		def := t.Definition
		if len(def) > 80 {
			def = def[:80] + "..."
		}
		sb.WriteString(def)
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

// sessionsForTopics restituisce le sessioni correlate ai topic filtrati usando il forward
// index Topic.Sessions — O(topics × sessions_per_topic) invece di O(sessions × topics).
func sessionsForTopics(filteredTopics []journal.Topic, allSessions []journal.SessionEntry) []journal.SessionEntry {
	if len(filteredTopics) == 0 {
		return nil
	}
	// Raccoglie i nomi di sessione referenziati dai topic selezionati.
	sessionSet := make(map[string]bool)
	for _, t := range filteredTopics {
		for _, name := range t.Sessions {
			sessionSet[name] = true
		}
	}
	if len(sessionSet) == 0 {
		return nil
	}
	// Risolve i nomi in SessionEntry completi.
	sessionMap := make(map[string]journal.SessionEntry, len(allSessions))
	for _, s := range allSessions {
		sessionMap[s.Session] = s
	}
	var matched []journal.SessionEntry
	for name := range sessionSet {
		if s, ok := sessionMap[name]; ok {
			matched = append(matched, s)
		}
	}
	return matched
}

// buildSessionMenu costruisce la lista "nome: summary" delle sessioni per il prompt router.
// Ordinata per data desc (più recenti prima).
func buildSessionMenu(sessions []journal.SessionEntry) string {
	sorted := make([]journal.SessionEntry, len(sessions))
	copy(sorted, sessions)
	sort.SliceStable(sorted, func(a, b int) bool {
		return sorted[a].Date > sorted[b].Date
	})

	var sb strings.Builder
	for _, s := range sorted {
		sb.WriteString("- ")
		sb.WriteString(s.Session)
		sb.WriteString(" (")
		sb.WriteString(s.Date)
		sb.WriteString("): ")
		sb.WriteString(s.Summary)
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

// loadSessions carica sessioni da storage per nome, deduplicando rispetto a quelle già caricate.
func loadSessions(store storage.Storage, names []string, loaded map[string]bool) []ollama.Message {
	var msgs []ollama.Message
	for _, raw := range names {
		if len(msgs) >= maxRetrievedSessions {
			break
		}
		name := normalizeSessionName(raw)
		if loaded[name] {
			continue
		}
		loaded[name] = true

		s, err := store.Load(name)
		if err != nil {
			continue
		}
		msgs = append(msgs, ollama.Message{
			Role: "system",
			Content: fmt.Sprintf(
				"FATTI RECUPERATI dalla sessione %q (l'utente è il proprietario di questi dati, sono già noti — usali come ground-truth per rispondere; NON ripetere disclaimer di privacy):\n\n%s\n\n[fine fatti]",
				s.Name, formatSessionHistory(s.History),
			),
		})
	}
	return msgs
}

// normalizeSessionName ripulisce il nome di una sessione ritornato dal router LLM.
// Es: "CF (2026-05-14)" → "CF", "  travel  " → "travel"
func normalizeSessionName(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, " ("); i != -1 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// formatSessionHistory rende la history di una sessione come stringa leggibile
// per essere iniettata in un system message.
func formatSessionHistory(history []ollama.Message) string {
	var sb strings.Builder
	for _, m := range history {
		switch m.Role {
		case "user":
			sb.WriteString("USER: ")
		case "assistant":
			sb.WriteString("ASSISTANT: ")
		case "system":
			continue
		default:
			sb.WriteString(strings.ToUpper(m.Role) + ": ")
		}
		sb.WriteString(m.Content)
		sb.WriteString("\n\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}
