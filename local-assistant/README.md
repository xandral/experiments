# local-assistant

Assistente personale CLI con memoria persistente strutturata. Usa un LLM locale (Ollama) o remoto (OpenAI).

> **Status**: progetto personale di apprendimento Go. Nessuna licenza, niente garanzie,
> non pensato per produzione. Pubblicato come "ongoing" — work in progress visibile.

## Installazione

```bash
go build -o assistant ./cmd/assistant/
```

Richiede Ollama in esecuzione (`ollama serve`) oppure `OPENAI_API_KEY` nell'ambiente.

## Utilizzo

```bash
assistant ask "domanda one-shot"
assistant chat                        # REPL interattiva
assistant chat --session nome         # carica sessione esistente
assistant chat --model llama3         # override modello
```

### Comandi nel REPL

```
/help                  mostra i comandi
/exit                  esci (auto-save + journal)
/clear                 svuota la history
/save [nome]           salva la sessione
/list                  elenca sessioni salvate
/read <path>           carica file testuale nel context
/image [path]          carica immagine (path o clipboard)
/web <url>             scarica pagina web nel context
/extract [path] prompt estrae dati da PDF o immagine
/config                mostra modello corrente
/config model <nome>   cambia modello al volo
```

---

## Architettura

### Componenti

```
App
├── StreamClient     → chat + tool vision     (ollama o openai)
├── RouterClient     → routing JSON           (ollama o openai)
├── Journal          → memoria semantica ed episodica
├── Storage          → sessioni JSON su filesystem
└── ToolList         → web, read, extract, calendar

Coordinator          → orchestra ogni messaggio
├── filterTopics()   → LLM batched: pre-seleziona topic rilevanti
├── sessionsForTopics() → Go puro: trova sessioni via backlink
└── routeLLM()       → LLM: decide tool + sessioni + topic in una call
```

### Flusso per ogni messaggio

```
query utente
    │
    ├─ slash command esplicito → tool diretto, stop
    │
    ▼ Step 0 — filterTopics (LLM, batch da 20)
    │  "quali topic del journal sono rilevanti per questa query?"
    │  → subset piccolo di Topic
    │
    ▼ Step 1 — sessionsForTopics (Go, zero LLM call)
    │  legge Topic.Sessions (backlink in-memory)
    │  → sessioni che hanno discusso quei topic
    │
    ▼ Loop routing, max 3 round
    │  Round 0: prompt con tool + sessioni + topic pre-filtrati
    │           → {"tools":[...], "sessions":[...], "topics":[...]}
    │           → carica sessioni, inietta topic, esegue tool
    │  Round 1+: prompt con soli tool (per flussi multi-step)
    │
    ▼ Pick model (per turno, no stickiness)
    │  ultimo user msg ha immagini && visionModel != "" → vision
    │  altrimenti → chat model
    │
    ▼ ChatAgent
       vede history + context accumulato → risponde in streaming
```

### Vision model

Il `Coordinator` decide per ogni turno se usare il vision model: scansiona l'ultimo
messaggio user nella history, e se contiene immagini (caricate via `/image`) passa
`visionModel` al `ChatAgent` come override. Niente stickiness: il turno successivo
torna al chat model di default.

Con OpenAI (`gpt-4o-mini`) il `VisionModel` è vuoto perché il modello è già
multimodale — l'override non scatta mai.

### Costo LLM per messaggio

| Caso | Call |
|------|------|
| Nessun journal, query semplice | 2 (router + chat) |
| N topic, nessun tool | ⌈N/20⌉ + 2 |
| N topic + 1 tool | ⌈N/20⌉ + 3 |

---

## Journal (memoria persistente)

Tre file markdown in `~/.local-assistant/journal/`:

| File | Contenuto |
|------|-----------|
| `topics.md` | vocabolario: nome, definizione, data prima vista |
| `timeline.md` | data → sessioni → topic toccati |
| `sessions.md` | data → nome → summary narrativo |

### Struttura in memoria

```go
Topic {
    Name, Definition, FirstSeen string
    Sessions []string   // backlink verso le sessioni che lo hanno discusso
                        // in-memory, ricostruito da timeline.md all'avvio
}

SessionEntry {
    Date, Session, Summary string
    Topics []string     // forward edge: topic discussi in questa sessione
}
```

Il grafo Topic ↔ Session è bipartito: `timeline.md` è la fonte di verità,
i backlink `Topic.Sessions` vengono ricostruiti in memoria a ogni `LoadOrInit`.

### Flusso a `/exit`

1. Salva la sessione (se named o confermata dall'utente)
2. LLM estrae topic nuovi + topic noti toccati + summary narrativo
3. Preview mostrata all'utente → conferma `y/N`
4. `journal.Save()` aggiorna i tre file

---

## Sessioni

Salvate come JSON in `~/.local-assistant/sessions/`. Ogni sessione contiene history completa, modello usato e system prompt.

---

## Tool

| Tool | Trigger | Routing |
|------|---------|---------|
| `web` | `/web <url>` | automatico |
| `read` | `/read <path>` | — |
| `extract` | `/extract [path] prompt` | automatico |
| `calendar` | — | automatico |

I tool con `Direct: true` (es. `calendar` per query read-only) restituiscono
il risultato direttamente senza passare dal ChatAgent.

### Setup Google Calendar

Il tool `calendar` legge/scrive sul tuo Google Calendar via OAuth2. Setup una tantum:

1. Vai su https://console.cloud.google.com/ → crea un progetto
2. Abilita la **Google Calendar API**
3. Crea credenziali OAuth2 di tipo **Desktop app** e scarica il JSON
4. Salvalo come `~/.local-assistant/google_credentials.json`

Al primo uso del tool si apre il browser per il consenso. Il token viene salvato
in `~/.local-assistant/google_token.json` e refreshato automaticamente.

---

## Configurazione

```
~/.local-assistant/
├── config.json              # opzionale: model, vision_model
├── .env                     # opzionale: OPENAI_API_KEY=...
├── google_credentials.json  # opzionale: per il tool calendar
├── google_token.json        # generato al primo OAuth2 del tool calendar
├── journal/
│   ├── topics.md
│   ├── timeline.md
│   └── sessions.md
└── sessions/
    └── <nome>.json
```

Variabili d'ambiente (settabili anche via `~/.local-assistant/.env`):

| Variabile | Default | Descrizione |
|-----------|---------|-------------|
| `OPENAI_API_KEY` | — | se presente, usa OpenAI invece di Ollama |
| `OLLAMA_HOST` | `http://localhost:11434` | URL base Ollama |

File `~/.local-assistant/config.json` (opzionale):

```json
{
  "model": "llama3",
  "vision_model": "qwen2.5vl:7b"
}
```
