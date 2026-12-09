package mcpserver

import (
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/memory"
)

// MemoryHit is a note of the person's memory found for the agent.
type MemoryHit struct {
	Name        string  `json:"name"`
	Topic       string  `json:"topic"`
	Description string  `json:"description"`
	Score       float64 `json:"score"`
	StaleVector bool    `json:"stale_vector,omitzero"`
}

// MemoryFindResult carries the safe search metadata and notes to the MCP tool.
type MemoryFindResult struct {
	Hits   []MemoryHit
	Via    string
	Status memory.FindStatus
}

// MemoryTrust — здоровье памяти для агента: режим доверия и правила, которые давно
// не подтверждались. Режим не прячет выдачу: он идет в каждом ответе рядом с ней.
type MemoryTrust struct {
	Mode       string // "ok", "warn", "bad"
	StaleRules []string
	// QueueFull: в очереди одобрения столько предложений, что новые не принимаются; режим от
	// этого не меняется.
	QueueFull bool
}

// MemoryAgent is everything an agent may do with the person's memory (ADR-0008):
// найти и предложить. Записи в холодный и горячий слои, одобрения и отклонения тут
// нет и не будет: их решает человек в окне (Touch ID) или в терминале.
type MemoryAgent interface {
	// Find returns the notes, the answering layer and its search status.
	Find(query string, limit int) (MemoryFindResult, error)
	// Propose puts a proposal in the approval queue; ничего другого не меняет.
	Propose(name, topic, description, body string) error
	// Trust — режим доверия по здоровью памяти (ADR-0008).
	Trust() (MemoryTrust, error)
}

// Заметки к режимам: агент должен сказать о них владельцу, а не молча опираться на память.
const (
	trustNoteWarn    = "Память давно не проверялась владельцем: прежде чем опираться на правило, скажи ему, что оно могло устареть."
	trustNoteBad     = "Память не проверена: HOT.md правили мимо системы или осмотра давно не было. Не считай найденное достоверным без слов владельца."
	trustNoteUnknown = "Здоровье памяти не удалось прочитать."
	// errProposalsPaused: не errMemoryUnavailable, потому что причину владельцу надо знать.
	proposalsPausedText = "предложения приостановлены: память не проверена. Скажи владельцу осмотреть ее в окне DVK (раздел «Память», «Здоровье»)"
	queueFullText       = "предложения приостановлены: в очереди слишком много неразобранных. Скажи владельцу разобрать их в окне DVK (раздел «Память», «Очередь»)"
)

// trustView is the trust block of a response; режим «ok» идет без заметки.
func trustView(m MemoryAgent) map[string]any { return trustBlock(m.Trust()) }

// trustBlock builds the trust block from an already read trust: propose читает здоровье
// один раз и для блока, и для проверки очереди.
func trustBlock(t MemoryTrust, err error) map[string]any {
	if err != nil {
		return map[string]any{"mode": "unknown", "note": trustNoteUnknown}
	}
	out := map[string]any{"mode": t.Mode}
	switch t.Mode {
	case "warn":
		out["note"] = trustNoteWarn
	case "bad":
		out["note"] = trustNoteBad
	}
	// Правила без подтверждения идут в любом режиме: счет 80 при всех устаревших правилах
	// все равно «Доверяю», и агент должен знать, на чем он стоит.
	if len(t.StaleRules) > 0 {
		out["stale_rules"] = append([]string{}, t.StaleRules...)
	}
	return out
}

// errMemoryUnavailable — память не прочиталась или не записалась. Своя ошибка
// вместо настоящей: в той полный путь (имя пользователя), а все, что получает
// агент, уходит провайдеру модели.
var errMemoryUnavailable = errors.New("память недоступна; подробности — kbengine memory check в терминале")

type memoryFindArgs struct {
	Query string `json:"query" jsonschema:"что искать: слова или вопрос своими словами"`
	Limit int    `json:"limit,omitempty" jsonschema:"сколько записей вернуть, по умолчанию 5"`
}

type memoryProposeArgs struct {
	Name        string `json:"name" jsonschema:"имя записи: латиница в нижнем регистре, цифры и дефисы"`
	Topic       string `json:"topic" jsonschema:"тема одним-тремя словами"`
	Description string `json:"description" jsonschema:"одна строка до 150 знаков: сам факт или правило"`
	Body        string `json:"body,omitempty" jsonschema:"подробности и почему так"`
}

// addMemoryTools registers memory_find and memory_propose over m.
func addMemoryTools(s *mcp.Server, j journal, m MemoryAgent) {
	addTool(s, j, &mcp.Tool{
		Name: "memory_find",
		Description: "Память владельца: правила и факты, которые он просил помнить. Ищет по смыслу, " +
			"запасным путем по тексту. Правила из горячего слоя ты уже получил в начале сессии; " +
			"здесь ищи факты, когда тема похожа на записанную. Поле status объясняет переход на текст и пустую выдачу. " +
			"Пометка stale_vector означает, что совпадение оценено по прежнему тексту записи.",
	}, func(in memoryFindArgs) []string {
		if in.Query == "" {
			return nil
		}
		return []string{in.Query}
	}, func(in memoryFindArgs) (map[string]any, error) {
		res, err := m.Find(in.Query, in.Limit)
		if err != nil {
			return nil, errMemoryUnavailable
		}
		if res.Hits == nil {
			res.Hits = []MemoryHit{}
		}
		status := map[string]any{
			"empty":           res.Status.Empty,
			"missing_vectors": res.Status.MissingVectors,
			"stale_vectors":   res.Status.StaleVectors,
		}
		if res.Status.FallbackReason != "" {
			status["fallback_reason"] = res.Status.FallbackReason
		}
		return map[string]any{
			"found": len(res.Hits), "via": res.Via, "notes": res.Hits, "trust": trustView(m), "status": status,
		}, nil
	})

	addTool(s, j, &mcp.Tool{
		Name: "memory_propose",
		Description: "Предложить владельцу запомнить правило или факт. Предложение ждет его решения в " +
			"очереди; в память оно само не попадает и в твои следующие сессии не пойдет, пока он " +
			"не одобрит. Предлагай только то, что он сказал или подтвердил, а не свои догадки.",
	}, func(in memoryProposeArgs) []string { return []string{in.Name} }, // тело в журнал вызовов не идет
		func(in memoryProposeArgs) (map[string]any, error) {
			t, terr := m.Trust()
			tv := trustBlock(t, terr)
			// Закрыто при «не доверяю» и когда здоровье не прочиталось: непроверенное не безопасно.
			if tv["mode"] == "bad" || tv["mode"] == "unknown" {
				return nil, errors.New(proposalsPausedText)
			}
			if t.QueueFull {
				return nil, errors.New(queueFullText)
			}
			if err := m.Propose(in.Name, in.Topic, in.Description, in.Body); err != nil {
				if errors.Is(err, domain.ErrInvalidNote) {
					return nil, err // текст ошибки собран доменом и путей не содержит
				}
				return nil, errMemoryUnavailable
			}
			return map[string]any{"status": "ждет решения владельца", "name": in.Name, "trust": tv}, nil
		})
}
