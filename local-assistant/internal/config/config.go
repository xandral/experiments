// Package config legge la config persistente dell'utente da
// ~/.local-assistant/config.json (path default).
//
// I valori vengono usati come default per i flag CLI; i flag CLI hanno
// sempre precedenza. Se il file non esiste, ritorniamo i valori "factory".
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Config contiene i valori configurabili dall'utente.
// I tag JSON usano snake_case per coerenza con altri file di config.
type Config struct {
	Model       string `json:"model"`
	VisionModel string `json:"vision_model"`
}

// Defaults ritorna la config "factory" usata quando manca il file.
func Defaults() Config {
	return Config{
		Model:       "llama3",
		VisionModel: "qwen2.5vl:7b",
	}
}

// DefaultPath è la posizione standard del file di config.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local-assistant", "config.json"), nil
}

// Load legge la config dal path indicato. Se path è vuoto usa DefaultPath().
// Se il file non esiste ritorna Defaults() senza errore (caso "prima esecuzione").
func Load(path string) (Config, error) {
	if path == "" {
		p, err := DefaultPath()
		if err != nil {
			return Defaults(), fmt.Errorf("home dir: %w", err)
		}
		path = p
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Defaults(), nil
		}
		return Defaults(), fmt.Errorf("read %s: %w", path, err)
	}

	cfg := Defaults() // partiamo dai default, sovrascrivendo solo i campi presenti
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Defaults(), fmt.Errorf("parse %s: %w", path, err)
	}

	// fallback per campi vuoti nel file (es. utente ha messo solo "model")
	if cfg.Model == "" {
		cfg.Model = Defaults().Model
	}
	if cfg.VisionModel == "" {
		cfg.VisionModel = Defaults().VisionModel
	}
	return cfg, nil
}
