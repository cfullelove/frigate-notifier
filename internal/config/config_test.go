package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadAllowsUnsetOptionalTokenAndUsesRetryDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yml")
	s := `mqtt: {broker: tcp://x, client_id: x, qos: 1, connect_timeout: 1s, reconnect_delay: 1s}
home_assistant: {url: http://x, token: token, alarm_entity_id: x, connect_timeout: 1s, reconnect_delay: 1s, state_max_age: 1m}
frigate: {base_url: http://x, token: "${OPTIONAL_FRIGATE_TOKEN}", request_timeout: 1s}
gemini: {api_key: key, model: x, prompt: x, timeout: 1s}
telegram: {bot_token: token, chat_id: x, timeout: 1s}
filter: {default_action: deny}
processing: {workers: 1, queue_size: 1, event_ttl: 1h, shutdown_timeout: 1s}`
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.MQTT.Topic != "frigate_custom_reviews/reviews" || c.Frigate.Clip.Source != "clip" || c.Frigate.Clip.Timeout <= 0 || c.Frigate.Snapshot.RetryDelay <= 0 || c.HomeAssistant.StateRefreshInterval != 30*time.Second {
		t.Fatalf("defaults were not applied: %#v", c)
	}
}

func TestValidateLoggingLevel(t *testing.T) {
	for _, level := range []string{"debug", "info", "warn", "error"} {
		c := Config{Logging: Logging{Level: level}}
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "missing required") {
			t.Fatalf("level %q did not pass logging validation: %v", level, err)
		}
	}
	c := Config{Logging: Logging{Level: "verbose"}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "logging.level") {
		t.Fatalf("unexpected validation result: %v", err)
	}
}

