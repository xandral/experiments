package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/xandral/experiments/local-assistant/internal/agent"
	"github.com/xandral/experiments/local-assistant/internal/config"
	"github.com/xandral/experiments/local-assistant/internal/journal"
	"github.com/xandral/experiments/local-assistant/internal/ollama"
	"github.com/xandral/experiments/local-assistant/internal/openai"
	"github.com/xandral/experiments/local-assistant/internal/storage"
	"github.com/xandral/experiments/local-assistant/internal/tools"
)

// App raccoglie l'infrastruttura condivisa tra i sottocomandi (ask, chat, ...).
// Inizializzata una sola volta in Run e passata ai singoli handler.
type App struct {
	StreamClient agent.StreamClient // chat + tool vision/extract
	RouterClient agent.RouterClient // routing JSON (filterTopics, routeLLM, tool)
	ChatModel    string             // modello per ChatAgent
	RouterModel  string             // modello per routing (filterTopics, routeLLM, tool)
	VisionModel  string             // modello per messaggi con immagini
	Journal      *journal.Journal
	Store        storage.Storage
}

// initApp inizializza client, tool, journal e storage condivisi.
// Rileva OPENAI_API_KEY e configura il backend LLM di conseguenza.
func initApp(ctx context.Context) (*App, error) {
	config.LoadDotEnv()
	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "[config] %v (uso default)\n", err)
	}

	store, err := storage.NewFileStorage("")
	if err != nil {
		return nil, fmt.Errorf("init storage: %w", err)
	}

	jour, err := journal.NewJournal("")
	if err != nil {
		return nil, fmt.Errorf("init journal: %w", err)
	}
	if err := jour.LoadOrInit(); err != nil {
		return nil, fmt.Errorf("load journal: %w", err)
	}

	ollamaClient := ollama.NewClient("")

	app := &App{
		ChatModel:    cfg.Model,
		RouterModel:  cfg.Model,
		VisionModel:  cfg.VisionModel,
		StreamClient: ollamaClient,
		RouterClient: ollamaClient,
		Journal:      jour,
		Store:        store,
	}

	if apiKey := os.Getenv("OPENAI_API_KEY"); apiKey != "" {
		oai := openai.NewClient(apiKey)
		app.StreamClient = oai
		app.RouterClient = oai
		app.ChatModel = "gpt-4o-mini"
		app.RouterModel = "gpt-4o-mini"
		app.VisionModel = "" // gpt-4o-mini è già multimodale, niente switch per turno
		rprintln("[OpenAI gpt-4o-mini: routing + chat + tools]")
	} else {
		pingCtx, pingCancel := context.WithTimeout(ctx, 3*time.Second)
		pingErr := ollamaClient.Ping(pingCtx)
		pingCancel()
		if pingErr != nil {
			return nil, fmt.Errorf("ollama non raggiungibile (%s): %v\nAvvia Ollama con: ollama serve", ollamaClient.BaseURL, pingErr)
		}
	}

	return app, nil
}

// buildToolList costruisce la lista tool con il router model corrente.
// Chiamato a ogni newCoordinator così i tool rispettano eventuali override via /config.
func (app *App) buildToolList(routerModel string) []tools.Tool {
	list := tools.GetDefaultTools()
	list = append(list, tools.ExtractTool(app.StreamClient, routerModel, app.VisionModel))
	list = append(list, tools.CalendarAgent(app.RouterClient, routerModel))
	return list
}

// newCoordinator costruisce un Coordinator con i modelli specificati.
// Usato sia da chat (con override da sessione/flag) che da ask (one-shot).
func (app *App) newCoordinator(chatModel, routerModel, systemPrompt string) *agent.Coordinator {
	chatAgent := agent.NewChatAgent(app.StreamClient, chatModel, systemPrompt)
	return agent.NewCoordinator(chatAgent, app.Journal, app.Store, app.buildToolList(routerModel), app.RouterClient, routerModel, app.VisionModel)
}
