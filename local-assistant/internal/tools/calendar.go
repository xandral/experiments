package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	gcal "google.golang.org/api/calendar/v3"
)

// ── Calendar Agent ────────────────────────────────────────────────────────────

// calendarParams è il JSON che l'LLM produce per descrivere operazione e parametri.
type calendarParams struct {
	Operation      string `json:"operation"`            // list | create | update | delete
	DateFrom       string `json:"date_from"`            // YYYY-MM-DD
	DateTo         string `json:"date_to"`              // YYYY-MM-DD
	Title          string `json:"title"`                // per create
	Time           string `json:"time"`                 // HH:MM per create
	DurationMins   int    `json:"duration_minutes"`     // per create
	Description    string `json:"description"`          // per create (opzionale)
	SearchTitle    string `json:"search_title"`         // per update/delete
	NewTitle       string `json:"new_title"`            // per update
	NewDate        string `json:"new_date"`             // YYYY-MM-DD per update
	NewTime        string `json:"new_time"`             // HH:MM per update
	NewDurationMin int    `json:"new_duration_minutes"` // per update
}

// buildCalendarAgentPrompt costruisce il prompt per l'LLM con solo la data odierna come ancora.
func buildCalendarAgentPrompt(now time.Time, userMessage string) string {
	italianDays := [7]string{"domenica", "lunedì", "martedì", "mercoledì", "giovedì", "venerdì", "sabato"}
	todayStr := fmt.Sprintf("%s %s", italianDays[now.Weekday()], now.Format("2006-01-02"))

	return fmt.Sprintf(`Sei un assistente Google Calendar. Oggi è %s. Le settimane iniziano il lunedì.

Analizza il messaggio e restituisci un JSON con i parametri dell'operazione richiesta.

OPERAZIONI:
- "list"   → leggi agenda (date_from e date_to obbligatori, YYYY-MM-DD)
- "create" → crea evento  (date_from=data evento, title, time=HH:MM, duration_minutes, description opzionale)
- "update" → modifica evento (date_from+date_to per trovarlo, search_title, campi new_* per cosa cambia)
- "delete" → elimina evento  (date_from+date_to per trovarlo, search_title opzionale)

FORMATO — JSON puro con tutti i campi, non usati = "" o 0:
{"operation":"","date_from":"","date_to":"","title":"","time":"","duration_minutes":0,"description":"","search_title":"","new_title":"","new_date":"","new_time":"","new_duration_minutes":0}

IMPORTANTE: date_from, date_to, new_date devono essere SOLO "YYYY-MM-DD", mai includere orari.

Rispondi SOLO con JSON valido, zero preamboli.

MESSAGGIO: %q`, todayStr, userMessage)
}

// LLMCaller è l'interfaccia minima per fare una chiamata LLM one-shot.
// Soddisfatta sia da *ollama.Client che da *openai.Client — nessun import cycle.
type LLMCaller interface {
	ChatOnce(ctx context.Context, model string, prompt string) (string, error)
}

// parseCalendarIntent chiama l'LLM e parsa il JSON risultante.
func parseCalendarIntent(ctx context.Context, caller LLMCaller, model, text string) (*calendarParams, error) {
	prompt := buildCalendarAgentPrompt(time.Now(), text)

	raw, err := caller.ChatOnce(ctx, model, prompt)
	if err != nil {
		return nil, err
	}

	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end < start {
		return nil, fmt.Errorf("nessun JSON nella risposta: %q", raw)
	}

	var params calendarParams
	if err := json.Unmarshal([]byte(raw[start:end+1]), &params); err != nil {
		return nil, fmt.Errorf("unmarshal: %w (%q)", err, raw[start:end+1])
	}
	return &params, nil
}

