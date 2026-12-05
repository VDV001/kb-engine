package domain

import "time"

// FileRef identifies one revision of a local file. The path is resolved against
// the current source on every use. Revision is a SHA-256 digest of its bytes.
type FileRef struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

// FileCard is the shared view of a file shown in the window and to agents.
type FileCard struct {
	Ref      FileRef     `json:"ref"`
	Name     string      `json:"name"`
	Source   string      `json:"source"`
	Format   string      `json:"format"`
	Size     int64       `json:"size"`
	Modified time.Time   `json:"modified"`
	Index    string      `json:"index"`
	Version  FileVersion `json:"version,omitzero"`
}

// FileVersion is the membership of this file in the same list as Artifacts.
type FileVersion struct {
	Family  string `json:"family"`
	Number  int    `json:"number"`
	Current bool   `json:"current"`
}
