package openrouter

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func dataURL(mime string, image []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(image)
}

func responseError(resp *http.Response, provider string) error {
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
		return fmt.Errorf("%s returned HTTP %d: %s", provider, resp.StatusCode, message)
	}
	return fmt.Errorf("%s returned HTTP %d", provider, resp.StatusCode)
}
