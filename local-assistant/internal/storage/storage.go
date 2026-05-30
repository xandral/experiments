package storage

import (
	"errors"
	"time"

	"github.com/xandral/experiments/local-assistant/internal/ollama"
)

var ErrNotFound = errors.New("session not found")

type Session struct {
	Name      string           `json:"name"`
	Model     string           `json:"model"`
	System    string           `json:"system,omitempty"`
	History   []ollama.Message `json:"history"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

type Storage interface {
	Save(name string, session *Session) error
	Load(name string) (*Session, error)

	List() ([]string, error)
}