func TestValidateClipSource(t *testing.T) {
	c := Config{Frigate: Frigate{Clip: Clip{Source: "recording"}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "frigate.clip.source") {
		t.Fatalf("unexpected validation result: %v", err)
	}
}

func TestLoadExpandsEnvironment(t *testing.T) {
	t.Setenv("TOKEN", "secret-value")
	p := filepath.Join(t.TempDir(), "c.yml")
	s := `mqtt: {broker: tcp://x, client_id: x, topic: x, qos: 1, connect_timeout: 1s, reconnect_delay: 1s}
home_assistant: {url: http://x, token: "${TOKEN}", alarm_entity_id: x, connect_timeout: 1s, reconnect_delay: 1s, state_max_age: 1m}
frigate: {base_url: http://x, request_timeout: 1s}
gemini: {api_key: "${TOKEN}", model: x, prompt: x, timeout: 1s}
telegram: {bot_token: "${TOKEN}", chat_id: x, timeout: 1s}
filter: {default_action: deny}
processing: {workers: 1, queue_size: 1, event_ttl: 1h, shutdown_timeout: 1s}`
	os.WriteFile(p, []byte(s), 0600)
	c, e := Load(p)
	if e != nil || c.Gemini.APIKey != "secret-value" {
		t.Fatal(e)
	}
	os.WriteFile(p, []byte(strings.Replace(s, "${TOKEN}", "${MISSING}", 1)), 0600)
	_, e = Load(p)
	if e == nil || strings.Contains(e.Error(), "secret-value") {
		t.Fatal(e)
	}
}

func validBase() Config {
	return Config{
		MQTT:          MQTT{Broker: "tcp://x", ClientID: "x", Topic: "x", QoS: 1, ConnectTimeout: time.Second, ReconnectDelay: time.Second},
		HomeAssistant: HomeAssistant{URL: "http://x", Token: "x", AlarmEntityID: "x", ConnectTimeout: time.Second, ReconnectDelay: time.Second, StateMaxAge: time.Minute, StateRefreshInterval: 30 * time.Second},
		Frigate: Frigate{BaseURL: "http://x", RequestTimeout: time.Second,
			Snapshot: Retry{RetryDelay: time.Second}, Clip: Clip{RetryDelay: time.Second, Timeout: time.Minute}},
		Telegram:   Telegram{BotToken: "x", ChatID: "x", Timeout: time.Second},
		Processing: Processing{Workers: 1, QueueSize: 1, EventTTL: time.Hour, ShutdownTimeout: time.Second},
		Filter:     Filter{DefaultAction: "deny"},
		Logging:    Logging{Level: "info", Format: "json"},
	}
}

func TestValidateLegacySynthesizesPersonGate(t *testing.T) {
	c := validBase()
	c.Gemini = Gemini{APIKey: "k", Model: "gemini-2.5-flash", Prompt: "p", Timeout: time.Second}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(c.Gates) != 1 || c.Gates[0].Name != "Person" || c.Gates[0].Provider != ProviderGemini || c.Gates[0].ResultFormat != "has_person" {
		t.Fatalf("unexpected gates: %#v", c.Gates)
	}
	if c.Gates[0].Model != "gemini-2.5-flash" || c.Gates[0].ThresholdValue() != 0.5 {
		t.Fatalf("unexpected defaults: %#v", c.Gates[0])
	}
}

func TestValidateDecisionGateDefaults(t *testing.T) {
	c := validBase()
	c.OpenRouter = OpenRouter{APIKey: "k", BaseURL: "https://openrouter.ai/api/", Timeout: time.Second}
	c.Gates = []Gate{{Name: "Lid", Provider: ProviderOpenRouterDecisions, Question: "Is the lid open?"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.OpenRouter.BaseURL != "https://openrouter.ai/api" {
		t.Fatalf("base url = %q", c.OpenRouter.BaseURL)
	}
	if c.Gates[0].Model != "typesafe/jev-1.14" || c.Gates[0].ThresholdValue() != 0.5 {
		t.Fatalf("unexpected gate: %#v", c.Gates[0])
	}
}

func TestValidateGateErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"invalid provider", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: "nope"}}
		}, "invalid provider"},
		{"duplicate names", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterDecisions, Question: "q"}, {Name: "a", Provider: ProviderOpenRouterDecisions, Question: "q"}}
		}, "unique"},
		{"missing question", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterDecisions}}
		}, "requires question"},
		{"decision result format", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterDecisions, Question: "q", ResultFormat: "match"}}
		}, "cannot set result_format"},
		{"chat without model", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterChat, Prompt: "p"}}
		}, "requires a model"},
		{"threshold out of range", func(c *Config) {
			v := 1.5
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterDecisions, Question: "q", Threshold: &v}}
		}, "threshold must be 0..1"},
		{"empty scope", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterDecisions, Question: "q", Profiles: []string{""}}}
		}, "scope values must be non-empty"},
		{"gemini without prompt", func(c *Config) {
			c.Gates = []Gate{{Name: "a", Provider: ProviderGemini}}
		}, "requires prompt"},
		{"missing openrouter key", func(c *Config) {
			c.OpenRouter = OpenRouter{Timeout: time.Second}
			c.Gates = []Gate{{Name: "a", Provider: ProviderOpenRouterDecisions, Question: "q"}}
		}, "missing required openrouter.api_key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validBase()
			c.Gemini = Gemini{APIKey: "k", Model: "m", Prompt: "p", Timeout: time.Second}
			c.OpenRouter = OpenRouter{APIKey: "k", Timeout: time.Second}
			tt.mutate(&c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestExampleConfigLoads(t *testing.T) {
	for _, key := range []string{"GEMINI_API_KEY", "HOME_ASSISTANT_TOKEN", "FRIGATE_TOKEN", "TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"} {
		t.Setenv(key, "x")
	}
	c, err := Load("../../config.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Gates) != 1 || c.Gates[0].Name != "Person" || c.Gates[0].ResultFormat != "has_person" {
		t.Fatalf("unexpected gates: %#v", c.Gates)
	}
}

func TestLoadParsesGates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yml")
	s := `mqtt: {broker: tcp://x, client_id: x, qos: 1, connect_timeout: 1s, reconnect_delay: 1s}
home_assistant: {url: http://x, token: token, alarm_entity_id: x, connect_timeout: 1s, reconnect_delay: 1s, state_max_age: 1m}
frigate: {base_url: http://x, request_timeout: 1s}
gemini: {api_key: key, model: gemini-2.5-flash, timeout: 1s}
openrouter: {api_key: or-key, timeout: 1s}
telegram: {bot_token: token, chat_id: x, timeout: 1s}
filter: {default_action: deny}
gates:
  - name: Hot tub lid open
    provider: openrouter_decisions
    question: "Is the lid open?"
    criteria_true: "open"
    criteria_false: "closed"
    threshold: 0.8
    message: "Lid open."
    profiles: [Back Yard]
    cameras: [back_yard]
  - name: Person
    provider: gemini
    prompt: "match a person"
processing: {workers: 1, queue_size: 1, event_ttl: 1h, shutdown_timeout: 1s}`
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Gates) != 2 {
		t.Fatalf("gates = %#v", c.Gates)
	}
	g := c.Gates[0]
	if g.Provider != ProviderOpenRouterDecisions || g.Model != "typesafe/jev-1.14" || g.ThresholdValue() != 0.8 || g.Message != "Lid open." {
		t.Fatalf("gate = %#v", g)
	}
	if len(g.Profiles) != 1 || g.Profiles[0] != "Back Yard" || len(g.Cameras) != 1 || g.Cameras[0] != "back_yard" {
		t.Fatalf("scope = %#v", g)
	}
	if c.Gates[1].ResultFormat != "match" || c.Gates[1].Model != "gemini-2.5-flash" {
		t.Fatalf("gemini gate = %#v", c.Gates[1])
	}
}

func TestValidateClipSourceDefaults(t *testing.T) {
	base := func() Config {
		c := validBase()
		c.Gemini = Gemini{APIKey: "k", Model: "m", Prompt: "p", Timeout: time.Second}
		return c
	}
	c := base()
	if err := c.Validate(); err != nil || c.Frigate.Clip.Source != "clip" {
		t.Fatalf("default source = %q, %v", c.Frigate.Clip.Source, err)
	}
	c = base()
	c.Frigate.Clip.Source = " PREVIEW "
	if err := c.Validate(); err != nil || c.Frigate.Clip.Source != "preview" {
		t.Fatalf("preview source = %q, %v", c.Frigate.Clip.Source, err)
	}
	c = base()
	c.Frigate.Clip.Source = "gif"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "frigate.clip.source") {
		t.Fatalf("invalid source error = %v", err)
	}
}
