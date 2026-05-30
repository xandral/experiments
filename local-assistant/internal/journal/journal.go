package journal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Topic struct {
	Name       string
	Definition string
	FirstSeen  string
	Sessions   []string // backlink: sessioni in cui questo topic è stato discusso (in-memory, ricostruito da timeline.md)
}

type SessionEntry struct {
	Date    string
	Session string
	Topics  []string
	Summary string
}

type Journal struct {
	dir      string
	topics   map[string]Topic
	sessions []SessionEntry
}

const (
	topicsFile   = "topics.md"
	timelineFile = "timeline.md"
	sessionsFile = "sessions.md"
)

func NewJournal(dir string) (*Journal, error) {
	if dir == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get user home directory: %w", err)
		}
		dir = filepath.Join(homeDir, ".local-assistant", "journal")
	}

	err := os.MkdirAll(dir, 0755)
	if err != nil {
		return nil, fmt.Errorf("failed to create journal directory: %w", err)
	}
	return &Journal{
		dir:    dir,
		topics: make(map[string]Topic),
	}, nil
}

// ---------- RENDER ----------

func (j *Journal) renderTopics() string {
	var sb strings.Builder
	sb.WriteString("# Topics\n\n")

	keys := make([]string, 0, len(j.topics))
	for k := range j.topics {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		t := j.topics[k]
		sb.WriteString("## ")
		sb.WriteString(t.Name)
		sb.WriteString("\n")
		sb.WriteString("First seen: ")
		sb.WriteString(t.FirstSeen)
		sb.WriteString("\n\n")
		sb.WriteString(t.Definition)
		sb.WriteString("\n\n")
	}

	return sb.String()
}

