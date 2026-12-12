package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/example/frigate-notifier/internal/analysis"
	"github.com/example/frigate-notifier/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAnalyseErrorDoesNotExposeAPIKeyOrMedia(t *testing.T) {
	c := New(config.Gemini{APIKey: "api-secret", Model: "model", Prompt: "prompt"})
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("api-secret image-bytes")
	})
	_, err := c.Analyse(context.Background(), []byte("image-bytes"), "image/jpeg")
	if err == nil || strings.Contains(err.Error(), "api-secret") || strings.Contains(err.Error(), "image-bytes") {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestAnalyseHTTPErrorIncludesSafeAPIMessage(t *testing.T) {
	c := New(config.Gemini{APIKey: "api-secret", Model: "model", Prompt: "prompt"})
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"unsupported schema field"}}`)), Header: make(http.Header)}, nil
	})
	_, err := c.Analyse(context.Background(), []byte("image-bytes"), "image/jpeg")
	if err == nil || !strings.Contains(err.Error(), "unsupported schema field") || strings.Contains(err.Error(), "api-secret") || strings.Contains(err.Error(), "image-bytes") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParse(t *testing.T) {
	r, e := Parse(`{"has_person":true,"description":"visitor"}`)
	if e != nil || !r.HasPerson {
		t.Fatal(r, e)
	}
	for _, s := range []string{`{"has_person":true}`, `{"has_person":"true","description":"x"}`, `{"has_person":null,"description":"x"}`, `{"has_person":true,"description":"x","extra":1}`, "```json\n{}\n```"} {
		if _, e := Parse(s); e == nil {
			t.Fatal(s)
		}
	}
}

func TestEvaluateUsesMatchSchema(t *testing.T) {
	var body map[string]any
	c := New(config.Gemini{APIKey: "api-secret", Model: "model", Prompt: "legacy"})
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"{\"match\":true,\"description\":\"lid open\"}"}]}}]}`)), Header: make(http.Header)}, nil
	})
	results := c.Evaluate(context.Background(), []analysis.Request{{
		Gate:  config.Gate{Name: "Lid", Provider: config.ProviderGemini, Prompt: "Is the lid open?", ResultFormat: "match"},
		Image: []byte("image-bytes"), MIME: "image/jpeg",
	}})
	if len(results) != 1 || results[0].Err != nil || !results[0].Match || results[0].Description != "lid open" {
		t.Fatalf("unexpected results: %+v", results)
	}
	schema := body["generationConfig"].(map[string]any)["responseSchema"].(map[string]any)
	properties := schema["properties"].(map[string]any)
	if _, ok := properties["match"]; !ok {
		t.Fatalf("missing match property: %#v", properties)
	}
	if _, ok := properties["has_person"]; ok {
		t.Fatalf("unexpected has_person property: %#v", properties)
	}
}

func TestEvaluateLegacyUsesHasPersonSchema(t *testing.T) {
	var body map[string]any
	c := New(config.Gemini{APIKey: "k", Model: "m", Prompt: "legacy prompt"})
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"{\"has_person\":true,\"description\":\"visitor\"}"}]}}]}`)), Header: make(http.Header)}, nil
	})
	results := c.Evaluate(context.Background(), []analysis.Request{{
		Gate:  config.Gate{Name: "Person", Provider: config.ProviderGemini, Prompt: "legacy prompt", ResultFormat: "has_person"},
		Image: []byte("x"), MIME: "image/jpeg",
	}})
	if len(results) != 1 || results[0].Err != nil || !results[0].Match || results[0].Description != "visitor" {
		t.Fatalf("unexpected results: %+v", results)
	}
	schema := body["generationConfig"].(map[string]any)["responseSchema"].(map[string]any)
	properties := schema["properties"].(map[string]any)
	if _, ok := properties["has_person"]; !ok {
		t.Fatalf("missing has_person property: %#v", properties)
	}
}
