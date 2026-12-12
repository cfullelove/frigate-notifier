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

func threshold(v float64) *float64 { return &v }

func TestDecisionsBatchesQuestionsAndAppliesThreshold(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/alpha/decisions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("missing bearer header")
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"answers":{"q0":{"type":"noul","noul":0.9},"q1":{"type":"noul","noul":0.9}}}`)
	}))
	defer srv.Close()
	c := config.OpenRouter{APIKey: "secret", BaseURL: srv.URL, Timeout: time.Second}
	d := NewDecisions(c)
	gates := []config.Gate{
		{Name: "Lid", Model: "typesafe/jev-1.14", Question: "Is the lid open?", CriteriaTrue: "lid open", CriteriaFalse: "lid closed", Threshold: threshold(0.8), Message: "Lid open."},
		{Name: "Kids", Model: "typesafe/jev-1.14", Question: "Are kids alone?", Threshold: threshold(0.95)},
	}
	reqs := []analysis.Request{
		{Gate: gates[0], Image: []byte("img"), MIME: "image/jpeg", Review: analysis.ReviewContext{Camera: "back_yard", Profile: "Back Yard"}},
		{Gate: gates[1], Image: []byte("img"), MIME: "image/jpeg", Review: analysis.ReviewContext{Camera: "back_yard", Profile: "Back Yard"}},
	}
	results := d.Evaluate(context.Background(), reqs)
	if len(results) != 2 || !results[0].Match || results[1].Match {
		t.Fatalf("unexpected results: %+v", results)
	}
	if results[0].Confidence != 0.9 || results[0].Message != "Lid open." {
		t.Fatalf("unexpected result: %+v", results[0])
	}
	if body["model"] != "typesafe/jev-1.14" {
		t.Fatalf("model = %v", body["model"])
	}
	questions, ok := body["questions"].(map[string]any)
	if !ok || len(questions) != 2 {
		t.Fatalf("questions = %#v", body["questions"])
	}
	q0 := questions["q0"].(map[string]any)
	if q0["type"] != "noul" || q0["instructions"] != "Is the lid open?" {
		t.Fatalf("q0 = %#v", q0)
	}
	criteria := q0["criteria"].(map[string]any)
	if criteria["true"] != "lid open" || criteria["false"] != "lid closed" {
		t.Fatalf("criteria = %#v", criteria)
	}
	state, ok := body["state"].([]any)
	if !ok || len(state) != 2 {
		t.Fatalf("state = %#v", body["state"])
	}
	text, _ := state[0].(string)
	if !strings.Contains(text, "Camera: back_yard") || !strings.Contains(text, "Review profile: Back Yard") {
		t.Fatalf("text state = %q", text)
	}
	image := state[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(image, "data:image/jpeg;base64,") {
		t.Fatalf("image url = %q", image)
	}
}

func TestDecisionsMalformedAnswersOnlyFailThatGate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"answers":{"q0":{"noul":0.7}}}`)
	}))
	defer srv.Close()
	d := NewDecisions(config.OpenRouter{APIKey: "secret", BaseURL: srv.URL, Timeout: time.Second})
	results := d.Evaluate(context.Background(), []analysis.Request{
		{Gate: config.Gate{Name: "a", Model: "m", Question: "q"}},
		{Gate: config.Gate{Name: "b", Model: "m", Question: "q"}},
	})
	if results[0].Err != nil || !results[0].Match {
		t.Fatalf("q0 = %+v", results[0])
	}
	if results[1].Err == nil {
		t.Fatalf("q1 = %+v", results[1])
	}
}

func TestDecisionsHTTPErrorIsSafe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key secret"}}`)
	}))
	defer srv.Close()
	d := NewDecisions(config.OpenRouter{APIKey: "secret", BaseURL: srv.URL, Timeout: time.Second})
	results := d.Evaluate(context.Background(), []analysis.Request{{Gate: config.Gate{Name: "a", Model: "m", Question: "q"}}})
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "HTTP 401") {
		t.Fatalf("unexpected error: %v", results[0].Err)
	}
}

func TestDecisionsTransportErrorIsSafe(t *testing.T) {
	d := NewDecisions(config.OpenRouter{APIKey: "secret", BaseURL: "http://127.0.0.1:1", Timeout: 100 * time.Millisecond})
	results := d.Evaluate(context.Background(), []analysis.Request{{Gate: config.Gate{Name: "a", Model: "m", Question: "q"}}})
	if results[0].Err == nil || strings.Contains(results[0].Err.Error(), "secret") {
		t.Fatalf("unsafe error: %v", results[0].Err)
	}
}
