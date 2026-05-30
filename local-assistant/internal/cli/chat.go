package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xandral/experiments/local-assistant/internal/agent"
	"github.com/xandral/experiments/local-assistant/internal/journal"
	"github.com/xandral/experiments/local-assistant/internal/ollama"
	"github.com/xandral/experiments/local-assistant/internal/storage"
	"github.com/xandral/experiments/local-assistant/internal/tools"
)

// chatSession raccoglie lo stato mutabile di una sessione REPL.
// L'infrastruttura condivisa (client, tool, journal) è in app.
type chatSession struct {
	app              *App
	routerModel string
	chatModel        string
	systemPrompt     string
	rawInput         *rawInput
	coordinator      *agent.Coordinator
	history          []ollama.Message
	sessionName      string
	committed        bool
	createdAt        time.Time
}

// handleChat è il punto di ingresso del sottocomando `chat`.
func handleChat(ctx context.Context, app *App, args []string) error {
	s, err := setupSession(app, args)
	if err != nil {
		return err
	}
	defer s.rawInput.Close()

	s.initHistory()
	rprintln("Type: /exit to quit")
	return s.replLoop(ctx)
}

// setupSession inizializza i flag chat-specifici e carica l'eventuale sessione.
func setupSession(app *App, args []string) (*chatSession, error) {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	systemPrompt := fs.String("system", "", "system prompt")
	model := fs.String("model", app.ChatModel, "modello LLM (chat e routing)")
	sessionFlag := fs.String("session", "", "session name to load")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	rawInput, err := newRawInput("> ")
	if err != nil {
		return nil, fmt.Errorf("init input: %w", err)
	}

	s := &chatSession{
		app:         app,
		chatModel:   *model,
		routerModel: *model,
		systemPrompt:     *systemPrompt,
		rawInput:         rawInput,
	}

	if err := s.loadSession(*sessionFlag); err != nil {
		rawInput.Close()
		return nil, err
	}
	s.rebuildAgents()
	return s, nil
}

// loadSession carica una sessione esistente da disco se il nome è specificato.
func (s *chatSession) loadSession(name string) error {
	if name == "" {
		return nil
	}
	s.committed = true
	loaded, err := s.app.Store.Load(name)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			rprintln("session %q not found, starting new", name)
			return nil
		}
		return fmt.Errorf("load session: %w", err)
	}
	s.sessionName = loaded.Name
	s.history = loaded.History
	s.createdAt = loaded.CreatedAt
	if loaded.System != "" {
		s.systemPrompt = loaded.System
	}
	if loaded.Model != "" {
		s.routerModel = loaded.Model
		s.chatModel = loaded.Model
	}
	rprintln("loaded session %q (%d messages)", s.sessionName, len(s.history))
	return nil
}

// initHistory imposta il nome sessione di default e inietta system prompt e journal index.
func (s *chatSession) initHistory() {
	if s.sessionName == "" {
		s.sessionName = "session-" + time.Now().Format("2006-01-02-150405")
	}
	if s.systemPrompt != "" && len(s.history) == 0 {
		s.history = append(s.history, ollama.Message{Role: "system", Content: s.systemPrompt})
	}
	if s.app.Journal.TopicCount() > 0 {
		rprintln("[journal: %d topic disponibili, selezionati per ogni messaggio]", s.app.Journal.TopicCount())
	}
}

// rebuildAgents ricrea ChatAgent, Retriever e Coordinator (usato anche da /config).
func (s *chatSession) rebuildAgents() {
	s.coordinator = s.app.newCoordinator(s.chatModel, s.routerModel, s.systemPrompt)
}

// save persiste la sessione corrente su disco.
func (s *chatSession) save() error {
	if s.createdAt.IsZero() {
		s.createdAt = time.Now()
	}
	return s.app.Store.Save(s.sessionName, &storage.Session{
		Name:      s.sessionName,
		Model:     s.routerModel,
		System:    s.systemPrompt,
		History:   s.history,
		CreatedAt: s.createdAt,
	})
}

// askYN stampa una domanda e attende y/N dall'utente.
func (s *chatSession) askYN(question string) bool {
	s.rawInput.SetPrompt(question + " [y/N] ")
	defer s.rawInput.SetPrompt("> ")
	ans, err := s.rawInput.Readline()
	if err != nil {
		return false
	}
	return strings.ToLower(strings.TrimSpace(ans)) == "y"
}

// replLoop è il ciclo principale del REPL: legge input, dispatcha comandi o messaggi.
func (s *chatSession) replLoop(ctx context.Context) error {
	for {
		input, err := s.rawInput.Readline()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, errInterrupt) {
				break
			}
			return fmt.Errorf("readline: %w", err)
		}
		text := strings.TrimSpace(input)
		if text == "" {
			continue
		}
		if exit := s.handleCommand(ctx, text); exit {
			return nil
		}
	}

	// Ctrl+D / Ctrl+C: salva silenziosamente solo se la sessione era già stata salvata.
	if s.committed {
		if err := s.save(); err != nil {
			rprintln("save failed: %v", err)
		} else {
			rprintln("\r\nsaved %q", s.sessionName)
		}
	}
	return nil
}