// CalendarAgent è il tool unificato per tutte le operazioni CRUD su Google Calendar.
// L'LLM estrae operazione e date dal messaggio utente; il Go esegue le API call.
// Accetta un LLMCaller — passa s.routerClient per usare il modello più capace disponibile.
func CalendarAgent(caller LLMCaller, model string) Tool {
	return Tool{
		Name:            "calendar",
		Description:     "gestisce Google Calendar: legge agenda, crea appuntamenti, modifica e cancella eventi. Usalo per qualsiasi richiesta riguardante calendario, agenda, riunioni o appuntamenti.",
		Triggers:        []string{"/cal", "/agenda", "/calendar"},
		PassFullMessage: true,
		Run: func(ctx context.Context, arg string) (ToolResult, error) {
			params, err := parseCalendarIntent(ctx, caller, model, arg)
			if err != nil {
				return ToolResult{}, fmt.Errorf("parsing intent: %w", err)
			}

			srv, err := getCalendarService(ctx)
			if err != nil {
				return ToolResult{}, err
			}

			switch params.Operation {
			case "list":
				return execCalendarList(ctx, srv, params)
			case "create":
				return execCalendarCreate(ctx, srv, params)
			case "update":
				return execCalendarUpdate(ctx, srv, params)
			case "delete":
				return execCalendarDelete(ctx, srv, params)
			default:
				return ToolResult{}, fmt.Errorf("operazione non riconosciuta: %q", params.Operation)
			}
		},
	}
}

// ── CRUD execution ────────────────────────────────────────────────────────────

func execCalendarList(ctx context.Context, srv *gcal.Service, params *calendarParams) (ToolResult, error) {
	from, to, err := parseDateParams(params.DateFrom, params.DateTo)
	if err != nil {
		return ToolResult{}, err
	}

	events, err := findEventsByRange(ctx, srv, from, to, "")
	if err != nil {
		return ToolResult{}, err
	}

	if len(events) == 0 {
		return ToolResult{Text: fmt.Sprintf("Nessun evento dal %s al %s.", params.DateFrom, params.DateTo)}, nil
	}

	var out strings.Builder
	out.WriteString(fmt.Sprintf("Eventi dal %s al %s:\n", params.DateFrom, params.DateTo))
	for _, ev := range events {
		if ev.AllDay {
			out.WriteString(fmt.Sprintf("- %s (tutto il giorno): %s\n", ev.StartDate, ev.Summary))
		} else {
			out.WriteString(fmt.Sprintf("- %s: %s\n", ev.Start.Format("02/01 15:04"), ev.Summary))
		}
	}
	return ToolResult{Text: strings.TrimRight(out.String(), "\n")}, nil
}

func execCalendarCreate(ctx context.Context, srv *gcal.Service, params *calendarParams) (ToolResult, error) {
	if params.DateFrom == "" {
		return ToolResult{}, fmt.Errorf("data evento non specificata")
	}
	timeStr := params.Time
	if timeStr == "" {
		timeStr = "09:00"
	}
	durationMins := params.DurationMins
	if durationMins <= 0 {
		durationMins = 60
	}

	start, err := time.ParseInLocation("2006-01-02 15:04", params.DateFrom+" "+timeStr, time.Local)
	if err != nil {
		return ToolResult{}, fmt.Errorf("data/ora non valida: %w", err)
	}
	end := start.Add(time.Duration(durationMins) * time.Minute)

	event := &gcal.Event{
		Summary:     params.Title,
		Description: params.Description,
		Start:       &gcal.EventDateTime{DateTime: start.Format(time.RFC3339)},
		End:         &gcal.EventDateTime{DateTime: end.Format(time.RFC3339)},
	}

	created, err := srv.Events.Insert("primary", event).Context(ctx).Do()
	if err != nil {
		return ToolResult{}, fmt.Errorf("Google Calendar API: %w", err)
	}
	return ToolResult{Text: fmt.Sprintf(
		"✓ Evento creato: %q\n  Data: %s alle %s (%d min)\n  Link: %s",
		params.Title, params.DateFrom, timeStr, durationMins, created.HtmlLink,
	)}, nil
}

