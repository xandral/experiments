package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/xandral/experiments/local-assistant/internal/agent"
)

func handleAsk(ctx context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	systemPrompt := fs.String("system", "", "system prompt")
	model := fs.String("model", app.ChatModel, "model name")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: assistant ask [options] <question>")
	}
	question := fs.Arg(0)

	coordinator := app.newCoordinator(*model, *model, *systemPrompt)
	req := agent.Request{Text: question}

	for ev := range coordinator.Run(ctx, req) {
		switch e := ev.(type) {
		case agent.ChunkEvent:
			fmt.Print(e.Text)
		case agent.ErrorEvent:
			fmt.Fprintf(os.Stderr, "[err %s: %v]\n", e.AgentName, e.Err)
		}
	}
	fmt.Println()
	return nil
}
