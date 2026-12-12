package openrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/example/frigate-notifier/internal/analysis"
	"github.com/example/frigate-notifier/internal/config"
)

// Decisions calls the OpenRouter Decisions API, which is used by Jev and other
// decision models. All requests in a batch share a model and are sent as one
// request with one noul question per gate.
type Decisions struct {
	c    config.OpenRouter
	http *http.Client
}

func NewDecisions(c config.OpenRouter) *Decisions {
	return &Decisions{c: c, http: &http.Client{Timeout: c.Timeout}}
}

func (d *Decisions) Evaluate(ctx context.Context, requests []analysis.Request) []analysis.Result {
	results := make([]analysis.Result, len(requests))
	if len(requests) == 0 {
		return results
	}
	state := []any{"Security camera snapshot."}
	if text := analysis.ReviewText(requests[0].Review); text != "" {
		state[0] = text
	}
	state = append(state, map[string]any{"type": "image_url", "image_url": map[string]string{"url": dataURL(requests[0].MIME, requests[0].Image)}})
	questions := make(map[string]any, len(requests))
	for i, req := range requests {
		criteria := map[string]string{"true": req.Gate.CriteriaTrue, "false": req.Gate.CriteriaFalse}
		if criteria["true"] == "" {
			criteria["true"] = "The condition is clearly visible in the image."
		}
		if criteria["false"] == "" {
			criteria["false"] = "The condition is not visible in the image."
		}
		questions["q"+strconv.Itoa(i)] = map[string]any{"type": "noul", "instructions": req.Gate.Question, "criteria": criteria}
	}
	body, _ := json.Marshal(map[string]any{"model": requests[0].Gate.Model, "state": state, "questions": questions})
	req, e := http.NewRequestWithContext(ctx, "POST", d.c.BaseURL+"/alpha/decisions", bytes.NewReader(body))
	if e != nil {
		return batchError(results, requests, fmt.Errorf("openrouter request creation failed"))
	}
	req.Header.Set("Authorization", "Bearer "+d.c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, e := d.http.Do(req)
	if e != nil {
		return batchError(results, requests, fmt.Errorf("openrouter request failed"))
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return batchError(results, requests, responseError(resp, "openrouter decisions"))
	}
	var out struct {
		Answers map[string]struct {
			Noul *float64 `json:"noul"`
		} `json:"answers"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); e != nil {
		return batchError(results, requests, fmt.Errorf("invalid openrouter decisions response"))
	}
	for i, r := range requests {
		results[i] = analysis.Result{GateName: r.Gate.Name, Message: r.Gate.Message}
		answer, ok := out.Answers["q"+strconv.Itoa(i)]
		if !ok || answer.Noul == nil || *answer.Noul < 0 || *answer.Noul > 1 {
			results[i].Err = fmt.Errorf("missing or invalid noul answer")
			continue
		}
		results[i].Confidence = *answer.Noul
		results[i].Match = *answer.Noul >= r.Gate.ThresholdValue()
	}
	return results
}

func batchError(results []analysis.Result, requests []analysis.Request, err error) []analysis.Result {
	for i, r := range requests {
		results[i] = analysis.Result{GateName: r.Gate.Name, Message: r.Gate.Message, Err: err}
	}
	return results
}
