package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/xandral/experiments/local-assistant/internal/journal"
	"github.com/xandral/experiments/local-assistant/internal/llmutil"
	"github.com/xandral/experiments/local-assistant/internal/ollama"
	"github.com/xandral/experiments/local-assistant/internal/storage"
	"github.com/xandral/experiments/local-assistant/internal/tools"
)

// RouterClient è qualsiasi client che sa rispondere a un prompt singolo.
// Implementato sia da *ollama.Client che da *openai.Client.
type RouterClient interface {
	ChatOnce(ctx context.Context, model string, prompt string) (string, error)
}

// Coordinator orchestra tool e agenti LLM.
//
// Flusso messaggi normali (no slash command):
//  1. LLM router: in un'unica chiamata decide quali tool invocare e quali sessioni
//     passate caricare (solo al primo round).
//  2. Sessioni caricate come context; tool eseguiti e risultati iniettati.
//  3. Loop agentico (max 3 round) per flussi multi-step.
//  4. ChatAgent risponde con tutto il context accumulato.
//
// Flusso slash command espliciti (/web, /extract, ...):
//  1. Bypass totale del routing LLM.
//  2. Tool eseguito in "terminal mode": risultato stampato direttamente.
type Coordinator struct {
	tools        []tools.Tool
	chat         *ChatAgent
	journal      *journal.Journal
	store        storage.Storage
	routerClient RouterClient
	routerModel  string
	visionModel  string // se != "" e l'ultimo turno user ha immagini, viene usato al posto del chat model
}

// NewCoordinator crea un Coordinator. j e store abilitano il retrieval di sessioni passate;
// routerClient/routerModel abilitano il routing LLM automatico. visionModel vuoto = il chat
// model è già multimodale (es. gpt-4o-mini) o nessun supporto immagini.
func NewCoordinator(chat *ChatAgent, j *journal.Journal, store storage.Storage, toolList []tools.Tool, routerClient RouterClient, routerModel, visionModel string) *Coordinator {
	return &Coordinator{
		chat:         chat,
		journal:      j,
		store:        store,
		tools:        toolList,
		routerClient: routerClient,
		routerModel:  routerModel,
		visionModel:  visionModel,
	}
}

// routerCall è la struttura che il LLM router emette per ogni tool da invocare.
type routerCall struct {
	Name string `json:"name"`
	Arg  string `json:"arg"`
}

// routerResponse raccoglie la risposta unificata del router: tool da invocare,
// sessioni da caricare, e topic del journal da iniettare come context.
type routerResponse struct {
	toolCalls []routerCall
	sessions  []string
	topics    []string
}

// maxToolResultChars è il limite di caratteri per un singolo risultato tool
// iniettato nel context.
const maxToolResultChars = 6000

// filterTopics pre-seleziona i topic rilevanti per la query iterando su tutti i topic
// in batch da topicFilterBatchSize. Riduce N topic a un sottoinsieme piccolo prima
// che il router principale li veda — evita di saturare il prompt con topic irrilevanti.
func (c *Coordinator) filterTopics(ctx context.Context, query string, allTopics []journal.Topic) []journal.Topic {
	const batchSize = 20
	var relevant []journal.Topic
	for i := 0; i < len(allTopics); i += batchSize {
		end := i + batchSize
		if end > len(allTopics) {
			end = len(allTopics)
		}
		relevant = append(relevant, c.filterTopicBatch(ctx, query, allTopics[i:end])...)
	}
	return relevant
}

// filterTopicBatch chiede all'LLM quali topic di questo batch sono rilevanti per la query.
func (c *Coordinator) filterTopicBatch(ctx context.Context, query string, batch []journal.Topic) []journal.Topic {
	var sb strings.Builder
	sb.WriteString("Sei un filtro semantico per una knowledge base personale.\n")
	sb.WriteString("Seleziona i topic che potrebbero essere rilevanti per la query.\n\n")
	sb.WriteString("TOPIC:\n")
	for _, t := range batch {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", t.Name, truncate(t.Definition, 100)))
	}
	sb.WriteString(fmt.Sprintf("\nQUERY: %q\n\n", query))
	sb.WriteString("Rispondi SOLO con JSON: {\"topics\": [\"nome1\", \"nome2\"]}\n")
	sb.WriteString("Se nessuno è rilevante: {\"topics\": []}")

	response, err := c.routerClient.ChatOnce(ctx, c.routerModel, sb.String())
	if err != nil {
		return nil
	}
	jsonText, err := llmutil.ExtractJSON(response)
	if err != nil {
		return nil
	}
	var parsed struct {
		Topics []string `json:"topics"`
	}
	if err := json.Unmarshal([]byte(jsonText), &parsed); err != nil {
		return nil
	}
	nameSet := make(map[string]bool, len(parsed.Topics))
	for _, n := range parsed.Topics {
		nameSet[strings.ToLower(n)] = true
	}
	var result []journal.Topic
	for _, t := range batch {
		if nameSet[strings.ToLower(t.Name)] {
			result = append(result, t)
		}
	}
	return result
}