// handleCommand dispatcha il testo al gestore corretto.
// Ritorna true se il REPL deve terminare.
func (s *chatSession) handleCommand(ctx context.Context, text string) (exit bool) {
	switch {
	case text == "/help":
		s.cmdHelp()
	case text == "/clear":
		s.cmdClear()
	case text == "/list":
		s.cmdList()
	case text == "/save" || strings.HasPrefix(text, "/save "):
		s.cmdSave(text)
	case strings.HasPrefix(text, "/read "):
		s.cmdRead(ctx, text)
	case text == "/image" || strings.HasPrefix(text, "/image "):
		s.cmdImage(text)
	case strings.HasPrefix(text, "/config"):
		s.cmdConfig(text)
	case text == "/exit":
		s.cmdExit(ctx)
		return true
	default:
		s.runMessage(ctx, text)
	}
	return false
}

func (s *chatSession) cmdHelp() {
	rprintln("commands:")
	rprintln("  /help                       show this help")
	rprintln("  /exit                       esci (auto-save se named)")
	rprintln("  /clear                      svuota la history")
	rprintln("  /list                       elenca sessioni salvate")
	rprintln("  /save [name]                salva sessione (o rinomina)")
	rprintln("  /read <path>                carica file testuale nel context")
	rprintln("  /image [path]               carica immagine (path o clipboard)")
	rprintln("  /web <url>                  scarica pagina web nel context")
	rprintln("  /extract [path] <prompt>    estrae valore da PDF/immagine")
	rprintln("  /config                     mostra config corrente")
	rprintln("  /config model <nome>        cambia modello al volo")
}

func (s *chatSession) cmdClear() {
	s.history = s.history[:0]
	rprintln("history cleared")
	if s.systemPrompt != "" {
		s.history = append(s.history, ollama.Message{Role: "system", Content: s.systemPrompt})
	}
}

func (s *chatSession) cmdList() {
	names, err := s.app.Store.List()
	if err != nil {
		rprintln("list failed: %v", err)
		return
	}
	if len(names) == 0 {
		rprintln("no saved sessions")
		return
	}
	summaryFor := make(map[string]string)
	for _, sess := range s.app.Journal.Sessions() {
		summaryFor[sess.Session] = sess.Summary
	}
	for _, n := range names {
		if sum := summaryFor[n]; sum != "" {
			rprintln("  %-28s  %s", n, sum)
		} else {
			rprintln("  %s", n)
		}
	}
}

func (s *chatSession) cmdSave(text string) {
	parts := strings.Fields(text)
	if len(parts) > 1 {
		s.sessionName = parts[1]
	}
	s.committed = true
	if err := s.save(); err != nil {
		rprintln("save failed: %v", err)
		return
	}
	rprintln("saved as %q", s.sessionName)
}

func (s *chatSession) cmdRead(ctx context.Context, text string) {
	path := strings.TrimSpace(strings.TrimPrefix(text, "/read"))
	content, err := tools.ReadFile(ctx, path)
	if err != nil {
		rprintln("read failed: %v", err)
		return
	}
	if strings.TrimSpace(content) == "" {
		rprintln("[read: %s — nessun testo estratto (forse PDF scansione, prova /image)]", path)
		return
	}
	s.history = append(s.history, ollama.Message{
		Role:    "user",
		Content: fmt.Sprintf("[File: %s]\n%s\n[Fine file]", path, content),
	})
	rprintln("[read: %s, %d caratteri caricati nel context]", path, len(content))
}

func (s *chatSession) cmdImage(text string) {
	arg := strings.TrimSpace(strings.TrimPrefix(text, "/image"))
	var b64 string
	var err error
	if arg == "" {
		b64, err = tools.ReadImageFromClipboard()
	} else {
		b64, err = tools.ReadImageFromPath(arg)
	}
	if err != nil {
		rprintln("image failed: %v", err)
		return
	}
	s.history = append(s.history, ollama.Message{
		Role:    "user",
		Content: "[immagine caricata]",
		Images:  []string{b64},
	})
	rprintln("[image: caricata nel context — scrivi il tuo prompt]")
}

