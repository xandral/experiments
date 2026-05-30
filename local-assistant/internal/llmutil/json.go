package llmutil

import (
	"fmt"
	"strings"
)

// ExtractJSON estrae il primo oggetto JSON da una stringa che può contenere
// preamboli e markdown fence. Cerca la prima '{' e l'ultima '}'.
func ExtractJSON(raw string) (string, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end == -1 || end < start {
		return "", fmt.Errorf("no JSON object found")
	}
	return raw[start : end+1], nil
}