// buildRouterPrompt costruisce il prompt del router.
// Al primo round (toolContext == "") include sessioni e topic pre-filtrati
// così il router decide tool, sessioni e topic da iniettare in un'unica chiamata.
func (c *Coordinator) buildRouterPrompt(text, toolContext string, filteredTopics []journal.Topic, filteredSessions []journal.SessionEntry) string {
	var sb strings.Builder
	sb.WriteString("Sei un router per un assistente personale locale.\n")
	sb.WriteString("Il tuo UNICO compito: scegliere quali tool invocare")

	// Menu sessioni e topic: inclusi solo al primo round (toolContext vuoto).
	// Le sessioni sono già pre-matchate via topic (Go-side), nessuna LLM call aggiuntiva.
	var sessionMenu, topicMenu string
	if toolContext == "" {
		if len(filteredSessions) > 0 {
			sessionMenu = buildSessionMenu(filteredSessions)
		}
		if len(filteredTopics) > 0 {
			topicMenu = buildTopicMenu(filteredTopics)
		}
	}

	hasMemory := sessionMenu != "" || topicMenu != ""
	if hasMemory {
		sb.WriteString(" e quale memoria del journal usare")
	}
	sb.WriteString(" per soddisfare il messaggio utente.\n\n")

	if toolContext != "" {
		sb.WriteString("TOOL GIÀ ESEGUITI IN QUESTO TURNO (non rieseguirli a meno che non serva una variante):\n")
		sb.WriteString(toolContext)
		sb.WriteString("\n")
	}

	sb.WriteString("TOOL DISPONIBILI:\n")
	for _, t := range c.tools {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", t.Name, t.Description))
	}

	if sessionMenu != "" {
		sb.WriteString("\nSESSIONI PASSATE (episodic memory — cerca match SEMANTICI con la query):\n")
		sb.WriteString(sessionMenu)
		sb.WriteString("\n")
	}

	if topicMenu != "" {
		sb.WriteString("\nTOPIC DEL JOURNAL (semantic memory — inietta solo quelli rilevanti per la query):\n")
		sb.WriteString(topicMenu)
		sb.WriteString("\n")
	}

	sb.WriteString("\nFORMATO OUTPUT — rispondi SOLO con JSON, zero altro testo:\n")
	if hasMemory {
		sb.WriteString(`{"tools": [{"name": "nome_tool", "arg": "argomento"}], "sessions": ["nome_session"], "topics": ["Nome Topic"]}`)
	} else {
		sb.WriteString(`{"tools": [{"name": "nome_tool", "arg": "argomento"}]}`)
	}
	sb.WriteString("\n\nRegole:\n")
	sb.WriteString("- Ogni tool DEVE essere un oggetto con \"name\" e \"arg\"\n")
	sb.WriteString("- Se nessun tool serve: \"tools\": []\n")
	if sessionMenu != "" {
		sb.WriteString("- Per le sessioni usa SOLO il nome (senza la data tra parentesi); se nessuna è rilevante: \"sessions\": []\n")
	}
	if topicMenu != "" {
		sb.WriteString("- Per i topic usa il nome ESATTO come appare nel menu; se nessuno è rilevante: \"topics\": []\n")
	}

	sb.WriteString("\nESEMPI:\n")
	sb.WriteString("- \"che riunioni ho oggi?\" → {\"tools\": [{\"name\": \"calendar\", \"arg\": \"che riunioni ho oggi?\"}]")
	if hasMemory {
		sb.WriteString(", \"sessions\": [], \"topics\": []")
	}
	sb.WriteString("}\n")
	sb.WriteString("- \"come stai?\" → {\"tools\": []")
	if hasMemory {
		sb.WriteString(", \"sessions\": [], \"topics\": []")
	}
	sb.WriteString("}\n\n")
	sb.WriteString(fmt.Sprintf("MESSAGGIO UTENTE: %q", text))
	return sb.String()
}

