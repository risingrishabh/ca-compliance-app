package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// ErrOfflineDeferred signals that the LLM endpoint is unreachable (e.g., offline PC without internet)
// and the caller should defer the task into the PostgreSQL River llm_queue.
var ErrOfflineDeferred = errors.New("llm endpoint unreachable: defer task to llm_queue")

// JSONRequest is a strictly masked classification / mapping proposal prompt.
type JSONRequest struct {
	SystemPrompt string
	UserPrompt   string
	Temperature  float64
}

// JSONResponse contains structured JSON returned by the LLM provider.
type JSONResponse struct {
	Provider string
	Model    string
	RawJSON  json.RawMessage
}

// Provider is the pluggable OpenAI-compatible interface (mock | openai | vllm).
type Provider interface {
	Name() string
	CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error)
}

// ClientConfig selects and configures the active LLM provider via environment variables.
type ClientConfig struct {
	Provider string // mock | openai | vllm
	BaseURL  string
	Model    string
	APIKey   string
	Timeout  time.Duration
}

// NewProvider returns the configured LLM provider (mock | disabled | openai | vllm).
func NewProvider(cfg ClientConfig) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "", "mock":
		return &MockProvider{}, nil
	case "disabled", "off", "none":
		return &DisabledProvider{}, nil
	case "openai", "vllm":
		timeout := cfg.Timeout
		if timeout == 0 {
			timeout = 30 * time.Second
		}
		return &OpenAICompatProvider{
			providerName: strings.ToLower(cfg.Provider),
			baseURL:      strings.TrimRight(cfg.BaseURL, "/"),
			model:        cfg.Model,
			apiKey:       cfg.APIKey,
			httpClient:   &http.Client{Timeout: timeout},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported llm provider %q", cfg.Provider)
	}
}

// DisabledProvider keeps LLM calls turned off (no external network/GPU calls);
// callers defer classification tasks into the PostgreSQL River llm_queue.
type DisabledProvider struct{}

func (d *DisabledProvider) Name() string { return "disabled" }

func (d *DisabledProvider) CompleteJSON(_ context.Context, _ JSONRequest) (JSONResponse, error) {
	return JSONResponse{}, ErrOfflineDeferred
}

// SafeGateway wraps a Provider and guarantees that every prompt passes through Redact first.
type SafeGateway struct {
	provider Provider
}

func NewSafeGateway(p Provider) *SafeGateway {
	return &SafeGateway{provider: p}
}

func (g *SafeGateway) ProviderName() string {
	return g.provider.Name()
}

// CompleteMaskedJSON redacts all PII, amounts, and entity names before calling the underlying LLM.
func (g *SafeGateway) CompleteMaskedJSON(ctx context.Context, systemPrompt, rawUserText string, dict EntityDictionary) (JSONResponse, MaskResult, error) {
	masked, err := Redact(rawUserText, dict)
	if err != nil {
		return JSONResponse{}, MaskResult{}, err
	}
	resp, err := g.provider.CompleteJSON(ctx, JSONRequest{
		SystemPrompt: systemPrompt,
		UserPrompt:   masked.MaskedText,
		Temperature:  0.0,
	})
	if err != nil {
		return JSONResponse{}, masked, err
	}
	return resp, masked, nil
}

// OpenAICompatProvider calls any OpenAI Chat Completions API (OpenAI or self-hosted vLLM + Gemma 4).
type OpenAICompatProvider struct {
	providerName string
	baseURL      string
	model        string
	apiKey       string
	httpClient   *http.Client
}

func (p *OpenAICompatProvider) Name() string { return p.providerName }

type chatRequest struct {
	Model          string            `json:"model"`
	Temperature    float64           `json:"temperature"`
	ResponseFormat map[string]string `json:"response_format,omitempty"`
	Messages       []chatMessage     `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}

func (p *OpenAICompatProvider) CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error) {
	payload := chatRequest{
		Model:          p.model,
		Temperature:    req.Temperature,
		ResponseFormat: map[string]string{"type": "json_object"},
		Messages: []chatMessage{
			{Role: "system", Content: req.SystemPrompt},
			{Role: "user", Content: req.UserPrompt},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return JSONResponse{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return JSONResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	res, err := p.httpClient.Do(httpReq)
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) {
			return JSONResponse{}, fmt.Errorf("%w: %v", ErrOfflineDeferred, err)
		}
		return JSONResponse{}, fmt.Errorf("%w: %v", ErrOfflineDeferred, err)
	}
	defer res.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return JSONResponse{}, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return JSONResponse{}, fmt.Errorf("llm provider %s returned status %d", p.providerName, res.StatusCode)
	}

	var parsed chatResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return JSONResponse{}, fmt.Errorf("decode llm response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return JSONResponse{}, errors.New("llm returned zero choices")
	}
	content := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if !json.Valid([]byte(content)) {
		return JSONResponse{}, errors.New("llm output is not valid json")
	}
	model := parsed.Model
	if model == "" {
		model = p.model
	}
	return JSONResponse{
		Provider: p.providerName,
		Model:    model,
		RawJSON:  json.RawMessage(content),
	}, nil
}

// MockProvider returns deterministic offline classifications for development and automated tests.
type MockProvider struct{}

func (m *MockProvider) Name() string { return "mock" }

func (m *MockProvider) CompleteJSON(_ context.Context, req JSONRequest) (JSONResponse, error) {
	lower := strings.ToLower(req.UserPrompt)
	canonical := "unclassified_ledger"
	confidence := 0.72
	switch {
	case strings.Contains(lower, "cgst"):
		canonical, confidence = "gst_output_cgst", 0.96
	case strings.Contains(lower, "sgst"):
		canonical, confidence = "gst_output_sgst", 0.96
	case strings.Contains(lower, "igst"):
		canonical, confidence = "gst_output_igst", 0.96
	case strings.Contains(lower, "tds") || strings.Contains(lower, "194"):
		canonical, confidence = "tds_payable", 0.94
	case strings.Contains(lower, "salary") || strings.Contains(lower, "wages"):
		canonical, confidence = "payroll_salary_expense", 0.93
	case strings.Contains(lower, "sales") || strings.Contains(lower, "revenue"):
		canonical, confidence = "revenue_sales", 0.95
	case strings.Contains(lower, "purchase"):
		canonical, confidence = "expense_purchase", 0.92
	}
	raw, _ := json.Marshal(map[string]any{
		"canonical_field": canonical,
		"confidence":      confidence,
		"masked_echo":     req.UserPrompt,
	})
	return JSONResponse{
		Provider: "mock",
		Model:    "mock-deterministic-v1",
		RawJSON:  raw,
	}, nil
}
