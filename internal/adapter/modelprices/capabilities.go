package modelprices

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"

	"github.com/daniil/kb-engine/internal/domain"
)

type cachedCapabilities map[string]domain.ModelCapabilities

// A corrupt optional flag must not invalidate a usable offline price snapshot.
func (c *cachedCapabilities) UnmarshalJSON(raw []byte) error {
	var models map[string]jsontext.Value
	if json.Unmarshal(raw, &models) != nil {
		*c = nil
		return nil
	}
	*c = make(cachedCapabilities)
	for id, value := range models {
		var flags map[string]any
		if json.Unmarshal(value, &flags) != nil {
			continue
		}
		caps := domain.ModelCapabilities{
			Tools:            flags["tools"] == true,
			ImageInput:       flags["imageInput"] == true,
			StructuredOutput: flags["structuredOutput"] == true,
			Reasoning:        flags["reasoning"] == true,
		}
		if caps != (domain.ModelCapabilities{}) {
			(*c)[id] = caps
		}
	}
	return nil
}

// Decode optional fields separately so a type error cannot discard prices or
// other evidence. Only input modalities describe what the model can receive.
type modelMetadata struct {
	Modalities          jsontext.Value `json:"modalities"`
	Tags                jsontext.Value `json:"tags"`
	SupportedParameters jsontext.Value `json:"supported_parameters"`
	ReasoningOptions    jsontext.Value `json:"reasoning_options"`
}

func stringList(raw jsontext.Value) []string {
	var values []string
	if json.Unmarshal(raw, &values) != nil {
		return nil
	}
	return values
}

func (m modelMetadata) capabilities() domain.ModelCapabilities {
	var modalities struct {
		Input []string `json:"input"`
	}
	tags := stringList(m.Tags)
	params := stringList(m.SupportedParameters)
	image := slices.Contains(tags, "vision")
	if json.Unmarshal(m.Modalities, &modalities) == nil && modalities.Input != nil {
		image = slices.Contains(modalities.Input, "image")
	}
	return domain.ModelCapabilities{
		Tools:      slices.Contains(tags, "tool-use") || slices.Contains(params, "tools"),
		ImageInput: image,
		// Generic response_format includes JSON mode, so require the schema capability tag.
		StructuredOutput: slices.Contains(tags, "structured-output"),
		Reasoning: slices.Contains(tags, "reasoning") || slices.Contains(params, "reasoning") ||
			slices.Contains(params, "reasoning_effort") || reasoningControls(m.ReasoningOptions),
	}
}

func reasoningControls(raw jsontext.Value) bool {
	var controls []jsontext.Value
	if json.Unmarshal(raw, &controls) != nil {
		return false
	}
	for _, raw := range controls {
		var control struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &control) != nil {
			continue
		}
		switch control.Type {
		case "effort", "budget_tokens", "toggle":
			return true
		}
	}
	return false
}