func execCalendarDelete(ctx context.Context, srv *gcal.Service, params *calendarParams) (ToolResult, error) {
	from, to, err := parseDateParams(params.DateFrom, params.DateTo)
	if err != nil {
		return ToolResult{}, err
	}

	events, err := findEventsByRange(ctx, srv, from, to, params.SearchTitle)
	if err != nil {
		return ToolResult{}, err
	}

	if len(events) == 0 {
		msg := "Nessun evento trovato"
		if params.SearchTitle != "" {
			msg += fmt.Sprintf(" corrispondente a %q", params.SearchTitle)
		}
		return ToolResult{Text: msg + " nel periodo indicato."}, nil
	}
	if len(events) > 1 {
		return ToolResult{Text: "Trovati più eventi. Specifica quale vuoi eliminare:\n" + formatEventList(events)}, nil
	}

	ev := events[0]
	if err := srv.Events.Delete(ev.CalendarID, ev.ID).Context(ctx).Do(); err != nil {
		return ToolResult{}, fmt.Errorf("Google Calendar API (delete): %w", err)
	}
	timeStr := ev.Start.Format("02/01 15:04")
	if ev.AllDay {
		timeStr = ev.StartDate + " (tutto il giorno)"
	}
	return ToolResult{Text: fmt.Sprintf("✓ Evento eliminato: %q (%s)", ev.Summary, timeStr)}, nil
}

func execCalendarUpdate(ctx context.Context, srv *gcal.Service, params *calendarParams) (ToolResult, error) {
	from, to, err := parseDateParams(params.DateFrom, params.DateTo)
	if err != nil {
		return ToolResult{}, err
	}

	events, err := findEventsByRange(ctx, srv, from, to, params.SearchTitle)
	if err != nil {
		return ToolResult{}, err
	}

	if len(events) == 0 {
		msg := "Nessun evento trovato"
		if params.SearchTitle != "" {
			msg += fmt.Sprintf(" corrispondente a %q", params.SearchTitle)
		}
		return ToolResult{Text: msg + " nel periodo indicato."}, nil
	}
	if len(events) > 1 {
		return ToolResult{Text: "Trovati più eventi. Specifica quale vuoi modificare:\n" + formatEventList(events)}, nil
	}

	ev := events[0]
	fullEvent, err := srv.Events.Get(ev.CalendarID, ev.ID).Context(ctx).Do()
	if err != nil {
		return ToolResult{}, fmt.Errorf("caricamento evento: %w", err)
	}
	if err := applyCalUpdate(fullEvent, params); err != nil {
		return ToolResult{}, err
	}

	updated, err := srv.Events.Update(ev.CalendarID, ev.ID, fullEvent).Context(ctx).Do()
	if err != nil {
		return ToolResult{}, fmt.Errorf("Google Calendar API (update): %w", err)
	}

	newStartStr := updated.Start.Date + " (tutto il giorno)"
	if updated.Start.DateTime != "" {
		t, _ := time.Parse(time.RFC3339, updated.Start.DateTime)
		newStartStr = t.Local().Format("02/01 15:04")
	}
	return ToolResult{Text: fmt.Sprintf("✓ Evento aggiornato: %q — %s\n  Link: %s",
		updated.Summary, newStartStr, updated.HtmlLink)}, nil
}

// ── Shared helpers ────────────────────────────────────────────────────────────

type eventWithID struct {
	ID         string
	CalendarID string
	Summary    string
	Start      time.Time
	AllDay     bool
	StartDate  string
}

// parseDateParams converte stringhe YYYY-MM-DD in time.Time.
// Se dateTo è vuoto o non parsabile, usa dateFrom come giorno singolo.
func parseDateParams(dateFrom, dateTo string) (from, to time.Time, err error) {
	from, err = time.ParseInLocation("2006-01-02", dateFrom, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("data inizio non valida %q: %w", dateFrom, err)
	}
	to, err = time.ParseInLocation("2006-01-02", dateTo, time.Local)
	if err != nil {
		to = from
	}
	return from, to, nil
}

