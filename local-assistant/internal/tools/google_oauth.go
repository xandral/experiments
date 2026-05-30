package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

func getCalendarService(ctx context.Context) (*gcal.Service, error) {
	credsPath, err := localAssistantPath("google_credentials.json")
	if err != nil {
		return nil, err
	}
	tokenPath, err := localAssistantPath("google_token.json")
	if err != nil {
		return nil, err
	}

	credsData, err := os.ReadFile(credsPath)
	if err != nil {
		return nil, fmt.Errorf(
			"credenziali Google non trovate in %s\n"+
				"Segui la guida setup:\n"+
				"  1. Vai su https://console.cloud.google.com/\n"+
				"  2. Crea progetto → abilita Google Calendar API\n"+
				"  3. Crea credenziali OAuth2 (tipo: Desktop app)\n"+
				"  4. Scarica il JSON e salvalo in %s",
			credsPath, credsPath,
		)
	}

	cfg, err := google.ConfigFromJSON(credsData, gcal.CalendarScope)
	if err != nil {
		return nil, fmt.Errorf("config OAuth2 non valida: %w", err)
	}

	token, err := loadOAuthToken(tokenPath)
	if err != nil {
		token, err = runOAuthFlow(ctx, cfg, tokenPath)
		if err != nil {
			return nil, err
		}
	}

	// Se il token di accesso è scaduto, prova a refresharlo prima di usarlo.
	// Se il refresh fallisce con invalid_grant (token revocato o refresh token scaduto),
	// cancella il token salvato e ri-lancia il flow OAuth interattivo.
	if !token.Valid() {
		refreshed, refreshErr := cfg.TokenSource(ctx, token).Token()
		if refreshErr != nil {
			if strings.Contains(refreshErr.Error(), "invalid_grant") {
				os.Remove(tokenPath)
				fmt.Println("[calendar: token scaduto o revocato — riautenticazione necessaria]")
				token, err = runOAuthFlow(ctx, cfg, tokenPath)
				if err != nil {
					return nil, err
				}
			} else {
				return nil, fmt.Errorf("refresh token Google: %w", refreshErr)
			}
		} else {
			saveOAuthToken(tokenPath, refreshed)
			token = refreshed
		}
	}

	return gcal.NewService(ctx, option.WithHTTPClient(cfg.Client(ctx, token)))
}

func runOAuthFlow(ctx context.Context, cfg *oauth2.Config, tokenPath string) (*oauth2.Token, error) {
	const port = 8085
	cfg.RedirectURL = fmt.Sprintf("http://localhost:%d", port)
	authURL := cfg.AuthCodeURL("state-token", oauth2.AccessTypeOffline)

	codeCh := make(chan string, 1)
	mux := http.NewServeMux()
	srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: mux}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		if code == "" {
			return
		}
		fmt.Fprint(w, "<html><body><h2>Autenticazione completata.</h2><p>Puoi chiudere questa finestra.</p></body></html>")
		codeCh <- code
	})
	go func() { _ = srv.ListenAndServe() }()
	defer srv.Shutdown(context.Background()) //nolint

	fmt.Printf("\n[calendar: prima autenticazione Google — apertura browser...]\n")
	if err := exec.CommandContext(ctx, "open", authURL).Start(); err != nil {
		fmt.Printf("Apri manualmente questo URL:\n%s\n", authURL)
	}

	select {
	case code := <-codeCh:
		token, err := cfg.Exchange(ctx, code)
		if err != nil {
			return nil, fmt.Errorf("exchange OAuth2: %w", err)
		}
		saveOAuthToken(tokenPath, token)
		fmt.Println("[calendar: autenticazione completata, token salvato]")
		return token, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func loadOAuthToken(path string) (*oauth2.Token, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var t oauth2.Token
	return &t, json.NewDecoder(f).Decode(&t)
}

func saveOAuthToken(path string, token *oauth2.Token) {
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	json.NewEncoder(f).Encode(token)
}

func localAssistantPath(filename string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local-assistant", filename), nil
}
