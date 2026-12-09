package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// embedRequest is the /api/embed request body.
type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

// embedResponse is the /api/embed response body.
type embedResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
}

// Embed returns one dense vector per input text, in input order.
//
// The response is rejected if the number of vectors differs from the number of
// inputs, because silently pairing the wrong vector with a chunk would corrupt
// retrieval. Embeddings from different models must never be mixed; callers own
// that rule and should bind vectors to the model returned by EmbedModel.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if strings.TrimSpace(c.embedModel) == "" {
		return nil, errors.New("ollama: embed: embed model is empty")
	}
	if len(texts) == 0 {
		return [][]float32{}, nil
	}

	data, err := c.postJSON(ctx, "/api/embed", embedRequest{Model: c.embedModel, Input: texts})
	if err != nil {
		return nil, err
	}

	var resp embedResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("ollama: embed: decode response: %w", err)
	}
	if len(resp.Embeddings) != len(texts) {
		return nil, fmt.Errorf(
			"ollama: embed: got %d vectors for %d inputs",
			len(resp.Embeddings), len(texts),
		)
	}
	return resp.Embeddings, nil
}

// EmbedModel returns the model used for embeddings. Callers should persist it
// alongside vectors so incompatible vector spaces are never compared.
func (c *Client) EmbedModel() string { return c.embedModel }
