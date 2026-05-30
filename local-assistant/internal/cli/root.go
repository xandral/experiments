package cli

import (
	"context"
	"errors"
	"fmt"
)

func Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: assistant <command> [args]")
	}
	cmd := args[0]
	rest := args[1:]

	app, err := initApp(ctx)
	if err != nil {
		return err
	}

	switch cmd {
	case "ask":
		return handleAsk(ctx, app, rest)
	case "chat":
		return handleChat(ctx, app, rest)
	default:
		return fmt.Errorf("unknown command: %s", cmd)
	}
}
