package desktopconfig

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

// configExtraFields carries future settings through ordinary edits. Source
// identity survives replacing the edited list with values from the window.
type configExtraFields struct {
	root    jsontext.Value
	sources map[sourceIdentity]jsontext.Value
}

type sourceIdentity struct {
	ID   string
	Kind Kind
}

type configFile struct {
	Sources []sourceFile `json:"sources"`
	Config
	Extra jsontext.Value `json:",embed"`
}

type sourceFile struct {
	Source
	Extra jsontext.Value `json:",embed"`
}

func decodeConfig(raw []byte) (Config, error) {
	var doc configFile
	if err := jsonv2.Unmarshal(raw, &doc, json.DefaultOptionsV1()); err != nil {
		return Config{}, err
	}

	cfg := doc.Config
	cfg.unknown.root = doc.Extra
	if doc.Sources == nil {
		return cfg, nil
	}

	cfg.Sources = make([]Source, len(doc.Sources))
	for i, entry := range doc.Sources {
		source := entry.Source
		cfg.Sources[i] = source
		switch source.Kind {
		case KindFolder, KindCatalog, KindServer, KindGDrive:
			continue
		}
		if len(entry.Extra) != 0 {
			if cfg.unknown.sources == nil {
				cfg.unknown.sources = map[sourceIdentity]jsontext.Value{}
			}
			cfg.unknown.sources[sourceIdentity{source.ID, source.Kind}] = entry.Extra
		}
	}
	return cfg, nil
}

func encodeConfig(cfg Config) ([]byte, error) {
	doc := configFile{Config: cfg, Extra: cfg.unknown.root}
	if cfg.Sources != nil {
		doc.Sources = make([]sourceFile, len(cfg.Sources))
		for i, source := range cfg.Sources {
			doc.Sources[i] = sourceFile{
				Source: source,
				Extra:  cfg.unknown.sources[sourceIdentity{source.ID, source.Kind}],
			}
		}
	}
	return jsonv2.Marshal(doc, json.DefaultOptionsV1(), jsontext.WithIndent("  "))
}
