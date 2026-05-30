package tools

import "context"

// ToolResult è il risultato uniforme che ogni Tool produce.
// Text: context testuale (per Message.Content / system prompt).
// Images: base64 (per Message.Images, solo per modelli vision).
type ToolResult struct {
	Text   string
	Images []string
}

type Tool struct {
	Name            string
	Description     string
	Triggers        []string // slash command espliciti, es. ["/web"]
	Keywords        []string // parole chiave per routing automatico Go-side
	PassFullMessage bool     // se true, il coordinator passa il messaggio utente originale
	Direct          bool     // se true, il risultato viene emesso direttamente senza passare dal chat model
	Run             func(ctx context.Context, arg string) (ToolResult, error)
}

var defaultTools = []Tool{
	{
		Name:        "web",
		Description: "fetches and summarizes a web page",
		Triggers:    []string{"/web"},
		Run: func(ctx context.Context, arg string) (ToolResult, error) {
			text, err := FetchWeb(ctx, arg)
			return ToolResult{Text: text}, err
		},
	},
	{
		Name:        "read",
		Description: "reads a text file from disk",
		Triggers:    []string{"/read"},
		Run: func(ctx context.Context, arg string) (ToolResult, error) {
			text, err := ReadFile(ctx, arg)
			return ToolResult{Text: text}, err
		},
	},
}

func GetDefaultTools() []Tool {
	return defaultTools
}