// routeLLM chiede al modello quali tool invocare, quali sessioni caricare e quali topic
// (tra quelli pre-filtrati) iniettare. Riprova fino a 3 volte se il JSON non è valido.
func (c *Coordinator) routeLLM(ctx context.Context, text, toolContext string, filteredTopics []journal.Topic, filteredSessions []journal.SessionEntry) routerResponse {
	for range 3 {
		response, err := c.routerClient.ChatOnce(ctx, c.routerModel, c.buildRouterPrompt(text, toolContext, filteredTopics, filteredSessions))
		if err != nil {
			return routerResponse{}
		}

		jsonText, err := llmutil.ExtractJSON(response)
		if err != nil {
			continue
		}

		var parsed struct {
			Tools    []json.RawMessage `json:"tools"`
			Sessions []string          `json:"sessions"`
			Topics   []string          `json:"topics"`
		}
		if err := json.Unmarshal([]byte(jsonText), &parsed); err != nil {
			continue
		}

		var calls []routerCall
		for _, elem := range parsed.Tools {
			var rc routerCall
			if err := json.Unmarshal(elem, &rc); err == nil && rc.Name != "" {
				calls = append(calls, rc)
				continue
			}
			// fallback: elemento stringa — usa il messaggio completo come arg
			var name string
			if err := json.Unmarshal(elem, &name); err == nil && name != "" {
				calls = append(calls, routerCall{Name: name, Arg: text})
			}
		}
		return routerResponse{toolCalls: calls, sessions: parsed.Sessions, topics: parsed.Topics}
	}
	return routerResponse{}
}

