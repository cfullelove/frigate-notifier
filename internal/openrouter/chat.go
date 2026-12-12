package openrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/example/frigate-notifier/internal/analysis"
	"github.com/example/frigate-notifier/internal/config"
)

// Chat calls OpenRouter's OpenAI-compatible chat completions endpoint so any
// vision-capable model can act as a gate.
type Chat struct {
	c    config.OpenRouter
	http *http.Client
}

func NewChat(c config.OpenRouter) *Chat {
	return &Chat{c: c, http: &http.Client{Timeout: c.Timeout}}
}

func (ch *Chat) Evaluate(ctx context.Context, requests []analysis.Request) []analysis.Result {
	results := make([]analysis.Result, len(requests))
	for i, req := range requests {
		results[i] = ch.evaluateOne(ctx, req)
	}
	return results
}

func (ch *Chat) evaluateOne(ctx context.Context, req analysis.Request) analysis.Result {
	res := analysis.Result{GateName: req.Gate.Name, Message: req.Gate.Message}
	text := strings.TrimSpace(req.Gate.Prompt)
	if contextText := analysis.ReviewText(req.Review); contextText != "" {
		text += "\n\nContext:\n" + contextText
	}
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"match": map[string]string{"type": "boolean"}, "description": map[string]string{"type": "string"}},
		"required":             []string{"match", "description"},
		"additionalProperties": false,
	}
	body, _ := json.Marshal(map[string]any{
		"model": req.Gate.Model,
		"messages": []any{map[string]any{"role": "user", "content": []any{
			map[string]string{"type": "text", "text": text},
			map[string]any{"type": "image_url", "image_url": map[string]string{"url": dataURL(req.MIME, req.Image)}},
		}}},
		"temperature": 0,
		"response_format": map[string]any{"type": "json_schema", "json_schema": map[string]any{
			"name": "gate_result", "strict": true, "schema": schema,
		}},
	})
	httpReq, e := http.NewRequestWithContext(ctx, "POST", ch.c.BaseURL+"/v1/chat/completions", bytes.NewReader(body))
	if e != nil {
		res.Err = fmt.Errorf("openrouter request creation failed")
		return res
	}
	httpReq.Header.Set("Authorization", "Bearer "+ch.c.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, e := ch.http.Do(httpReq)
	if e != nil {
		res.Err = fmt.Errorf("openrouter request failed")
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		res.Err = responseError(resp, "openrouter chat")
		return res
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); e != nil || len(out.Choices) != 1 || out.Choices[0].Message.Content == "" {
		res.Err = fmt.Errorf("invalid openrouter chat response")
		return res
	}
	decision, err := analysis.ParseDecision(out.Choices[0].Message.Content)
	res.Match, res.Description, res.Err = decision.Match, decision.Description, err
	return res
}
