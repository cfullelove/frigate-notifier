# Frigate notifier

A fail-closed MQTT service for custom review events. It caches a Home Assistant alarm state over WebSocket, applies ordered rules, evaluates one or more configured visual gates, and sends a Telegram photo followed by a Frigate video when the review ends.

## Event source

This service does **not** consume Frigate's raw `frigate/events` topic. It consumes the aggregated review messages published by [frigate-custom-reviews](https://github.com/cfullelove/frigate-custom-reviews), which subscribes to Frigate events and emits `new`, `update`, and `end` review messages. Run and configure that service first, then set `mqtt.topic` here to its `reviews_publish_topic` (by default, `frigate_custom_reviews/reviews`). This notifier processes `new` and `end` messages only.

The notifier's `frigate.base_url` must still point to the Frigate instance from which the linked events, snapshots, and recordings are available.


## Configure and run

Copy `config.example.yml` to `config.yml`, set the referenced environment variables, then build/run:

```sh
docker build -t frigate-notifier .
docker run --rm -v "$PWD/config.yml:/app/config.yml:ro" --env-file .env frigate-notifier -config /app/config.yml
```

Or start it with Docker Compose after creating `config.yml` and `.env`:

```sh
docker compose up -d --build
docker compose logs -f frigate-notifier
```

Stop it with `docker compose down`.

The image is non-root and uses a writable temporary directory for clips. The MQTT broker must be reachable using the configured URI. Home Assistant needs a long-lived access token (Profile -> Security -> Long-Lived Access Tokens), and its URL is converted to `/api/websocket`. Create a Telegram bot with BotFather and obtain the chat ID through the Bot API. Gemini needs an API key from Google AI Studio; OpenRouter is optional and needs a key from [openrouter.ai/settings/keys](https://openrouter.ai/settings/keys).

Rules are ordered, exact, and first-match-wins; conditions in a rule are ANDed. The supplied configuration allows `armed_away`, `armed_night`, and `armed_home` only for `Car Port`. Missing, unavailable, unknown, or stale alarm state always denies. The current alarm state is refreshed over the existing Home Assistant WebSocket connection at `home_assistant.state_refresh_interval`; keep it shorter than `state_max_age`.

## Gates and analysers

A **gate** is one visual question that can trigger a notification. Every matched gate contributes a line to a single Telegram photo caption; the review still produces exactly one video. If `gates` is omitted, the configured `gemini.prompt` is used as a single implicit `Person` gate and `has_person` decides the notification exactly as before.

Each gate sets `provider` and optional `model`, scope (`profiles`, `cameras`, `alarm_states`; empty means any), `threshold` (0–1, default `0.5`) and `message` (caption wording). Supported providers:

- `gemini` — uses the `gemini` block; `prompt` must request `{"match": bool, "description": string}`.
- `openrouter_decisions` — uses the OpenRouter Decisions API with `question`, optional `criteria_true`/`criteria_false`, and a `noul` yes-probability. This is how Jev (`typesafe/jev-1.14`, the default model) and other decision models are used.
- `openrouter_chat` — uses OpenRouter chat completions with any vision model; `prompt` must request `{"match": bool, "description": string}`.

Gates that fail or time out never match; a review is notified when at least one applicable gate matches. A gate whose scope excludes the review is skipped without fetching a snapshot or calling a model. Set `openrouter.api_key`/`openrouter.timeout` (and optionally `openrouter.model`) when using either OpenRouter provider.

Frigate snapshot and video endpoints use the first linked event; camera falls back to `cameras[0]`. Set `frigate.clip.source` to `clip` (the default) for the full recording, or `preview` to use Frigate's smaller time-range `preview.mp4`. Downloads are bounded to 50 MiB, retried only for transient HTTP failures, and videos are securely temporary files. Telegram captions are Unicode-safely limited to 1024 code points. State is in-memory only, so restarts intentionally lose correlation.

## Development

Use Docker for all Go commands:

```sh
docker run --rm -v "$PWD:/src" -w /src golang:1.23 go test ./...
docker run --rm -v "$PWD:/src" -w /src golang:1.23 go test -race ./...
docker run --rm -v "$PWD:/src" -w /src golang:1.23 go vet ./...
```

Secrets are never logged. Do not commit `.env` or `config.yml`.
