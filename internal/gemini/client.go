package gemini

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/example/frigate-notifier/internal/analysis"
	"github.com/example/frigate-notifier/internal/config"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

type Result struct {
	HasPerson   bool   `json:"has_person"`
	Description string `json:"description"`
}
type Analyser interface {
	Analyse(context.Context, []byte, string) (Result, error)
}
type Client struct {
	c    config.Gemini
	http *http.Client
}

func New(c config.Gemini) *Client { return &Client{c, &http.Client{Timeout: c.Timeout}} }

// Parse validates the legacy has_person response.
func Parse(s string) (Result, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &raw) != nil {
		return Result{}, fmt.Errorf("analysis is not strict JSON")
	}
	if len(raw) != 2 {
		return Result{}, fmt.Errorf("analysis must contain exactly the required fields")
	}
	var r Result
	v, ok := raw["has_person"]
	if !ok || (string(v) != "true" && string(v) != "false") || json.Unmarshal(v, &r.HasPerson) != nil {
		return r, fmt.Errorf("missing boolean has_person")
	}
	v, ok = raw["description"]
	if !ok || json.Unmarshal(v, &r.Description) != nil || strings.TrimSpace(r.Description) == "" {
		return r, fmt.Errorf("missing description")
	}
	if utf8.RuneCountInString(r.Description) > 4096 {
		return r, fmt.Errorf("description too long")
	}
	return r, nil
}

func personSchema() map[string]any {
	return map[string]any{"type": "OBJECT", "properties": map[string]any{"has_person": map[string]string{"type": "BOOLEAN"}, "description": map[string]string{"type": "STRING"}}, "required": []string{"has_person", "description"}}
}

func matchSchema() map[string]any {
	return map[string]any{"type": "OBJECT", "properties": map[string]any{"match": map[string]string{"type": "BOOLEAN"}, "description": map[string]string{"type": "STRING"}}, "required": []string{"match", "description"}}
}

func (c *Client) Analyse(ctx context.Context, image []byte, mime string) (Result, error) {
	text, err := c.generate(ctx, c.c.Prompt, personSchema(), image, mime)
	if err != nil {
		return Result{}, err
	}
	return Parse(text)
}

// Evaluate implements analysis.Provider for gemini gates.
func (c *Client) Evaluate(ctx context.Context, requests []analysis.Request) []analysis.Result {
	results := make([]analysis.Result, len(requests))
	for i, req := range requests {
		results[i] = c.evaluateOne(ctx, req)
	}
	return results
}

func (c *Client) evaluateOne(ctx context.Context, req analysis.Request) analysis.Result {
	res := analysis.Result{GateName: req.Gate.Name, Message: req.Gate.Message}
	prompt, schema := req.Gate.Prompt, matchSchema()
	if req.Gate.ResultFormat == "has_person" {
		prompt, schema = c.c.Prompt, personSchema()
	} else if contextText := analysis.ReviewText(req.Review); contextText != "" {
		prompt += "\n\nContext:\n" + contextText
	}
	text, err := c.generate(ctx, prompt, schema, req.Image, req.MIME)
	if err != nil {
		res.Err = err
		return res
	}
	if req.Gate.ResultFormat == "has_person" {
		legacy, err := Parse(text)
		res.Match, res.Description, res.Err = legacy.HasPerson, legacy.Description, err
		return res
	}
	decision, err := analysis.ParseDecision(text)
	res.Match, res.Description, res.Err = decision.Match, decision.Description, err
	return res
}

func (c *Client) generate(ctx context.Context, prompt string, schema map[string]any, image []byte, mime string) (string, error) {
	body := map[string]any{"contents": []any{map[string]any{"parts": []any{map[string]any{"text": prompt}, map[string]any{"inline_data": map[string]string{"mime_type": mime, "data": base64.StdEncoding.EncodeToString(image)}}}}}, "generationConfig": map[string]any{"responseMimeType": "application/json", "responseSchema": schema}}
	b, _ := json.Marshal(body)
	u := "https://generativelanguage.googleapis.com/v1beta/models/" + c.c.Model + ":generateContent?key=" + c.c.APIKey
	r, e := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(b))
	if e != nil {
		return "", fmt.Errorf("gemini request creation failed")
	}
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.http.Do(r)
	if e != nil {
		return "", fmt.Errorf("gemini request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var apiError struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&apiError)
		message := strings.Join(strings.Fields(apiError.Error.Message), " ")
		if len([]rune(message)) > 512 {
			message = string([]rune(message)[:509]) + "..."
		}
		if message != "" {
			return "", fmt.Errorf("gemini returned HTTP %d: %s", resp.StatusCode, message)
		}
		return "", fmt.Errorf("gemini returned HTTP %d", resp.StatusCode)
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); e != nil || len(out.Candidates) != 1 || len(out.Candidates[0].Content.Parts) != 1 || out.Candidates[0].Content.Parts[0].Text == "" {
		return "", fmt.Errorf("invalid gemini response")
	}
	return out.Candidates[0].Content.Parts[0].Text, nil
}
