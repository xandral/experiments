// Package agent definisce i tipi base dell'architettura multi-agent (M10).
//
// Forma generale: ogni agente è una scatola che, ricevuta una Request,
// spawna goroutine internamente e restituisce un channel di Event. Il
// Coordinator orchestra N agenti in parallelo via fan-in; il consumer
// (chat.go) consuma il channel risultante con un type switch.
package agent

import (
	"context"

	"github.com/xandral/experiments/local-assistant/internal/ollama"
)

// Request è l'input che il Coordinator passa a un agente.
//
// Il Coordinator si occupa di parsare gli slash command e di passare al
// agente già un payload "pulito": se l'utente ha scritto "/web https://...",
// Text contiene solo l'URL e Trigger contiene "web". L'agente non parsa
// la sintassi della shell.
type Request struct {
	Text    string
	History []ollama.Message
	Trigger string // "web", "read", "image", ... vuoto se generico
	Model   string // override modello per questo turno (es. vision); vuoto = default ChatAgent
}

// ---------- Events ----------

// Event è un sum type implementato via interfaccia con metodo marker privato.
//
// Idiomatic Go: un metodo `isEvent()` minuscolo (privato al package) garantisce
// che SOLO i tipi definiti in questo package possono soddisfare l'interfaccia.
// Conseguenza: il type switch nel consumer è esaustivo per costruzione —
// nessun nuovo Event può comparire da fuori.
type Event interface {
	isEvent()
}

// ChunkEvent: pezzo di testo destinato all'utente. Tipicamente emesso dal
// Synthesizer durante streaming LLM (un ChunkEvent per ogni token batch).
type ChunkEvent struct {
	AgentName string
	Text      string
}

// ContextEvent: testo "raccolto" da un Retriever, da iniettare al Synthesizer
// come background context. NON va mostrato direttamente all'utente.
// Esempio: WebRetriever fetcha un articolo → emette ContextEvent col testo
// estratto. Il Coordinator lo accumula e lo gira al Synthesizer.
type ContextEvent struct {
	AgentName string
	Content   string
}

// ErrorEvent: errore non fatale degno di nota. L'agente continua se può.
// Per errori fatali: l'agente chiude semplicemente il channel.
type ErrorEvent struct {
	AgentName string
	Err       error
}

func (ChunkEvent) isEvent()   {}
func (ContextEvent) isEvent() {}
func (ErrorEvent) isEvent()   {}

// StreamClient è qualsiasi backend LLM che supporta chat in streaming.
// Implementato sia da *ollama.Client che da *openai.Client.
type StreamClient interface {
	ChatStream(ctx context.Context, model string, messages []ollama.Message, onChunk func(string)) error
}

