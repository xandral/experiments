package tools

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xandral/experiments/local-assistant/internal/ollama"
)

// visionClient è l'interfaccia minima richiesta dai tool di estrazione.
// Soddisfatta da *ollama.Client e *openai.Client — nessun import cycle.
type visionClient interface {
	ChatStream(ctx context.Context, model string, messages []ollama.Message, onChunk func(string)) error
}

// maxPDFPages limita il numero di pagine processate via vision per non
// esplodere il costo (1 LLM call per pagina).
const maxPDFPages = 10

// ExtractFromFile è l'entry point: dato un path (o vuoto per clipboard),
// rileva il formato e dispatcha alla strategia giusta:
//   - PDF text-based → pdftotext + LLM testuale.
//   - PDF scansione  → pdftoppm + LLM vision per ogni pagina.
//   - PNG/JPEG       → LLM vision diretto.
//   - Clipboard      → LLM vision (PNG).
func ExtractFromFile(ctx context.Context, client visionClient, textModel, visionModel string, filePath, userPrompt string) (string, error) {
	if filePath == "" {
		return extractFromClipboard(ctx, client, visionModel, userPrompt)
	}

	filePath = ExpandTilde(filePath)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", filePath, err)
	}

	switch detectFormat(data) {
	case "pdf":
		return extractFromPDF(ctx, client, textModel, visionModel, filePath, userPrompt)
	case "png", "jpeg":
		return extractFromImageBytes(ctx, client, visionModel, data, userPrompt)
	default:
		return "", fmt.Errorf("formato non supportato (deve essere PDF, PNG o JPEG)")
	}
}

// detectFormat ispeziona i primi byte (magic numbers) per riconoscere il formato.
func detectFormat(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("%PDF")):
		return "pdf"
	case bytes.HasPrefix(data, []byte("\x89PNG")):
		return "png"
	case bytes.HasPrefix(data, []byte("\xff\xd8")):
		return "jpeg"
	default:
		return "unknown"
	}
}

// extractFromClipboard legge l'immagine dalla clipboard di sistema e la passa
// al modello vision.
func extractFromClipboard(ctx context.Context, client visionClient, visionModel, userPrompt string) (string, error) {
	b64, err := ReadImageFromClipboard()
	if err != nil {
		return "", err
	}
	return callVisionWithB64(ctx, client, visionModel, b64, userPrompt)
}

// extractFromImageBytes prende byte raw di immagine, li encoda e chiama vision.
func extractFromImageBytes(ctx context.Context, client visionClient, visionModel string, imgBytes []byte, userPrompt string) (string, error) {
	b64 := base64.StdEncoding.EncodeToString(imgBytes)
	return callVisionWithB64(ctx, client, visionModel, b64, userPrompt)
}

// callVisionWithB64 invia un'immagine base64 al modello vision con un prompt
// OCR mirato e restituisce la risposta secca.
func callVisionWithB64(ctx context.Context, client visionClient, visionModel, b64, userPrompt string) (string, error) {
	extractPrompt := fmt.Sprintf(
		"OCR mirato. In questa immagine trova: %q. "+
			"Restituisci SOLO il valore richiesto, in formato pulito, niente preamboli. "+
			"Se non trovi nulla rispondi solo: non trovato.",
		userPrompt,
	)

	var sb strings.Builder
	err := client.ChatStream(ctx, visionModel, []ollama.Message{
		{Role: "user", Content: extractPrompt, Images: []string{b64}},
	}, func(chunk string) { sb.WriteString(chunk) })
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(sb.String()), nil
}

