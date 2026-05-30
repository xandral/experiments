// Package tools fornisce funzioni pure (input → output) per le azioni di
// ingestione: leggere file, leggere immagini (da path o clipboard), fetchare
// pagine web. Sono usate sia direttamente dai branch slash command in chat.go,
// sia dagli agenti del package agent.
package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ReadFile legge un file dal path e restituisce il testo. Espande "~" alla home.
// Detection automatica del formato:
//   - PDF: estrae testo via pdftotext (richiede poppler-utils installato).
//   - Altro (txt, md, source code, ecc.): legge i byte come stringa.
//
// Per ora niente OCR su scansioni — se il PDF è scannerizzato e pdftotext
// restituisce vuoto, ritorna stringa vuota (l'utente saprà che è scansione
// e userà /extract o /image).
func ReadFile(ctx context.Context, path string) (string, error) {
	path = ExpandTilde(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}

	if bytes.HasPrefix(data, []byte("%PDF")) {
		return pdfToText(ctx, path)
	}
	return string(data), nil
}

// pdfToText estrae il testo da un PDF via `pdftotext` (poppler-utils).
// Ritorna stringa vuota se il PDF è scansione (testo non estraibile).
func pdfToText(ctx context.Context, pdfPath string) (string, error) {
	out, err := exec.CommandContext(ctx, "pdftotext", pdfPath, "-").Output()
	if err != nil {
		return "", fmt.Errorf("pdftotext (poppler-utils installato?): %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ExpandTilde sostituisce "~" iniziale con la home dir dell'utente.
// La shell normalmente lo fa, ma quando il path viene da un REPL nostro
// la shell non è in mezzo.
func ExpandTilde(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return home + path[1:]
	}
	return path // "~user/..." non gestito
}
