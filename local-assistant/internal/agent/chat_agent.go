package agent

import (
	"context"
	"errors"

	"github.com/xandral/experiments/local-assistant/internal/ollama"
)

type ChatAgent struct {
	client       StreamClient
	model        string
	systemPrompt string
}

func NewChatAgent(client StreamClient, model, systemPrompt string) *ChatAgent {
	return &ChatAgent{
		client:       client,
		model:        model,
		systemPrompt: systemPrompt,
	}
}

func (a *ChatAgent) Handle(ctx context.Context, req Request) <-chan Event {
	out := make(chan Event)
	go func() {
		defer close(out)
		if a.systemPrompt != "" {
			req.History = append([]ollama.Message{
				{Role: "system", Content: a.systemPrompt},
			}, req.History...)
		}
		req.History = append(req.History, ollama.Message{Role: "user", Content: req.Text})

		model := a.model
		if req.Model != "" {
			model = req.Model
		}

		err := a.client.ChatStream(ctx, model, req.History, func(chunk string) {
			select {
			case out <- ChunkEvent{"chat", chunk}:
			case <-ctx.Done():
			}
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			select {
			case out <- ErrorEvent{"chat", err}:
			case <-ctx.Done():
			}
		}
	}()
	return out
}
