package analysis

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/example/frigate-notifier/internal/config"
)

// ReviewContext is the review metadata available to gates.
type ReviewContext struct {
	Profile    string
	Camera     string
	Objects    []string
	AlarmState string
}

// Request is one gate evaluation request.
type Request struct {
	Gate   config.Gate
	Image  []byte
	MIME   string
	Review ReviewContext
}

// Result is the outcome of one gate. Err is set when the provider failed to
// produce a usable answer; a failed gate never matches.
type Result struct {
	GateName    string
	Match       bool
	Confidence  float64
	Description string
	Message     string
	Err         error
}

// Provider evaluates a batch of requests that share a provider and model.
type Provider interface {
	Evaluate(context.Context, []Request) []Result
}

// Engine selects applicable gates, groups them by provider/model, and
// evaluates each group concurrently.
type Engine struct {
	cfg       config.Config
	providers map[string]Provider
}

func New(c config.Config, gemini, decisions, chat Provider) *Engine {
	return &Engine{cfg: c, providers: map[string]Provider{
		config.ProviderGemini:              gemini,
		config.ProviderOpenRouterDecisions: decisions,
		config.ProviderOpenRouterChat:      chat,
	}}
}

// Applicable reports how many configured gates apply to the review.
func (e *Engine) Applicable(r ReviewContext) int {
	count := 0
	for _, g := range e.cfg.Gates {
		if applicable(g, r) {
			count++
		}
	}
	return count
}

func applicable(g config.Gate, r ReviewContext) bool {
	return matches(g.AlarmStates, r.AlarmState) && matches(g.Profiles, r.Profile) && matches(g.Cameras, r.Camera)
}

func matches(values []string, v string) bool {
	if len(values) == 0 {
		return true
	}
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

func (e *Engine) Evaluate(ctx context.Context, r ReviewContext, image []byte, mime string) []Result {
	type group struct {
		provider Provider
		requests []Request
	}
	groups := []*group{}
	byKey := map[string]*group{}
	applicableGates := make([]config.Gate, 0, len(e.cfg.Gates))
	for _, g := range e.cfg.Gates {
		if applicable(g, r) {
			applicableGates = append(applicableGates, g)
		}
	}
	for _, g := range applicableGates {
		key := g.Provider + "|" + g.Model
		gr := byKey[key]
		if gr == nil {
			gr = &group{provider: e.providers[g.Provider]}
			byKey[key] = gr
			groups = append(groups, gr)
		}
		gr.requests = append(gr.requests, Request{Gate: g, Image: image, MIME: mime, Review: r})
	}

	outputs := make([][]Result, len(groups))
	var wg sync.WaitGroup
	for i, gr := range groups {
		wg.Add(1)
		go func(i int, gr *group) {
			defer wg.Done()
			if gr.provider == nil {
				results := make([]Result, len(gr.requests))
				for j, req := range gr.requests {
					results[j] = Result{GateName: req.Gate.Name, Err: fmt.Errorf("gate provider unavailable")}
				}
				outputs[i] = results
				return
			}
			outputs[i] = gr.provider.Evaluate(ctx, gr.requests)
		}(i, gr)
	}
	wg.Wait()

	byName := make(map[string]Result, len(applicableGates))
	for i, gr := range groups {
		results := outputs[i]
		if len(results) != len(gr.requests) {
			results = make([]Result, len(gr.requests))
			for j, req := range gr.requests {
				results[j] = Result{GateName: req.Gate.Name, Err: fmt.Errorf("gate provider returned an invalid result count")}
			}
		}
		for j, req := range gr.requests {
			res := results[j]
			if res.GateName == "" {
				res.GateName = req.Gate.Name
			}
			if res.Message == "" {
				res.Message = req.Gate.Message
			}
			byName[req.Gate.Name] = res
		}
	}
	ordered := make([]Result, 0, len(applicableGates))
	for _, g := range applicableGates {
		if res, ok := byName[g.Name]; ok {
			ordered = append(ordered, res)
		} else {
			ordered = append(ordered, Result{GateName: g.Name, Err: fmt.Errorf("gate was not evaluated")})
		}
	}
	return ordered
}

// ReviewText renders review metadata as model context.
func ReviewText(r ReviewContext) string {
	var b strings.Builder
	if r.Camera != "" {
		fmt.Fprintf(&b, "Camera: %s\n", r.Camera)
	}
	if r.Profile != "" {
		fmt.Fprintf(&b, "Review profile: %s\n", r.Profile)
	}
	if len(r.Objects) > 0 {
		fmt.Fprintf(&b, "Detected objects: %s\n", strings.Join(r.Objects, ", "))
	}
	return strings.TrimSpace(b.String())
}
