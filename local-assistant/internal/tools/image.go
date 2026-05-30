package tools

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.design/x/clipboard"
)

// ErrNoImageInClipboard è ritornato da ReadImageFromClipboard quando la
// clipboard non contiene un'immagine.
var ErrNoImageInClipboard = errors.New("clipboard non contiene un'immagine")

// clipboardInit è una sync.Once perché clipboard.Init() può andare chiamata
// una sola volta per processo (apre la connessione al display server).
var clipboardInit sync.Once
var clipboardInitErr error

func ensureClipboardInit() error {
	clipboardInit.Do(func() {
		clipboardInitErr = clipboard.Init()
	})
	return clipboardInitErr
}

// ReadImageFromPath legge un'immagine dal disco e la ritorna come base64.
func ReadImageFromPath(path string) (string, error) {
	path = ExpandTilde(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read image %s: %w", path, err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// ReadImageFromClipboard legge l'immagine corrente in clipboard come PNG
// e la ritorna come base64. Ritorna ErrNoImageInClipboard se la clipboard
// non contiene un'immagine.
func ReadImageFromClipboard() (string, error) {
	if err := ensureClipboardInit(); err != nil {
		return "", fmt.Errorf("clipboard init: %w", err)
	}
	data := clipboard.Read(clipboard.FmtImage)
	if data == nil {
		return "", ErrNoImageInClipboard
	}
	return base64.StdEncoding.EncodeToString(data), nil
}
