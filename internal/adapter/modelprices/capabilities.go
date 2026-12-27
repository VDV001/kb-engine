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
	Reasoning           jsontext.Value `json:"reasoning"`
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

var routerEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh"}
var vercelEfforts = append(slices.Clone(routerEfforts), "max")

const vercelCatalogURL = "https://ai-gateway.vercel.sh/v1"
const openRouterCatalogURL = "https://openrouter.ai/api/v1"

func confirmedEfforts(values, allowed []string) []string {
	var efforts []string
	for _, value := range values {
		if slices.Contains(allowed, value) && !slices.Contains(efforts, value) {
			efforts = append(efforts, value)
		}
	}
	return efforts
}

func (m modelMetadata) efforts(baseURL string) []string {
	switch baseURL {
	case vercelCatalogURL:
		var options []jsontext.Value
		if json.Unmarshal(m.ReasoningOptions, &options) != nil {
			return nil
		}
		var efforts []string
		for _, option := range options {
			var control struct {
				Type   string   `json:"type"`
				Values []string `json:"values"`
			}
			if json.Unmarshal(option, &control) == nil && control.Type == "effort" {
				efforts = append(efforts, control.Values...)
			}
		}
		return confirmedEfforts(efforts, vercelEfforts)
	case openRouterCatalogURL:
		var reasoning struct {
			Supported jsontext.Value `json:"supported_efforts"`
			Mandatory jsontext.Value `json:"mandatory"`
		}
		if json.Unmarshal(m.Reasoning, &reasoning) != nil {
			return nil
		}
		allowed := routerEfforts
		switch string(reasoning.Mandatory) {
		case "true":
			allowed = allowed[1:] // Mandatory reasoning excludes none.
		case "", "false":
		default:
			return nil
		}
		// Only an explicit null advertises every allowed effort.
		if reasoning.Supported.Kind() == 'n' {
			return slices.Clone(allowed)
		}
		return confirmedEfforts(stringList(reasoning.Supported), allowed)
	}
	return nil
}

type cachedEfforts map[string][]string

func (c cachedEfforts) forRoute(baseURL string) map[string][]string {
	var allowed []string
	switch baseURL {
	case vercelCatalogURL:
		allowed = vercelEfforts
	case openRouterCatalogURL:
		allowed = routerEfforts
	default:
		return nil
	}
	efforts := make(map[string][]string, len(c))
	for id, stored := range c {
		if values := confirmedEfforts(stored, allowed); len(values) > 0 {
			efforts[id] = values
		}
	}
	return efforts
}

// Isolate malformed optional entries from the rest of the offline catalog.
func (c *cachedEfforts) UnmarshalJSON(raw []byte) error {
	var entries map[string]jsontext.Value
	if json.Unmarshal(raw, &entries) != nil {
		*c = nil
		return nil
	}
	*c = make(cachedEfforts)
	for id, entry := range entries {
		if values := stringList(entry); len(values) > 0 {
			(*c)[id] = values
		}
	}
	return nil
}
