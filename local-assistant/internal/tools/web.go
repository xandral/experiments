package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// maxWebChars è il limite di troncatura del testo estratto da una pagina.
// Conservativo per non saturare il context del modello (~1000 token).
const maxWebChars = 4000

var webClient = &http.Client{Timeout: 30 * time.Second}

// FetchWeb scarica un URL, ne estrae il testo dal HTML, e lo tronca a maxWebChars.
// Solo HTML statico: niente JS rendering.
// Il ctx permette cancellation: se cancellato, l'HTTP request viene chiusa.
func FetchWeb(ctx context.Context, url string) (string, error) {
	client := webClient

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", "local-assistant/0.1")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("get: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read body: %w", err)
	}

	text := extractText(string(body))

	if len(text) > maxWebChars {
		text = text[:maxWebChars] + "\n\n[...troncato...]"
	}
	return text, nil
}

// extractText cammina nel tokenizer HTML, salta script/style/noscript/svg, e
// raccoglie i text node con newline sui block element.
func extractText(htmlStr string) string {
	z := html.NewTokenizer(strings.NewReader(htmlStr))
	var sb strings.Builder
	skipDepth := 0

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return cleanWhitespace(sb.String())

		case html.StartTagToken:
			name, _ := z.TagName()
			n := string(name)
			if isSkipTag(n) {
				skipDepth++
			}
			if isBlockTag(n) {
				sb.WriteString("\n")
			}

		case html.EndTagToken:
			name, _ := z.TagName()
			n := string(name)
			if isSkipTag(n) && skipDepth > 0 {
				skipDepth--
			}
			if isBlockTag(n) {
				sb.WriteString("\n")
			}

		case html.SelfClosingTagToken:
			name, _ := z.TagName()
			if isBlockTag(string(name)) {
				sb.WriteString("\n")
			}

		case html.TextToken:
			if skipDepth == 0 {
				t := strings.TrimSpace(string(z.Text()))
				if t != "" {
					sb.WriteString(t)
					sb.WriteString(" ")
				}
			}
		}
	}
}

func isSkipTag(name string) bool {
	switch name {
	case "script", "style", "noscript", "svg":
		return true
	}
	return false
}

func isBlockTag(name string) bool {
	switch name {
	case "p", "div", "br", "li", "h1", "h2", "h3", "h4", "h5", "h6", "tr", "section", "article", "header", "footer", "nav":
		return true
	}
	return false
}

func cleanWhitespace(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	prevEmpty := false
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			if !prevEmpty {
				out = append(out, "")
			}
			prevEmpty = true
		} else {
			out = append(out, line)
			prevEmpty = false
		}
	}
	return strings.Join(out, "\n")
}