func (s *chatSession) cmdConfig(text string) {
	parts := strings.Fields(text)
	switch {
	case len(parts) == 3 && parts[1] == "model":
		s.routerModel = parts[2]
		s.chatModel = parts[2]
		s.rebuildAgents()
		rprintln("[config: model → %q]", s.routerModel)
	case len(parts) == 3 && parts[1] == "chat-model":
		s.chatModel = parts[2]
		s.rebuildAgents()
		rprintln("[config: chat-model → %q]", s.chatModel)
	default:
		rprintln("  coordinator-model: %s", s.routerModel)
		rprintln("  chat-model:        %s", s.chatModel)
		rprintln("  vision-model:      %s", s.app.VisionModel)
		rprintln("uso: /config model <nome> | /config chat-model <nome>")
	}
}

func (s *chatSession) cmdExit(ctx context.Context) {
	if s.committed {
		if err := s.save(); err != nil {
			rprintln("save failed: %v", err)
		} else {
			rprintln("saved %q", s.sessionName)
		}
	} else if s.askYN(fmt.Sprintf("save throwaway session %q?", s.sessionName)) {
		if err := s.save(); err != nil {
			rprintln("save failed: %v", err)
		} else {
			rprintln("saved %q", s.sessionName)
		}
	}

	rprintln("[journal: estraggo topic e summary con %s (può richiedere ~30s a freddo)...]", s.routerModel)
	summary, err := journal.Summarize(ctx, s.app.StreamClient, s.routerModel, s.history, s.app.Journal)
	if err != nil {
		rprintln("[journal: summarize fallito: %v]", err)
		return
	}
	if summary == nil {
		rprintln("[journal: chat troppo corta, niente da archiviare]")
		return
	}

	fmt.Println()
	rprintln("=== Preview journal ===")
	if len(summary.TopicsNew) > 0 {
		rprintln("Topic NUOVI:")
		for _, t := range summary.TopicsNew {
			rprintln("  + %s: %s", t.Name, t.Definition)
		}
	}
	if len(summary.TopicsReferenced) > 0 {
		rprintln("Topic GIA' NOTI toccati:")
		for _, name := range summary.TopicsReferenced {
			rprintln("  · %s", name)
		}
	}
	rprintln("Summary:")
	rprintln("  %s", summary.SessionSummary)
	rprintln("=======================")

	if !s.askYN("Salvare nel journal?") {
		rprintln("[journal: scartato]")
		return
	}

	added := 0
	for _, t := range summary.TopicsNew {
		if s.app.Journal.AddTopic(t) {
			added++
		}
	}
	s.app.Journal.AddSession(journal.SessionEntry{
		Date:    time.Now().Format("2006-01-02"),
		Session: s.sessionName,
		Topics:  append(summary.TopicsReferenced, topicNames(summary.TopicsNew)...),
		Summary: summary.SessionSummary,
	})
	if err := s.app.Journal.Save(); err != nil {
		rprintln("[journal: save fallito: %v]", err)
		return
	}
	rprintln("[journal: salvato — %d topic nuovi, %d riferimenti, 1 sessione]", added, len(summary.TopicsReferenced))
}

// runMessage invia il testo al coordinator e stampa la risposta in streaming.
func (s *chatSession) runMessage(ctx context.Context, text string) {
	trigger, payload := parseTrigger(text)
	req := agent.Request{
		Text:    payload,
		History: s.history,
		Trigger: trigger,
	}

	var responseSb strings.Builder
	for ev := range s.coordinator.Run(ctx, req) {
		switch e := ev.(type) {
		case agent.ChunkEvent:
			// In raw mode "\n" non torna a colonna 0: sostituiamo con "\r\n" per il display.
			fmt.Print(strings.ReplaceAll(e.Text, "\n", "\r\n"))
			responseSb.WriteString(e.Text)
		case agent.ErrorEvent:
			rprintln("\r\n[err %s: %v]", e.AgentName, e.Err)
		case agent.ContextEvent:
			if e.Content != "" {
				rprintln("[%s]", e.Content)
			}
		}
	}
	rprintln("")

	response := responseSb.String()
	s.history = append(s.history, ollama.Message{Role: "user", Content: text})
	if response != "" {
		s.history = append(s.history, ollama.Message{Role: "assistant", Content: response})
	}
}

// parseTrigger estrae il trigger (slash command tool) e il payload dal testo utente.
func parseTrigger(text string) (trigger, payload string) {
	if !strings.HasPrefix(text, "/") {
		return "", text
	}
	parts := strings.SplitN(text, " ", 2)
	cmd := parts[0]
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}
	switch cmd {
	case "/web":
		words := strings.SplitN(arg, " ", 2)
		return cmd, words[0]
	case "/extract":
		return cmd, arg
	}
	return "", text
}

// rprintln stampa con "\r\n" finale (necessario in raw mode).
func rprintln(format string, args ...any) {
	fmt.Printf(format+"\r\n", args...)
}

func topicNames(topics []journal.Topic) []string {
	names := make([]string, 0, len(topics))
	for _, t := range topics {
		names = append(names, t.Name)
	}
	return names
}
