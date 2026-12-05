package domain

// Capability describes an operation available through a built-in adapter.
type Capability struct {
	Version       int              `json:"version"`
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Action        string           `json:"action"`
	Formats       []string         `json:"formats"`
	Input         CapabilitySchema `json:"input"`
	Output        CapabilitySchema `json:"output"`
	LocalFile     bool             `json:"local_file"`
	Network       bool             `json:"network"`
	Tools         []string         `json:"tools,omitempty"`
	Prerequisites []string         `json:"prerequisites"`
}

// CapabilitySchema describes the fields accepted or returned by an operation.
type CapabilitySchema struct {
	Type       string                     `json:"type"`
	Properties map[string]CapabilityField `json:"properties"`
	Required   []string                   `json:"required,omitempty"`
}

// CapabilityField describes one field of an operation.
type CapabilityField struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// CapabilityStatus describes the current accessibility of an operation.
type CapabilityStatus string

// CapabilityAvailable and the other statuses record the result of scope evaluation.
const (
	CapabilityAvailable   CapabilityStatus = "available"
	CapabilityDisabled    CapabilityStatus = "disabled"
	CapabilityDenied      CapabilityStatus = "denied"
	CapabilityMissing     CapabilityStatus = "missing"
	CapabilityUnsupported CapabilityStatus = "unsupported"
	CapabilityUnavailable CapabilityStatus = "unavailable"
)

// CapabilityAccess says whether a caller can use the operation without probing
// for credentials or contacting the adapter.
type CapabilityAccess struct {
	Status     CapabilityStatus `json:"status"`
	NextAction string           `json:"next_action,omitempty"`
}

// CapabilityInstance describes a scope by its stable identifiers. It carries
// neither a filesystem path nor a service address or credential.
type CapabilityInstance struct {
	SourceID     string            `json:"source_id,omitempty"`
	ConnectionID string            `json:"connection_id,omitempty"`
	Human        CapabilityAccess  `json:"human"`
	Agent        CapabilityAccess  `json:"agent"`
	Chat         *CapabilityAccess `json:"chat,omitempty"`
}

// CapabilityEntry associates an operation with its scopes.
type CapabilityEntry struct {
	Operation Capability           `json:"operation"`
	Scopes    []CapabilityInstance `json:"scopes"`
}

// ReadLocalPDFID and the other operation IDs are shared by DVK and MCP.
const (
	ReadLocalPDFID      = "read_pdf_page"
	SearchGoogleDriveID = "search_google_drive"
	CopyLocalFileID     = "copy_local_file"
)

// BuiltinCapabilities returns fresh definitions for the catalog.
func BuiltinCapabilities() []Capability {
	return []Capability{localPDFCapability(), googleDriveCapability(), copyLocalFileCapability()}
}

func localPDFCapability() Capability {
	return Capability{
		Version: 1, ID: ReadLocalPDFID, Name: "Читать PDF по страницам", Action: "read",
		Formats: []string{"application/pdf"}, LocalFile: true,
		Input: CapabilitySchema{Type: "object", Required: []string{"path", "revision", "page"}, Properties: map[string]CapabilityField{
			"path": {"string", "Ссылка на локальный PDF из карточки файла"}, "revision": {"string", "Ревизия из карточки файла"},
			"page": {"integer", "Номер страницы с единицы"}, "offset": {"integer", "Позиция продолжения в символах"},
		}},
		Output: CapabilitySchema{Type: "object", Required: []string{"page", "pages", "text", "status", "reference"}, Properties: map[string]CapabilityField{
			"page": {"integer", "Номер страницы"}, "pages": {"integer", "Всего страниц"}, "text": {"string", "Текст страницы"},
			"status": {"string", "Состояние извлечения"}, "reference": {"object", "Проверяемая ссылка на страницу"},
			"next_offset": {"integer", "Позиция продолжения, если текст страницы выдан частично"},
		}},
		Prerequisites: []string{"Добавьте локальную папку в «Источниках»", "Выберите PDF в поиске"},
	}
}

func googleDriveCapability() Capability {
	return Capability{
		Version: 1, ID: SearchGoogleDriveID, Name: "Искать файлы на Google Диске", Action: "read",
		Formats: []string{"text/plain"}, Network: true,
		Input: CapabilitySchema{Type: "object", Required: []string{"source_id", "query"}, Properties: map[string]CapabilityField{
			"source_id": {"string", "Идентификатор подключенной папки Диска"}, "query": {"string", "Поисковый запрос"},
		}},
		Output: CapabilitySchema{Type: "object", Required: []string{"access"}, Properties: map[string]CapabilityField{
			"access": {"object", "Доступность и следующий шаг"},
			"files":  {"array", "Файлы в подключенной папке с типом, названием, ссылкой и датой изменения"},
		}},
		Prerequisites: []string{"Подключите Google Диск в режиме чтения", "Добавьте папку Диска в «Источниках»"},
	}
}

func copyLocalFileCapability() Capability {
	return Capability{
		Version: 1, ID: CopyLocalFileID, Name: "Предложить копирование файла", Action: "plan", LocalFile: true,
		Formats: []string{"application/octet-stream"}, Tools: []string{"plan_file_copy", "get_file_copy"},
		Input: CapabilitySchema{Type: "object", Required: []string{"path", "revision", "destination_source_id"}, Properties: map[string]CapabilityField{
			"path": {"string", "Ссылка из карточки источника"}, "revision": {"string", "Ревизия из карточки файла"},
			"destination_source_id": {"string", "Идентификатор разрешенной папки назначения"},
		}},
		Output: CapabilitySchema{Type: "object", Required: []string{"access"}, Properties: map[string]CapabilityField{
			"access": {"object", "Доступность и следующий шаг"}, "id": {"string", "Идентификатор плана для get_file_copy"},
			"state": {"string", "Состояние плана или сохраненный итог"}, "reason": {"string", "Причина отказа"},
		}},
		Prerequisites: []string{"Подключите локальную папку назначения", "Разрешите агенту предлагать копирование в эту папку", "Подтвердите план в DVK"},
	}
}
