package analysis

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Decision is the strict JSON answer expected from text-output vision models.
type Decision struct {
	Match       bool   `json:"match"`
	Description string `json:"description"`
}

// ParseDecision validates a strict JSON decision object. Markdown fences and
// extra fields are rejected.
func ParseDecision(s string) (Decision, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &raw) != nil {
		return Decision{}, fmt.Errorf("analysis is not strict JSON")
	}
	if len(raw) != 2 {
		return Decision{}, fmt.Errorf("analysis must contain exactly the required fields")
	}
	var d Decision
	v, ok := raw["match"]
	if !ok || (string(v) != "true" && string(v) != "false") || json.Unmarshal(v, &d.Match) != nil {
		return d, fmt.Errorf("missing boolean match")
	}
	v, ok = raw["description"]
	if !ok || json.Unmarshal(v, &d.Description) != nil || strings.TrimSpace(d.Description) == "" {
		return d, fmt.Errorf("missing description")
	}
	if utf8.RuneCountInString(d.Description) > 4096 {
		return d, fmt.Errorf("description too long")
	}
	return d, nil
}