func (j *Journal) renderTimeline() string {
	var sb strings.Builder
	sb.WriteString("# Timeline\n\n")

	byDate := make(map[string][]SessionEntry)
	for _, s := range j.sessions {
		byDate[s.Date] = append(byDate[s.Date], s)
	}

	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)

	for _, d := range dates {
		sb.WriteString("## ")
		sb.WriteString(d)
		sb.WriteString("\n")
		for _, s := range byDate[d] {
			sb.WriteString("- ")
			sb.WriteString(s.Session)
			sb.WriteString(": ")
			sb.WriteString(strings.Join(s.Topics, ", "))
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

func (j *Journal) renderSessions() string {
	var sb strings.Builder
	sb.WriteString("# Sessions\n\n")

	sorted := make([]SessionEntry, len(j.sessions))
	copy(sorted, j.sessions)
	sort.SliceStable(sorted, func(a, b int) bool {
		return sorted[a].Date < sorted[b].Date
	})

	for _, s := range sorted {
		sb.WriteString("## ")
		sb.WriteString(s.Date)
		sb.WriteString(" -- ")
		sb.WriteString(s.Session)
		sb.WriteString("\n")
		sb.WriteString(s.Summary)
		sb.WriteString("\n\n")
	}

	return sb.String()
}

// ---------- SAVE ----------

func (j *Journal) Save() error {
	files := []struct {
		name    string
		content string
	}{
		{topicsFile, j.renderTopics()},
		{timelineFile, j.renderTimeline()},
		{sessionsFile, j.renderSessions()},
	}

	for _, f := range files {
		path := filepath.Join(j.dir, f.name)
		if err := os.WriteFile(path, []byte(f.content), 0644); err != nil {
			return fmt.Errorf("write %s: %w", f.name, err)
		}
	}
	return nil
}

// ---------- LOAD ----------

func (j *Journal) LoadOrInit() error {
	topicsRaw, err := readOrSkip(filepath.Join(j.dir, topicsFile))
	if err != nil {
		return fmt.Errorf("read %s: %w", topicsFile, err)
	}
	if topicsRaw != "" {
		topics, err := parseTopics(topicsRaw)
		if err != nil {
			return fmt.Errorf("parse %s: %w", topicsFile, err)
		}
		j.topics = topics
	}

	timelineRaw, err := readOrSkip(filepath.Join(j.dir, timelineFile))
	if err != nil {
		return fmt.Errorf("read %s: %w", timelineFile, err)
	}
	if timelineRaw != "" {
		entries, err := parseTimeline(timelineRaw)
		if err != nil {
			return fmt.Errorf("parse %s: %w", timelineFile, err)
		}
		j.sessions = entries
	}

	sessionsRaw, err := readOrSkip(filepath.Join(j.dir, sessionsFile))
	if err != nil {
		return fmt.Errorf("read %s: %w", sessionsFile, err)
	}
	if sessionsRaw != "" {
		summaries, err := parseSessions(sessionsRaw)
		if err != nil {
			return fmt.Errorf("parse %s: %w", sessionsFile, err)
		}
		j.sessions = mergeSummaries(j.sessions, summaries)
	}

	j.rebuildTopicSessions()
	return nil
}

// ---------- PARSERS (pure functions: input string → output data) ----------

func parseTopics(s string) (map[string]Topic, error) {
	topics := make(map[string]Topic)
	blocks := strings.Split(s, "\n## ")

	for _, block := range blocks[1:] {
		lines := strings.SplitN(block, "\n", 4)
		if len(lines) < 4 {
			return nil, fmt.Errorf("malformed topic block: %q", block)
		}
		name := lines[0]
		if !strings.HasPrefix(lines[1], "First seen: ") {
			return nil, fmt.Errorf("topic %q: expected 'First seen:', got %q", name, lines[1])
		}
		topics[strings.ToLower(name)] = Topic{
			Name:       name,
			FirstSeen:  strings.TrimPrefix(lines[1], "First seen: "),
			Definition: strings.TrimRight(lines[3], "\n"),
		}
	}
	return topics, nil
}

func parseTimeline(s string) ([]SessionEntry, error) {
	var entries []SessionEntry
	blocks := strings.Split(s, "\n## ")

	for _, block := range blocks[1:] {
		lines := strings.Split(block, "\n")
		date := lines[0]
		for _, line := range lines[1:] {
			if line == "" {
				continue
			}
			if !strings.HasPrefix(line, "- ") {
				return nil, fmt.Errorf("timeline %s: expected '- ', got %q", date, line)
			}
			rest := strings.TrimPrefix(line, "- ")
			parts := strings.SplitN(rest, ": ", 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("timeline %s: malformed entry %q", date, line)
			}
			entries = append(entries, SessionEntry{
				Date:    date,
				Session: parts[0],
				Topics:  splitTopics(parts[1]),
			})
		}
	}
	return entries, nil
}

// parseSessions returns a map keyed by "date|name" with the summary as value.
// The caller merges these into the existing sessions slice.
func parseSessions(s string) (map[string]string, error) {
	summaries := make(map[string]string)
	blocks := strings.Split(s, "\n## ")

	for _, block := range blocks[1:] {
		lines := strings.SplitN(block, "\n", 2)
		if len(lines) < 2 {
			return nil, fmt.Errorf("malformed session block: %q", block)
		}
		headerParts := strings.SplitN(lines[0], " -- ", 2)
		if len(headerParts) != 2 {
			return nil, fmt.Errorf("session: expected 'DATE -- NAME', got %q", lines[0])
		}
		key := headerParts[0] + "|" + headerParts[1]
		summaries[key] = strings.TrimRight(lines[1], "\n")
	}
	return summaries, nil
}

// ---------- HELPERS ----------

// readOrSkip returns the file contents as string, or "" if the file does not exist.
// Other read errors are propagated.
func readOrSkip(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

func splitTopics(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ", ")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return parts
}

// mergeSummaries assigns each summary to the matching entry in sessions (by Date+Session).
// Orphan summaries (no matching entry) are appended as new entries.
func mergeSummaries(sessions []SessionEntry, summaries map[string]string) []SessionEntry {
	for i, s := range sessions {
		key := s.Date + "|" + s.Session
		if summary, ok := summaries[key]; ok {
			sessions[i].Summary = summary
			delete(summaries, key)
		}
	}
	for key, summary := range summaries {
		parts := strings.SplitN(key, "|", 2)
		sessions = append(sessions, SessionEntry{
			Date:    parts[0],
			Session: parts[1],
			Summary: summary,
		})
	}
	return sessions
}

// TopicCount returns the number of topics currently in the journal.
func (j *Journal) TopicCount() int {
	return len(j.topics)
}

// Topics returns all topics sorted by name.
func (j *Journal) Topics() []Topic {
	topics := make([]Topic, 0, len(j.topics))
	for _, t := range j.topics {
		topics = append(topics, t)
	}
	sort.Slice(topics, func(a, b int) bool {
		return topics[a].Name < topics[b].Name
	})
	return topics
}

// TopicByName cerca un topic per nome (case-insensitive).
func (j *Journal) TopicByName(name string) (Topic, bool) {
	t, ok := j.topics[strings.ToLower(name)]
	return t, ok
}

// Sessions ritorna la lista delle SessionEntry registrate (read-only).
// Usato dal Retriever per costruire il "menu" di session passate.
func (j *Journal) Sessions() []SessionEntry {
	return j.sessions
}


func (j *Journal) AddTopic(t Topic) bool {
	key := strings.ToLower(t.Name)
	if _, ok := j.topics[key]; ok {
		return false
	}
	j.topics[key] = t
	return true
}

func (j *Journal) AddSession(s SessionEntry) {
	j.sessions = append(j.sessions, s)
	for _, topicName := range s.Topics {
		key := strings.ToLower(topicName)
		if t, ok := j.topics[key]; ok {
			t.Sessions = append(t.Sessions, s.Session)
			j.topics[key] = t
		}
	}
}

// rebuildTopicSessions ricostruisce i backlink Topic.Sessions da j.sessions.
// Chiamato alla fine di LoadOrInit — timeline.md è la fonte di verità.
func (j *Journal) rebuildTopicSessions() {
	for key, t := range j.topics {
		t.Sessions = nil
		j.topics[key] = t
	}
	for _, s := range j.sessions {
		for _, topicName := range s.Topics {
			key := strings.ToLower(topicName)
			if t, ok := j.topics[key]; ok {
				t.Sessions = append(t.Sessions, s.Session)
				j.topics[key] = t
			}
		}
	}
}
