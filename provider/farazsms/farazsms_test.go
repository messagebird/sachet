package farazsms

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/messagebird/sachet"
)

func TestNewFarazSMSDefaults(t *testing.T) {
	t.Parallel()

	provider := NewFarazSMS(Config{APIKey: "test-key"})
	if provider.BaseURL != defaultBaseURL {
		t.Fatalf("expected default base URL %q, got %q", defaultBaseURL, provider.BaseURL)
	}
	if provider.NumberFormat != defaultNumberFormat {
		t.Fatalf("expected default number format %q, got %q", defaultNumberFormat, provider.NumberFormat)
	}
	if provider.HTTPClient == nil {
		t.Fatal("expected HTTP client to be initialized")
	}
	if provider.HTTPClient.Timeout != requestTimeout {
		t.Fatalf("expected HTTP timeout %s, got %s", requestTimeout, provider.HTTPClient.Timeout)
	}
}

func TestSendSuccess(t *testing.T) {
	t.Parallel()

	var gotMethod, gotPath, gotAPIKey, gotContentType string
	var gotBody sendRequest

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("Api-Key")
		gotContentType = r.Header.Get("Content-Type")

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request body: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("failed to decode request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"status":"success","data":12345,"message":""}`))
	}))
	defer server.Close()

	provider := NewFarazSMS(Config{
		APIKey:  "secret-key",
		BaseURL: server.URL + "/",
	})

	err := provider.Send(sachet.Message{
		To:   []string{"09120000000"},
		From: "90008361",
		Text: "alert firing",
	})
	if err != nil {
		t.Fatalf("expected successful send, got error: %v", err)
	}

	if gotMethod != http.MethodPost {
		t.Fatalf("expected POST, got %s", gotMethod)
	}
	if gotPath != sendPath {
		t.Fatalf("expected path %s, got %s", sendPath, gotPath)
	}
	if gotAPIKey != "secret-key" {
		t.Fatalf("expected Api-Key header, got %q", gotAPIKey)
	}
	if gotContentType != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %q", gotContentType)
	}
	if gotBody.Text != "alert firing" {
		t.Fatalf("expected text %q, got %q", "alert firing", gotBody.Text)
	}
	if gotBody.LineNumber != "90008361" {
		t.Fatalf("expected line_number from message.From, got %q", gotBody.LineNumber)
	}
	if gotBody.NumberFormat != defaultNumberFormat {
		t.Fatalf("expected number_format %q, got %q", defaultNumberFormat, gotBody.NumberFormat)
	}
	if len(gotBody.Recipients) != 1 || gotBody.Recipients[0] != "09120000000" {
		t.Fatalf("unexpected recipients: %#v", gotBody.Recipients)
	}
}

func TestSendMultipleRecipients(t *testing.T) {
	t.Parallel()

	var gotBody sendRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request body: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("failed to decode request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","data":{"id":99,"type":"simple","status":"in-queue"},"message":""}`))
	}))
	defer server.Close()

	provider := NewFarazSMS(Config{
		APIKey:       "secret-key",
		BaseURL:      server.URL,
		LineNumber:   "50002178584000",
		NumberFormat: "persian",
	})

	recipients := []string{"09120000000", "09121111111", "09351234567"}
	err := provider.Send(sachet.Message{
		To:   recipients,
		Text: "bulk alert",
	})
	if err != nil {
		t.Fatalf("expected successful send, got error: %v", err)
	}

	if gotBody.LineNumber != "50002178584000" {
		t.Fatalf("expected configured line_number, got %q", gotBody.LineNumber)
	}
	if gotBody.NumberFormat != "persian" {
		t.Fatalf("expected number_format persian, got %q", gotBody.NumberFormat)
	}
	if len(gotBody.Recipients) != len(recipients) {
		t.Fatalf("expected %d recipients, got %#v", len(recipients), gotBody.Recipients)
	}
	for i, recipient := range recipients {
		if gotBody.Recipients[i] != recipient {
			t.Fatalf("recipient %d: expected %q, got %q", i, recipient, gotBody.Recipients[i])
		}
	}
}

func TestSendAPIErrorResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantSubstr string
	}{
		{
			name:       "unauthorized",
			statusCode: http.StatusUnauthorized,
			body:       `{"status":"error","data":null,"message":"Unauthorized"}`,
			wantSubstr: "HTTP status code: 401",
		},
		{
			name:       "validation error",
			statusCode: http.StatusUnprocessableEntity,
			body:       `{"status":"error","data":null,"message":"The recipients field is required."}`,
			wantSubstr: "HTTP status code: 422",
		},
		{
			name:       "success http with error status",
			statusCode: http.StatusOK,
			body:       `{"status":"error","data":null,"messages":["insufficient balance"]}`,
			wantSubstr: "insufficient balance",
		},
		{
			name:       "server error",
			statusCode: http.StatusInternalServerError,
			body:       `{"status":"error","message":"internal error"}`,
			wantSubstr: "HTTP status code: 500",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			provider := NewFarazSMS(Config{
				APIKey:  "secret-key",
				BaseURL: server.URL,
			})

			err := provider.Send(sachet.Message{
				To:   []string{"09120000000"},
				From: "90008361",
				Text: "alert firing",
			})
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Fatalf("expected error to contain %q, got %q", tt.wantSubstr, err.Error())
			}
		})
	}
}

func TestSendValidationErrors(t *testing.T) {
	t.Parallel()

	provider := NewFarazSMS(Config{APIKey: "secret-key", LineNumber: "90008361"})
	if err := provider.Send(sachet.Message{Text: "missing recipients"}); err == nil {
		t.Fatal("expected error for missing recipients")
	}

	provider = NewFarazSMS(Config{LineNumber: "90008361"})
	if err := provider.Send(sachet.Message{To: []string{"09120000000"}, Text: "missing key"}); err == nil {
		t.Fatal("expected error for missing api_key")
	}

	provider = NewFarazSMS(Config{APIKey: "secret-key"})
	if err := provider.Send(sachet.Message{To: []string{"09120000000"}, Text: "missing line"}); err == nil {
		t.Fatal("expected error for missing line_number")
	}
}