// Run è il punto di ingresso del Coordinator.
func (c *Coordinator) Run(ctx context.Context, req Request) <-chan Event {
	out := make(chan Event, 16)
	go func() {
		defer close(out)

		// Slash command esplicito → bypass del routing LLM.
		if req.Trigger != "" {
			t, ok := c.findTool(req.Trigger)
			if !ok {
				emit(ctx, out, ErrorEvent{
					AgentName: "coordinator",
					Err:       fmt.Errorf("nessun tool registrato per %q", req.Trigger),
				})
				return
			}
			res, err := t.Run(ctx, req.Text)
			if err != nil {
				emit(ctx, out, ErrorEvent{AgentName: t.Name, Err: err})
				return
			}
			if res.Text != "" {
				emit(ctx, out, ChunkEvent{AgentName: t.Name, Text: res.Text})
			}
			return
		}

		// LLM routing: loop agentico (max 3 round).
		if c.routerClient != nil && c.routerModel != "" {
			originalText := req.Text

			// Step 0: pre-filtra topic (LLM, batched) → poi trova sessioni correlate (Go, free).
			var filteredTopics []journal.Topic
			var filteredSessions []journal.SessionEntry
			if c.journal != nil {
				if allTopics := c.journal.Topics(); len(allTopics) > 0 {
					filteredTopics = c.filterTopics(ctx, originalText, allTopics)
				}
				if len(filteredTopics) > 0 {
					filteredSessions = sessionsForTopics(filteredTopics, c.journal.Sessions())
					emit(ctx, out, ContextEvent{
						AgentName: "router",
						Content:   fmt.Sprintf("router: %d topic, %d sessioni correlate", len(filteredTopics), len(filteredSessions)),
					})
				}
			}

			ran := make(map[string]bool)
			loadedSessions := make(map[string]bool)
			var toolContext strings.Builder

			for range 3 {
				resp := c.routeLLM(ctx, originalText, toolContext.String(), filteredTopics, filteredSessions)

				// Carica sessioni (solo al primo round; dedup via loadedSessions).
				if len(resp.sessions) > 0 && c.store != nil {
					sessionMsgs := loadSessions(c.store, resp.sessions, loadedSessions)
					if len(sessionMsgs) > 0 {
						req.History = append(req.History, sessionMsgs...)
						emit(ctx, out, ContextEvent{
							AgentName: "router",
							Content:   fmt.Sprintf("router: %d sessioni passate caricate come context", len(sessionMsgs)),
						})
					}
				}

				// Inietta topic rilevanti (solo al primo round via dedup implicito: il prompt
				// include il menu solo quando toolContext è vuoto).
				if len(resp.topics) > 0 && c.journal != nil {
					var injected []string
					for _, name := range resp.topics {
						t, ok := c.journal.TopicByName(name)
						if !ok {
							continue
						}
						req.History = append(req.History, ollama.Message{
							Role:    "system",
							Content: fmt.Sprintf("TOPIC DAL JOURNAL — %s: %s", t.Name, t.Definition),
						})
						injected = append(injected, t.Name)
					}
					if len(injected) > 0 {
						emit(ctx, out, ContextEvent{
							AgentName: "router",
							Content:   fmt.Sprintf("router: topic iniettati: %s", strings.Join(injected, ", ")),
						})
					}
				}

				if len(resp.toolCalls) == 0 {
					break
				}
				anyNew := false
				for _, tc := range resp.toolCalls {
					if ran[tc.Name] {
						continue
					}
					t, ok := c.findToolByName(tc.Name)
					if !ok {
						continue
					}
					arg := tc.Arg
					if t.PassFullMessage || arg == "" {
						arg = buildContextArg(req.History, originalText)
					}
					emit(ctx, out, ContextEvent{
						AgentName: "router",
						Content:   fmt.Sprintf("router: eseguo %q (%s)", tc.Name, truncate(arg, 60)),
					})
					res, err := t.Run(ctx, arg)
					ran[tc.Name] = true
					if err != nil {
						emit(ctx, out, ErrorEvent{AgentName: tc.Name, Err: err})
						continue
					}
					if res.Text == "" {
						continue
					}
					anyNew = true
					// Direct: emette il risultato e termina.
					if t.Direct {
						emit(ctx, out, ChunkEvent{AgentName: t.Name, Text: res.Text})
						return
					}
					toolContext.WriteString(fmt.Sprintf("- %s: %s\n", tc.Name, truncate(res.Text, 150)))
					injected := res.Text
					if len(injected) > maxToolResultChars {
						injected = injected[:maxToolResultChars] + "\n[...troncato...]"
					}
					req.History = append(req.History, ollama.Message{
						Role:    "system",
						Content: fmt.Sprintf("[RISULTATO TOOL %s — già eseguito]\n%s\n[FINE RISULTATO]", tc.Name, injected),
					})
					emit(ctx, out, ContextEvent{
						AgentName: "router",
						Content:   fmt.Sprintf("router: context da %q pronto", tc.Name),
					})
				}
				if !anyNew {
					break
				}
			}
		}

		// Decisione vision: per-turno, niente stickiness. Vision SOLO se l'ultimo
		// messaggio user contiene immagini (carico subito dopo /image) e c'è un
		// visionModel configurato. Il follow-up senza immagini torna al chat model.
		if c.visionModel != "" && lastUserHasImages(req.History) {
			req.Model = c.visionModel
			emit(ctx, out, ContextEvent{
				AgentName: "router",
				Content:   fmt.Sprintf("router: turno con immagini → vision model %q", c.visionModel),
			})
		}

		// ChatAgent: risponde con tutto il context accumulato.
		for event := range c.chat.Handle(ctx, req) {
			select {
			case out <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// findTool cerca un tool per trigger string (es. "/web").
func (c *Coordinator) findTool(trigger string) (tools.Tool, bool) {
	for _, t := range c.tools {
		for _, trig := range t.Triggers {
			if trig == trigger {
				return t, true
			}
		}
	}
	return tools.Tool{}, false
}

// findToolByName cerca un tool per nome.
func (c *Coordinator) findToolByName(name string) (tools.Tool, bool) {
	for _, t := range c.tools {
		if t.Name == name {
			return t, true
		}
	}
	return tools.Tool{}, false
}

// emit invia un Event sul channel con escape su ctx cancel.
func emit(ctx context.Context, out chan<- Event, ev Event) {
	select {
	case out <- ev:
	case <-ctx.Done():
	}
}

// buildContextArg costruisce l'arg per i tool PassFullMessage iniettando
// gli ultimi 4 messaggi non-system dalla history come contesto conversazionale.
func buildContextArg(history []ollama.Message, currentText string) string {
	var recent []ollama.Message
	for i := len(history) - 1; i >= 0 && len(recent) < 4; i-- {
		if history[i].Role != "system" {
			recent = append([]ollama.Message{history[i]}, recent...)
		}
	}
	if len(recent) == 0 {
		return currentText
	}
	var sb strings.Builder
	for _, m := range recent {
		sb.WriteString("[" + m.Role + "]: " + m.Content + "\n")
	}
	sb.WriteString("[user]: " + currentText)
	return sb.String()
}

// lastUserHasImages ritorna true se l'ultimo messaggio con Role="user" in history
// contiene immagini. Usata per decidere se attivare il vision model per il turno.
func lastUserHasImages(history []ollama.Message) bool {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			return len(history[i].Images) > 0
		}
	}
	return false
}

// truncate tronca s a maxLen caratteri.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
