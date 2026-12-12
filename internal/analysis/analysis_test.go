package analysis

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/example/frigate-notifier/internal/config"
)

func gate(name, provider, model string) config.Gate {
	return config.Gate{Name: name, Provider: provider, Model: model}
}

type fakeProvider struct {
	calls   int
	batches [][]Request
	results []Result
}

func (f *fakeProvider) Evaluate(_ context.Context, requests []Request) []Result {
	f.calls++
	f.batches = append(f.batches, requests)
	if f.results != nil {
		return f.results
	}
	out := make([]Result, len(requests))
	for i, r := range requests {
		out[i] = Result{GateName: r.Gate.Name}
	}
	return out
}

func TestApplicableScopes(t *testing.T) {
	g := config.Gate{AlarmStates: []string{"armed_away"}, Profiles: []string{"Back Yard"}, Cameras: []string{"back_yard"}}
	if !applicable(g, ReviewContext{AlarmState: "armed_away", Profile: "Back Yard", Camera: "back_yard"}) {
		t.Fatal("expected gate to apply")
	}
	for _, r := range []ReviewContext{
		{AlarmState: "disarmed", Profile: "Back Yard", Camera: "back_yard"},
		{AlarmState: "armed_away", Profile: "Car Port", Camera: "back_yard"},
		{AlarmState: "armed_away", Profile: "Back Yard", Camera: "car_port"},
	} {
		if applicable(g, r) {
			t.Fatalf("gate unexpectedly applied to %+v", r)
		}
	}
	if !applicable(config.Gate{}, ReviewContext{}) {
		t.Fatal("unscoped gate should apply to everything")
	}
}

func TestEngineGroupsBatchesAndOrdersResults(t *testing.T) {
	c := config.Config{Gates: []config.Gate{
		gate("lid", config.ProviderOpenRouterDecisions, "typesafe/jev-1.14"),
		gate("person", config.ProviderGemini, "gemini-2.5-flash"),
		gate("kids", config.ProviderOpenRouterDecisions, "typesafe/jev-1.14"),
	}}
	g, d, ch := &fakeProvider{}, &fakeProvider{}, &fakeProvider{}
	e := New(c, g, d, ch)
	results := e.Evaluate(context.Background(), ReviewContext{Profile: "Back Yard", Camera: "back_yard"}, []byte("img"), "image/jpeg")
	if g.calls != 1 || d.calls != 1 || ch.calls != 0 {
		t.Fatalf("calls gemini=%d decisions=%d chat=%d", g.calls, d.calls, ch.calls)
	}
	if len(d.batches[0]) != 2 {
		t.Fatalf("decisions batch = %d requests", len(d.batches[0]))
	}
	if len(results) != 3 || results[0].GateName != "lid" || results[1].GateName != "person" || results[2].GateName != "kids" {
		t.Fatalf("unexpected order: %+v", results)
	}
}

func TestEngineFiltersScopedGatesBeforeProviders(t *testing.T) {
	g := gate("person", config.ProviderGemini, "m")
	g.Profiles = []string{"Car Port"}
	c := config.Config{Gates: []config.Gate{g}}
	p := &fakeProvider{}
	e := New(c, p, &fakeProvider{}, &fakeProvider{})
	if e.Applicable(ReviewContext{Profile: "Back Yard"}) != 0 {
		t.Fatal("scoped gate should not apply")
	}
	results := e.Evaluate(context.Background(), ReviewContext{Profile: "Back Yard"}, nil, "")
	if len(results) != 0 || p.calls != 0 {
		t.Fatalf("results=%+v calls=%d", results, p.calls)
	}
}

func TestEnginePreservesPartialFailures(t *testing.T) {
	c := config.Config{Gates: []config.Gate{gate("a", config.ProviderGemini, "m"), gate("b", config.ProviderGemini, "m")}}
	p := &fakeProvider{results: []Result{
		{GateName: "a", Err: errors.New("boom")},
		{GateName: "b", Match: true, Description: "ok"},
	}}
	e := New(c, p, nil, nil)
	results := e.Evaluate(context.Background(), ReviewContext{}, nil, "")
	if results[0].Err == nil || !results[1].Match {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestEngineHandlesMissingProvider(t *testing.T) {
	c := config.Config{Gates: []config.Gate{gate("a", config.ProviderGemini, "m")}}
	results := New(c, nil, nil, nil).Evaluate(context.Background(), ReviewContext{}, nil, "")
	if len(results) != 1 || results[0].Err == nil {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestReviewText(t *testing.T) {
	got := ReviewText(ReviewContext{Profile: "Back Yard", Camera: "back_yard", Objects: []string{"person", "dog"}})
	for _, want := range []string{"Camera: back_yard", "Review profile: Back Yard", "Detected objects: person, dog"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if ReviewText(ReviewContext{}) != "" {
		t.Fatal("empty context should render empty text")
	}
}

func TestParseDecision(t *testing.T) {
	d, err := ParseDecision(`{"match":true,"description":"lid open"}`)
	if err != nil || !d.Match || d.Description != "lid open" {
		t.Fatal(d, err)
	}
	for _, s := range []string{
		`{"match":true}`,
		`{"match":"true","description":"x"}`,
		`{"match":null,"description":"x"}`,
		`{"match":true,"description":"x","extra":1}`,
		`{"match":false,"description":""}`,
		"```json\n{\"match\":true,\"description\":\"x\"}\n```",
	} {
		if _, err := ParseDecision(s); err == nil {
			t.Fatalf("expected error for %s", s)
		}
	}
}
