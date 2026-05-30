package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// LoadDotEnv legge ~/.local-assistant/.env e setta le variabili d'ambiente
// non ancora definite. Formato: KEY=value (righe vuote e # ignorati).
func LoadDotEnv() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	path := filepath.Join(home, ".local-assistant", ".env")
	f, err := os.Open(path)
	if err != nil {
		return // file non presente, niente da fare
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		// non sovrascrivere variabili già settate nell'ambiente
		if os.Getenv(key) == "" {
			os.Setenv(key, value)
		}
	}
}
