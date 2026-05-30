package journal

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/xandral/experiments/local-assistant/internal/llmutil"
	"github.com/xandral/experiments/local-assistant/internal/ollama"
)

// streamClient è l'interfaccia minima richiesta da Summarize.
// Soddisfatta da *ollama.Client e *openai.Client — nessun import cycle.
type streamClient interface {
	ChatStream(ctx context.Context, model string, messages []ollama.Message, onChunk func(string)) error
}

type llmResponse struct {
	TopicsNew        []llmTopic `json:"topics_new"`
	TopicsReferenced []string   `json:"topics_referenced"`
	Summary          string     `json:"summary"`
}

type llmTopic struct {
	Name       string `json:"name"`
	Definition string `json:"definition"`
}

type Summary struct {
	TopicsNew        []Topic
	TopicsReferenced []string
	SessionSummary   string
}

const summaryPromptTemplate = `Sei un assistente che riassume una conversazione per archiviarla in un journal personale.

TOPIC GIÀ NOTI NEL JOURNAL:
%s

CONVERSAZIONE:
%s

REGOLE IMPORTANTI per i topic:

1. I topic devono essere SPECIFICI alla conversazione, NON generici.
   ❌ NO: "Intelligenza Artificiale", "Conversazione", "Tecnologia", "Assistente AI"
   ✅ SÌ: "Codice fiscale italiano", "Ricette mediche elettroniche", "Estrazione PDF", "Configurazione Ollama"

2. Usa "topics_referenced" SOLO se la conversazione tratta proprio quel topic specifico, NON se ne è solo un'istanza generica.
   Esempio: se l'utente ha discusso di "Estrazione PDF" e nei topic noti c'è "Intelligenza Artificiale", NON metterla in referenced solo perché "PDF + AI". Crea topic_new "Estrazione PDF".

3. Preferisci CREARE topic nuovi specifici piuttosto che matchare topic esistenti generici.

4. Topic da 1-4 parole, sostantivo principale + qualificatore. Es: "B-tree", "Goroutine Pattern", "PDF Multipage Extraction".

Il tuo compito:
1. Identifica 1-3 topic SPECIFICI toccati nella conversazione (qualità sopra quantità).
2. Per ognuno: se compare *esattamente* nella lista dei topic noti, "topics_referenced". Altrimenti "topics_new" con nome breve e definizione 1-3 frasi.
3. Summary narrativo di 2-5 frasi in italiano: cosa è successo concretamente.

Rispondi SOLO con un JSON valido, senza preamboli né markdown:
{
  "topics_new": [
    {"name": "Nome topic specifico", "definition": "Definizione 1-3 frasi."}
  ],
  "topics_referenced": ["Nome topic noto esatto"],
  "summary": "Riassunto narrativo 2-5 frasi."
}

Se non ci sono topic significativi, ritorna array vuoti. Niente altro testo fuori dal JSON.`

// Summarize asks the LLM to extract topics and a narrative summary from
// the conversation. Returns nil if the conversation is too short.
func Summarize(ctx context.Context, c streamClient, model string, messages []ollama.Message, j *Journal) (*Summary, error) {
	userTurns := 0
	for _, m := range messages {
		if m.Role == "user" {
			userTurns++
		}
	}
	if userTurns < 3 {
		return nil, nil
	}

	prompt := fmt.Sprintf(summaryPromptTemplate,
		formatKnownTopics(j.topics),
		formatConversation(messages),
	)

	req := []ollama.Message{
		{Role: "user", Content: prompt},
	}

	var sb strings.Builder
	err := c.ChatStream(ctx, model, req, func(chunk string) {
		sb.WriteString(chunk)
	})
	if err != nil {
		return nil, fmt.Errorf("ollama chat: %w", err)
	}

	return parseLLMResponse(sb.String())
}

func formatKnownTopics(topics map[string]Topic) string {
	if len(topics) == 0 {
		return "(nessun topic ancora nel journal)"
	}

	keys := make([]string, 0, len(topics))
	for k := range topics {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	for _, k := range keys {
		t := topics[k]
		sb.WriteString("- ")
		sb.WriteString(t.Name)
		sb.WriteString(": ")
		sb.WriteString(t.Definition)
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func formatConversation(messages []ollama.Message) string {
	var sb strings.Builder
	for _, m := range messages {
		sb.WriteString(strings.ToUpper(m.Role))
		sb.WriteString(": ")
		sb.WriteString(m.Content)
		sb.WriteString("\n\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}


func parseLLMResponse(raw string) (*Summary, error) {
	jsonText, err := llmutil.ExtractJSON(raw)
	if err != nil {
		return nil, err
	}

	var r llmResponse
	if err := json.Unmarshal([]byte(jsonText), &r); err != nil {
		return nil, fmt.Errorf("unmarshal: %w (raw: %q)", err, jsonText)
	}

	today := time.Now().Format("2006-01-02")
	newTopics := make([]Topic, 0, len(r.TopicsNew))
	for _, t := range r.TopicsNew {
		newTopics = append(newTopics, Topic{
			Name:       t.Name,
			Definition: t.Definition,
			FirstSeen:  today,
		})
	}

	return &Summary{
		TopicsNew:        newTopics,
		TopicsReferenced: r.TopicsReferenced,
		SessionSummary:   r.Summary,
	}, nil
}