// findEventsByRange cerca eventi su tutti i calendari nel range from→to.
// titleFilter vuoto = nessun filtro sul titolo (case-insensitive substring).
func findEventsByRange(ctx context.Context, srv *gcal.Service, from, to time.Time, titleFilter string) ([]eventWithID, error) {
	to = to.Add(24*time.Hour - time.Second)

	calList, err := srv.CalendarList.List().Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("lista calendari: %w", err)
	}

	timeMin := from.Format(time.RFC3339)
	timeMax := to.Format(time.RFC3339)
	filter := strings.ToLower(titleFilter)
	seen := map[string]bool{}
	var results []eventWithID

	for _, cal := range calList.Items {
		evs, err := srv.Events.List(cal.Id).
			TimeMin(timeMin).
			TimeMax(timeMax).
			SingleEvents(true).
			OrderBy("startTime").
			Context(ctx).
			Do()
		if err != nil {
			continue
		}
		for _, ev := range evs.Items {
			if seen[ev.Id] {
				continue
			}
			if filter != "" && !strings.Contains(strings.ToLower(ev.Summary), filter) {
				continue
			}
			seen[ev.Id] = true
			summary := ev.Summary
			if summary == "" {
				summary = "(senza titolo)"
			}
			var start time.Time
			allDay := false
			startDate := ""
			if ev.Start.DateTime != "" {
				start, _ = time.Parse(time.RFC3339, ev.Start.DateTime)
				start = start.In(from.Location())
			} else if ev.Start.Date != "" {
				start, _ = time.ParseInLocation("2006-01-02", ev.Start.Date, from.Location())
				allDay = true
				startDate = ev.Start.Date
			}
			results = append(results, eventWithID{
				ID:         ev.Id,
				CalendarID: cal.Id,
				Summary:    summary,
				Start:      start,
				AllDay:     allDay,
				StartDate:  startDate,
			})
		}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Start.Before(results[j].Start)
	})
	return results, nil
}

func formatEventList(events []eventWithID) string {
	var sb strings.Builder
	for i, ev := range events {
		if ev.AllDay {
			sb.WriteString(fmt.Sprintf("  %d. %s (%s, tutto il giorno)\n", i+1, ev.Summary, ev.StartDate))
		} else {
			sb.WriteString(fmt.Sprintf("  %d. %s (%s)\n", i+1, ev.Summary, ev.Start.Format("02/01 15:04")))
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}

// applyCalUpdate applica i campi new_* di params all'evento già caricato da Google Calendar.
func applyCalUpdate(event *gcal.Event, params *calendarParams) error {
	if params.NewTitle != "" {
		event.Summary = params.NewTitle
	}
	if params.NewDate == "" && params.NewTime == "" && params.NewDurationMin == 0 {
		return nil
	}
	if event.Start.DateTime == "" {
		return fmt.Errorf("modifica orario non supportata per eventi tutto-il-giorno")
	}

	currentStart, err := time.Parse(time.RFC3339, event.Start.DateTime)
	if err != nil {
		return fmt.Errorf("parsing orario corrente: %w", err)
	}
	currentEnd, err := time.Parse(time.RFC3339, event.End.DateTime)
	if err != nil {
		return fmt.Errorf("parsing orario fine corrente: %w", err)
	}

	duration := currentEnd.Sub(currentStart)
	if params.NewDurationMin > 0 {
		duration = time.Duration(params.NewDurationMin) * time.Minute
	}

	loc := currentStart.Location()
	dateStr := currentStart.Format("2006-01-02")
	if params.NewDate != "" {
		dateStr = params.NewDate
	}
	timeStr := currentStart.Format("15:04")
	if params.NewTime != "" {
		timeStr = params.NewTime
	}

	newStart, err := time.ParseInLocation("2006-01-02 15:04", dateStr+" "+timeStr, loc)
	if err != nil {
		return fmt.Errorf("nuova data/ora non valida (%s %s): %w", dateStr, timeStr, err)
	}
	newEnd := newStart.Add(duration)
	event.Start = &gcal.EventDateTime{DateTime: newStart.Format(time.RFC3339), TimeZone: event.Start.TimeZone}
	event.End = &gcal.EventDateTime{DateTime: newEnd.Format(time.RFC3339), TimeZone: event.End.TimeZone}
	return nil
}

