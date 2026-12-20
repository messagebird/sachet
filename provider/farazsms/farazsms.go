package farazsms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/messagebird/sachet"
)

const (
	defaultBaseURL      = "https://api.iranpayamak.com"
	defaultNumberFormat = "english"
	sendPath            = "/ws/v1/sms/simple"
	requestTimeout      = 20 * time.Second
)

// Config holds Faraz SMS provider settings from the farazsms section of config.yaml.
type Config struct {
	APIKey       string `yaml:"api_key"`
	BaseURL      string `yaml:"base_url"`
	LineNumber   string `yaml:"line_number"`
	NumberFormat string `yaml:"number_format"`
}

var _ sachet.Provider = (*FarazSMS)(nil)

// FarazSMS is the Faraz SMS provider client.
type FarazSMS struct {
	Config
	HTTPClient *http.Client
}

type sendRequest struct {
	Text         string   `json:"text"`
	LineNumber   string   `json:"line_number"`
	Recipients   []string `json:"recipients"`
	NumberFormat string   `json:"number_format"`
}

type apiResponse struct {
	Status   string          `json:"status"`
	Data     json.RawMessage `json:"data"`
	Message  json.RawMessage `json:"message"`
	Messages json.RawMessage `json:"messages"`
}

// NewFarazSMS creates a Faraz SMS provider. An empty BaseURL defaults to
// https://api.iranpayamak.com, and an empty NumberFormat defaults to english.
func NewFarazSMS(config Config) *FarazSMS {
	if strings.TrimSpace(config.BaseURL) == "" {
		config.BaseURL = defaultBaseURL
	}
	config.BaseURL = strings.TrimRight(config.BaseURL, "/")
	if strings.TrimSpace(config.NumberFormat) == "" {
		config.NumberFormat = defaultNumberFormat
	}

	return &FarazSMS{
		Config:     config,
		HTTPClient: &http.Client{Timeout: requestTimeout},
	}
}

// Send delivers message.Text to every recipient in message.To using the
// Faraz SMS simple send endpoint.
func (f *FarazSMS) Send(message sachet.Message) error {
	if strings.TrimSpace(f.APIKey) == "" {
		return fmt.Errorf("farazsms: api_key is required")
	}
	if len(message.To) == 0 {
		return fmt.Errorf("farazsms: at least one recipient is required")
	}

	lineNumber := strings.TrimSpace(message.From)
	if lineNumber == "" {
		lineNumber = strings.TrimSpace(f.LineNumber)
	}
	if lineNumber == "" {
		return fmt.Errorf("farazsms: line_number is required (set receiver from or providers.farazsms.line_number)")
	}

	payload, err := json.Marshal(sendRequest{
		Text:         message.Text,
		LineNumber:   lineNumber,
		Recipients:   message.To,
		NumberFormat: f.NumberFormat,
	})
	if err != nil {
		return fmt.Errorf("farazsms: failed to encode request: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, f.BaseURL+sendPath, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("farazsms: failed to create request: %w", err)
	}
	request.Header.Set("Api-Key", f.APIKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "Sachet")

	client := f.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: requestTimeout}
	}

	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("farazsms: request failed: %w", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("farazsms: failed to read response: %w", err)
	}

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf(
			"farazsms: SMS sending failed. HTTP status code: %d, Response body: %s",
			response.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}

	var result apiResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("farazsms: failed to decode response: %w, Response body: %s", err, strings.TrimSpace(string(body)))
	}

	if result.Status != "" && !strings.EqualFold(result.Status, "success") {
		return fmt.Errorf(
			"farazsms: SMS sending failed. status: %s, message: %s",
			result.Status,
			apiErrorMessage(result),
		)
	}

	return nil
}

func apiErrorMessage(result apiResponse) string {
	if msg := decodeAPIMessage(result.Message); msg != "" {
		return msg
	}
	if msg := decodeAPIMessage(result.Messages); msg != "" {
		return msg
	}
	return "unknown error"
}

func decodeAPIMessage(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}

	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString
	}

	var asList []string
	if err := json.Unmarshal(raw, &asList); err == nil {
		return strings.Join(asList, "; ")
	}

	return string(raw)
}
