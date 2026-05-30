package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewClient(url string) *Client {
	if url == "" {
		url = "http://localhost:11434"
	}
	return &Client{
		BaseURL: url,
		HTTP:    &http.Client{Timeout: 5 * time.Minute},
	}
}

type GenerateRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	System string `json:"system,omitempty"`
	Stream bool   `json:"stream"`
}

type GenerateResponse struct {
	Response string `json:"response"`
	Done     bool   `json:"done"`
}

type Message struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type ChatRequest struct {
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Stream   bool      `json:"stream"`
}

type ChatResponse struct {
	Message Message `json:"message"`
	Done    bool    `json:"done"`
}

// Ping verifica che Ollama sia raggiungibile. Usare con un context con timeout breve.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.BaseURL+"/api/tags", nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) ChatStream(ctx context.Context, model string, messages []Message, onChunk func(string)) error {
	req := ChatRequest{
		Model:    model,
		Messages: messages,
		Stream:   true,
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", c.BaseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpResp, err := c.HTTP.Do(httpReq)
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(httpResp.Body)
		return fmt.Errorf("unexpected status: %d, body: %s", httpResp.StatusCode, string(respBody))
	}

	dec := json.NewDecoder(httpResp.Body)
	for {
		var result ChatResponse
		if err := dec.Decode(&result); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("decode response: %w", err)
		}

		if result.Message.Content != "" {
			onChunk(result.Message.Content)
		}

		if result.Done {
			break
		}
	}
	return nil
}

// ChatOnce raccoglie l'intera risposta in una stringa (senza streaming).
// Implementa l'interfaccia agent.RouterClient.
func (c *Client) ChatOnce(ctx context.Context, model string, prompt string) (string, error) {
	var sb strings.Builder
	err := c.ChatStream(ctx, model, []Message{{Role: "user", Content: prompt}}, func(chunk string) {
		sb.WriteString(chunk)
	})
	return sb.String(), err
}
