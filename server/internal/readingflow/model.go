package readingflow

import (
	"context"
	"net/http"
	"time"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
)

// ModelSpec is the vendor binding the admin stored. Eino does not choose the vendor.
type ModelSpec struct {
	Vendor      string
	VendorID    int64
	Model       string
	BaseURL     string
	APIKey      string
	Timeout     time.Duration
	Transport   http.RoundTripper
	ExtraFields map[string]any
	MaxTokens   int
}

func newChatModel(ctx context.Context, spec ModelSpec) (model.BaseChatModel, error) {
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	transport := spec.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	var maxTokens *int
	if spec.MaxTokens > 0 {
		n := spec.MaxTokens
		maxTokens = &n
	}
	return openai.NewChatModel(ctx, &openai.ChatModelConfig{
		APIKey:      spec.APIKey,
		Model:       spec.Model,
		BaseURL:     spec.BaseURL,
		Timeout:     timeout,
		MaxTokens:   maxTokens,
		ExtraFields: spec.ExtraFields,
		HTTPClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
	})
}