// extractFromPDF gestisce PDF con strategia text-first / vision-fallback:
//
//  1. pdftotext → estrae testo (se PDF è text-based).
//  2. Se testo presente: LLM testuale cerca il valore.
//  3. Se non trovato (o PDF scansione, testo vuoto): pdftoppm renderizza
//     ogni pagina come PNG, loop vision, stop alla prima pagina con match.
//
// Limite: maxPDFPages per la fase vision (evita esplosione costi).
func extractFromPDF(ctx context.Context, client visionClient, textModel, visionModel string, pdfPath, userPrompt string) (string, error) {
	// Step 1: pdftotext
	textOutput, _ := exec.CommandContext(ctx, "pdftotext", pdfPath, "-").Output()
	fullText := strings.TrimSpace(string(textOutput))

	if fullText != "" {
		result, err := extractFromText(ctx, client, textModel, fullText, userPrompt)
		if err == nil && result != "" && !strings.EqualFold(result, "non trovato") {
			return result, nil
		}
	}

	// Step 2: fallback vision multipage
	pages, err := renderAllPages(pdfPath)
	if err != nil {
		if fullText != "" {
			// avevamo testo ma non match, niente vision possibile
			return "non trovato", nil
		}
		return "", err
	}
	defer cleanupPages(pages)

	for i, pngPath := range pages {
		if i >= maxPDFPages {
			break
		}
		pngData, err := os.ReadFile(pngPath)
		if err != nil {
			continue
		}
		result, err := extractFromImageBytes(ctx, client, visionModel, pngData, userPrompt)
		if err != nil {
			continue
		}
		if result != "" && !strings.EqualFold(result, "non trovato") {
			return result, nil
		}
	}

	return "non trovato", nil
}

// extractFromText chiama il modello testuale chiedendogli di cercare il valore
// dentro un blocco di testo (estratto da PDF via pdftotext).
func extractFromText(ctx context.Context, client visionClient, textModel, fullText, userPrompt string) (string, error) {
	prompt := fmt.Sprintf(
		"Cerca nel testo che segue: %q. Restituisci SOLO il valore richiesto, niente altro testo. "+
			"Se non trovi rispondi solo: non trovato.\n\nTESTO:\n%s",
		userPrompt, fullText,
	)

	var sb strings.Builder
	err := client.ChatStream(ctx, textModel, []ollama.Message{
		{Role: "user", Content: prompt},
	}, func(chunk string) { sb.WriteString(chunk) })
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(sb.String()), nil
}

// renderAllPages chiama pdftoppm per renderizzare TUTTE le pagine del PDF come
// PNG in una directory temporanea. Ritorna i path ordinati per pagina.
func renderAllPages(pdfPath string) ([]string, error) {
	tmpDir, err := os.MkdirTemp("", "extract-pdf-")
	if err != nil {
		return nil, err
	}
	outPrefix := filepath.Join(tmpDir, "page")

	cmd := exec.Command("pdftoppm", "-png", pdfPath, outPrefix)
	if err := cmd.Run(); err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("pdftoppm: %w", err)
	}

	matches, err := filepath.Glob(outPrefix + "*.png")
	if err != nil || len(matches) == 0 {
		os.RemoveAll(tmpDir)
		return nil, errors.New("nessun PNG generato (pdftoppm)")
	}
	sort.Strings(matches)
	return matches, nil
}

// cleanupPages rimuove la temp dir contenente i PNG.
func cleanupPages(pages []string) {
	if len(pages) > 0 {
		os.RemoveAll(filepath.Dir(pages[0]))
	}
}

// ExtractTool ritorna il Tool /extract configurato con i modelli scelti.
func ExtractTool(client visionClient, textModel, visionModel string) Tool {
	return Tool{
		Name:        "extract",
		Description: "estrae un valore da PDF (multipagina) o immagine (path/clipboard) via OCR/LLM",
		Triggers:    []string{"/extract"},
		Run: func(ctx context.Context, arg string) (ToolResult, error) {
			path, prompt := splitExtractArg(arg)
			text, err := ExtractFromFile(ctx, client, textModel, visionModel, path, prompt)
			if err != nil {
				return ToolResult{}, err
			}
			return ToolResult{Text: text}, nil
		},
	}
}

// splitExtractArg separa "path prompt" oppure "prompt" (clipboard).
// Heuristica: se la prima parola inizia con "/", "~", "./", "../" la
// trattiamo come path. Altrimenti tutto = prompt e usiamo clipboard.
func splitExtractArg(arg string) (path, prompt string) {
	parts := strings.SplitN(arg, " ", 2)
	if len(parts) == 0 {
		return "", ""
	}
	first := parts[0]
	looksPath := strings.HasPrefix(first, "/") ||
		strings.HasPrefix(first, "~") ||
		strings.HasPrefix(first, "./") ||
		strings.HasPrefix(first, "../")
	if looksPath {
		path = ExpandTilde(first)
		if len(parts) > 1 {
			prompt = parts[1]
		}
		return
	}
	return "", arg
}
