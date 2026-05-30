package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

// errInterrupt è ritornato da rawInput.Readline quando l'utente preme Ctrl+C.
var errInterrupt = errors.New("interrupted")

// rawInput legge input da stdin in raw mode con supporto bracketed paste e
// history navigabile con frecce su/giù.
type rawInput struct {
	fd       int
	oldState *term.State
	in       *bufio.Reader
	prompt   string
	rawOK    bool

	history []string // tutte le righe submitted
}

func newRawInput(prompt string) (*rawInput, error) {
	fd := int(os.Stdin.Fd())
	r := &rawInput{
		fd:     fd,
		in:     bufio.NewReader(os.Stdin),
		prompt: prompt,
	}

	if !term.IsTerminal(fd) {
		return r, nil
	}

	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, fmt.Errorf("raw mode: %w", err)
	}
	r.oldState = state
	r.rawOK = true
	fmt.Print("\x1b[?2004h")
	return r, nil
}

func (r *rawInput) Close() {
	if r.rawOK {
		fmt.Print("\x1b[?2004l")
		_ = term.Restore(r.fd, r.oldState)
	}
}

func (r *rawInput) SetPrompt(p string) {
	r.prompt = p
}

// redrawLine cancella la riga corrente e ridisegna prompt + buffer.
func (r *rawInput) redrawLine(buf []byte) {
	fmt.Print("\r\x1b[K")
	fmt.Print(r.prompt)
	fmt.Print(string(buf))
}

func (r *rawInput) Readline() (string, error) {
	if !r.rawOK {
		fmt.Print(r.prompt)
		line, err := r.in.ReadString('\n')
		if err != nil {
			return line, err
		}
		return trimRight(line), nil
	}

	fmt.Print(r.prompt)
	var buf []byte
	inPaste := false
	histIdx := len(r.history) // indice nell'history: len() = "stiamo sotto"

	for {
		b, err := r.in.ReadByte()
		if err != nil {
			return string(buf), err
		}

		// ESC: bracketed paste, frecce, altre sequenze
		if b == 0x1b {
			next, err := r.in.Peek(5)
			if err == nil && len(next) >= 5 {
				if string(next) == "[200~" {
					_, _ = r.in.Discard(5)
					inPaste = true
					continue
				}
				if string(next) == "[201~" {
					_, _ = r.in.Discard(5)
					inPaste = false
					continue
				}
			}
			// Frecce: ESC [ A (up), ESC [ B (down), ESC [ C (right), ESC [ D (left)
			arrow, err := r.in.Peek(2)
			if err == nil && len(arrow) >= 2 && arrow[0] == '[' {
				switch arrow[1] {
				case 'A': // freccia su → history precedente
					_, _ = r.in.Discard(2)
					if inPaste {
						continue
					}
					if histIdx > 0 {
						histIdx--
						buf = []byte(r.history[histIdx])
						r.redrawLine(buf)
					}
					continue
				case 'B': // freccia giù → history successiva
					_, _ = r.in.Discard(2)
					if inPaste {
						continue
					}
					if histIdx < len(r.history)-1 {
						histIdx++
						buf = []byte(r.history[histIdx])
						r.redrawLine(buf)
					} else if histIdx == len(r.history)-1 {
						histIdx = len(r.history)
						buf = nil
						r.redrawLine(buf)
					}
					continue
				case 'C', 'D': // destra/sinistra: ignoriamo per ora
					_, _ = r.in.Discard(2)
					continue
				}
			}
			continue
		}

		if inPaste {
			buf = append(buf, b)
			if b == '\r' || b == '\n' {
				fmt.Print("\r\n")
			} else {
				_, _ = os.Stdout.Write([]byte{b})
			}
			continue
		}

		switch b {
		case '\r', '\n':
			fmt.Print("\r\n")
			line := string(buf)
			if line != "" {
				r.history = append(r.history, line)
			}
			return line, nil

		case 0x03:
			fmt.Print("\r\n")
			return "", errInterrupt

		case 0x04:
			if len(buf) == 0 {
				fmt.Print("\r\n")
				return "", io.EOF
			}

		case 0x7f, 0x08:
			if len(buf) > 0 {
				buf = buf[:len(buf)-1]
				fmt.Print("\b \b")
			}

		default:
			if b >= 0x20 || b >= 0x80 {
				buf = append(buf, b)
				_, _ = os.Stdout.Write([]byte{b})
			}
		}
	}
}

func trimRight(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
