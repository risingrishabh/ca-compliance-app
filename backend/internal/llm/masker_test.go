package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRedactStripsAllSensitiveData(t *testing.T) {
	raw := "Ledger: Acme Infra Pvt Ltd - 27AAACA1234A1Z5 PAN AAACA1234A TAN MUMA12345B CIN U72900MH2020PTC123456 " +
		"Paid to Rajesh Kumar (+91 9820123456, rajesh@acme.in) IFSC HDFC0001234 ₹1,45,000.50 Inv 987654321"

	dict := EntityDictionary{
		CompanyNames: []string{"Acme Infra Pvt Ltd"},
		PersonNames:  []string{"Rajesh Kumar"},
	}

	res, err := Redact(raw, dict)
	if err != nil {
		t.Fatalf("expected redaction to succeed, got err: %v", err)
	}

	forbidden := []string{
		"Acme Infra", "27AAACA1234A1Z5", "AAACA1234A", "MUMA12345B",
		"U72900MH2020PTC123456", "Rajesh Kumar", "9820123456",
		"rajesh@acme.in", "HDFC0001234", "1,45,000.50", "987654321",
	}
	for _, secret := range forbidden {
		if strings.Contains(res.MaskedText, secret) {
			t.Errorf("sensitive token %q leaked into masked text: %s", secret, res.MaskedText)
		}
	}
	if !strings.Contains(res.MaskedText, "[COMPANY_1]") || !strings.Contains(res.MaskedText, "[GSTIN]") || !strings.Contains(res.MaskedText, "[AMOUNT]") {
		t.Errorf("expected placeholders in masked output, got: %s", res.MaskedText)
	}
}

func TestSafeGatewayWithMockProvider(t *testing.T) {
	p, err := NewProvider(ClientConfig{Provider: "mock"})
	if err != nil {
		t.Fatalf("new mock provider: %v", err)
	}
	gw := NewSafeGateway(p)

	resp, _, err := gw.CompleteMaskedJSON(
		context.Background(),
		"Classify Tally ledger name",
		"Output CGST 9% - Acme Corp 27AAACA1234A1Z5 ₹50,000.00",
		EntityDictionary{CompanyNames: []string{"Acme Corp"}},
	)
	if err != nil {
		t.Fatalf("complete masked json: %v", err)
	}

	var parsed struct {
		CanonicalField string  `json:"canonical_field"`
		Confidence     float64 `json:"confidence"`
		MaskedEcho     string  `json:"masked_echo"`
	}
	if err := json.Unmarshal(resp.RawJSON, &parsed); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if parsed.CanonicalField != "gst_output_cgst" {
		t.Fatalf("expected gst_output_cgst, got %s", parsed.CanonicalField)
	}
	if strings.Contains(parsed.MaskedEcho, "27AAACA1234A1Z5") || strings.Contains(parsed.MaskedEcho, "Acme Corp") {
		t.Fatalf("raw sensitive data reached provider: %s", parsed.MaskedEcho)
	}
}

func TestOpenAICompatProviderWorksForVLLMAndOpenAI(t *testing.T) {
	var seenAuth, seenModel, seenPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenModel = req.Model
		if len(req.Messages) == 2 {
			seenPrompt = req.Messages[1].Content
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"google/gemma-4-31b-it","choices":[{"message":{"role":"assistant","content":"{\"canonical_field\":\"tds_payable\",\"confidence\":0.98}"}}]}`))
	}))
	defer srv.Close()

	p, err := NewProvider(ClientConfig{
		Provider: "vllm",
		BaseURL:  srv.URL,
		Model:    "google/gemma-4-31b-it",
		APIKey:   "test-vllm-key",
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatalf("new vllm provider: %v", err)
	}
	gw := NewSafeGateway(p)
	resp, _, err := gw.CompleteMaskedJSON(
		context.Background(),
		"Classify ledger",
		"TDS Payable 194J - PAN AAACA1234A ₹25,000.00",
		EntityDictionary{},
	)
	if err != nil {
		t.Fatalf("vllm call failed: %v", err)
	}
	if seenAuth != "Bearer test-vllm-key" || seenModel != "google/gemma-4-31b-it" {
		t.Fatalf("unexpected vllm headers/model: auth=%q model=%q", seenAuth, seenModel)
	}
	if strings.Contains(seenPrompt, "AAACA1234A") || strings.Contains(seenPrompt, "25,000") {
		t.Fatalf("unmasked prompt reached vLLM: %q", seenPrompt)
	}
	if resp.Provider != "vllm" {
		t.Fatalf("expected provider vllm, got %s", resp.Provider)
	}
}

func TestOfflineUnreachableReturnsErrOfflineDeferred(t *testing.T) {
	p, err := NewProvider(ClientConfig{
		Provider: "vllm",
		BaseURL:  "http://127.0.0.1:1", // Closed port simulates offline state
		Model:    "google/gemma-4-31b-it",
		Timeout:  200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	_, err = p.CompleteJSON(context.Background(), JSONRequest{
		SystemPrompt: "test",
		UserPrompt:   "Ledger: Sales Domestic",
	})
	if !errors.Is(err, ErrOfflineDeferred) {
		t.Fatalf("expected ErrOfflineDeferred when offline, got: %v", err)
	}
}
