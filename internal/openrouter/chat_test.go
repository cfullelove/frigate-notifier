package openrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/frigate-notifier/internal/analysis"
	"github.com/example/frigate-notifier/internal/config"
)

func TestChatRequestShapeAndParsing(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"match\":true,\"description\":\"kids by the tub\"}"}}]}`)
	}))
	defer srv.Close()
	ch := NewChat(config.OpenRouter{APIKey: "secret", BaseURL: srv.URL, Timeout: time.Second})
	results := ch.Evaluate(context.Background(), []analysis.Request{{
		Gate:   config.Gate{Name: "Kids", Model: "anthropic/claude-sonnet-4", Prompt: "Are children near the hot tub without an adult?"},
		Image:  []byte("img"),
		MIME:   "image/jpeg",
		Review: analysis.ReviewContext{Camera: "back_yard"},
	}})
	if len(results) != 1 || results[0].Err != nil || !results[0].Match || results[0].Description != "kids by the tub" {
		t.Fatalf("unexpected results: %+v", results)
	}
	if body["model"] != "anthropic/claude-sonnet-4" {
		t.Fatalf("model = %v", body["model"])
	}
	format := body["response_format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Fatalf("response_format = %#v", format)
	}
	messages := body["messages"].([]any)
	content := messages[0].(map[string]any)["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "Are children near the hot tub") || !strings.Contains(text, "Camera: back_yard") {
		t.Fatalf("text content = %q", text)
	}
	url := content[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(url, "data:image/jpeg;base64,") {
		t.Fatalf("image url = %q", url)
	}
}

func TestChatRejectsInvalidDecision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"not json"}}]}`)
	}))
	defer srv.Close()
	ch := NewChat(config.OpenRouter{APIKey: "secret", BaseURL: srv.URL, Timeout: time.Second})
	results := ch.Evaluate(context.Background(), []analysis.Request{{Gate: config.Gate{Name: "a", Model: "m", Prompt: "p"}}})
	if results[0].Err == nil {
		t.Fatalf("expected an error: %+v", results[0])
	}
}
