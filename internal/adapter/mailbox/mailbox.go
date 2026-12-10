// Package mailbox keeps the phone chat log of each person (#622): телефон и
// компьютер дописывают шифротекст в users/<id>/mail/log.jsonl, номер дает
// журнал. Сервер не может прочитать ни строки: ключ шифрования есть только у
// телефона и окна.
package mailbox

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/mail"
)

// DefaultKeep is how many last messages a log keeps.
const DefaultKeep = 2000

// DefaultMaxBytes is the byte budget of a log: старые строки уходят, пока журнал
// не войдет в бюджет. Без него 767 сообщений по 64 КБ упирались в предел объекта
// хранилища (64 МБ), и ящик заклинивало навсегда (ревью #630).
//
// ponytail: журнал — один объект. Опрос без нового его не скачивает (Seen,
// на S3 — 304 без тела), но опрос с новым, опрос с отставшим номером и каждая
// отправка читают журнал целиком (до 8 МБ). Потолок — длинная история при
// частых сообщениях; путь апгрейда — нарезка журнала по номерам.
const DefaultMaxBytes = 8 << 20

// DefaultPage bounds one answer of Since.
const DefaultPage = 200

// Store reads and appends the logs in Blob.
type Store struct {
	Blob     blob.Store
	Keep     int   // 0 — DefaultKeep
	MaxBytes int   // 0 — DefaultMaxBytes
	Seen     *Seen // nil — без кэша: каждый опрос читает журнал целиком
	// CheckPhone checks the current registry for an authenticated command pairing.
	CheckPhone func(context.Context, domain.UserID, domain.MailPhoneSource) (bool, error)
}

// Seen remembers the version of each log a poll has read: опрос без нового
// спрашивает хранилище «изменился ли» (ревью #630, V2). S3 отвечает 304 без
// тела; blobfs читает файл сам и экономит только разбор (blobfs.GetIfChanged).
//
// ponytail: память — на каждого, кто опрашивал, до перезапуска; потолок —
// число людей сервера, путь апгрейда — выгрузка по давности.
type Seen struct {
	mu sync.Mutex
	m  map[domain.UserID]seenLog
}

type seenLog struct {
	etag        string
	first, last int64
}

func (s *Seen) get(id domain.UserID) (seenLog, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.m[id]
	return l, ok
}

func (s *Seen) put(id domain.UserID, l seenLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[domain.UserID]seenLog{}
	}
	s.m[id] = l
}

// Page is mail.Page: First больше «после» + 1 — часть истории ушла из журнала.
type Page = mail.Page

type lineDTO struct {
	Seq    int64           `json:"seq"`
	Chat   string          `json:"chat"`
	From   string          `json:"from"`
	At     time.Time       `json:"at"`
	Sealed []byte          `json:"sealed"` // base64 в JSON
	Phone  *phoneSourceDTO `json:"phone_source,omitempty"`
}

type phoneSourceDTO struct {
	Device     string `json:"device"`
	Credential []byte `json:"credential"`
}

func (p *phoneSourceDTO) source() domain.MailPhoneSource {
	if p == nil || len(p.Credential) != sha256.Size {
		return domain.MailPhoneSource{}
	}
	return domain.MailPhoneSource{Device: p.Device, Credential: [sha256.Size]byte(p.Credential)}
}

func (s Store) commandPhoneActive(ctx context.Context, id domain.UserID, phone domain.MailPhoneSource) (bool, error) {
	if !phone.Valid() || s.CheckPhone == nil {
		return false, nil
	}
	return s.CheckPhone(ctx, id, phone)
}

func key(id domain.UserID) string { return "users/" + id.String() + "/mail/log.jsonl" }

// Append writes m under the next number and returns it with the number.
func (s Store) Append(ctx context.Context, id domain.UserID, m domain.MailMessage) (domain.MailMessage, error) {
	if m.Chat() == domain.OzonSummaryCommandChat {
		if m.From() != domain.MailPhone {
			return domain.MailMessage{}, domain.ErrMailPhoneOnly
		}
		active, err := s.commandPhoneActive(ctx, id, m.PhoneSource())
		if err != nil {
			return domain.MailMessage{}, err
		}
		if !active {
			return domain.MailMessage{}, domain.ErrMailPhoneOnly
		}
	}
	keep, budget := s.Keep, s.MaxBytes
	if keep <= 0 {
		keep = DefaultKeep
	}
	if budget <= 0 {
		budget = DefaultMaxBytes
	}
	var out domain.MailMessage
	add := func(raw []byte) ([]byte, error) {
		doc, got, err := appendLine(raw, m, keep, budget)
		out = got
		return doc, err
	}
	first, err := add(nil)
	if err != nil {
		return domain.MailMessage{}, err
	}
	_, err = s.Blob.Put(ctx, key(id), first, "") // первый раз журнала нет: создаем
	// Создан кем-то или неизвестно, легла ли запись, — перечитать и решить заново.
	if errors.Is(err, blob.ErrConflict) || errors.Is(err, blob.ErrTransient) {
		err = blob.Update(ctx, s.Blob, key(id), add)
	}
	if err != nil {
		return domain.MailMessage{}, fmt.Errorf("mailbox: append: %w", err)
	}
	return out, nil
}

// appendLine adds m to log raw and returns the new log and m with its number;
// m уже в журнале — журнал как есть: повтор после сбоя хранилища или клиента
// не дублирует, шифротекст с нонсом не повторяется (ревью #630).
func appendLine(raw []byte, m domain.MailMessage, keep, budget int) ([]byte, domain.MailMessage, error) {
	lines, err := decode(raw)
	if err != nil {
		return nil, domain.MailMessage{}, err
	}
	line := lineDTO{Chat: m.Chat(), From: string(m.From()), At: m.At().UTC(), Sealed: m.Sealed()}
	if line.Chat == domain.OzonSummaryCommandChat {
		source := m.PhoneSource()
		line.Phone = &phoneSourceDTO{Device: source.Device, Credential: source.Credential[:]}
	}
	for _, l := range lines {
		if l.sameMessage(line) {
			return raw, m.WithSeq(l.Seq), nil
		}
	}
	var last int64
	if len(lines) > 0 {
		last = lines[len(lines)-1].Seq
	}
	line.Seq = last + 1
	out := m.WithSeq(line.Seq)
	lines = append(lines, line)
	if len(lines) > keep {
		lines = lines[len(lines)-keep:]
	}
	for { // бюджет байт: старое уходит, последнее остается всегда
		doc, err := encode(lines)
		if err != nil || len(doc) <= budget || len(lines) == 1 {
			return doc, out, err
		}
		lines = lines[1:]
	}
}

func (l lineDTO) sameMessage(other lineDTO) bool {
	return l.Chat == other.Chat && l.From == other.From && bytes.Equal(l.Sealed, other.Sealed) &&
		(l.Chat != domain.OzonSummaryCommandChat || l.Phone.source() == other.Phone.source())
}

// Since returns up to limit messages after number after, по всем чатам; 0 — DefaultPage.
func (s Store) Since(ctx context.Context, id domain.UserID, after int64, limit int) (Page, error) {
	if limit <= 0 {
		limit = DefaultPage
	}
	p := Page{Messages: []domain.MailMessage{}}
	lines, first, err := s.read(ctx, id, after)
	if err != nil {
		return Page{}, err
	}
	p.First = first
	for _, l := range lines {
		if l.Seq <= after {
			continue
		}
		if len(p.Messages) == limit {
			p.More = true
			break
		}
		m, err := domain.RestoreMailMessage(l.Seq, l.Chat, domain.MailSide(l.From), l.Sealed, l.At)
		if err != nil {
			continue // строка не наша (сторона неизвестна) — не роняет ящик
		}
		p.Messages = append(p.Messages, m)
	}
	return p, nil
}

// read returns the log lines after a cache check: все прочитано и журнал не
// изменился — строк нет, хранилище тела не отдает (ревью #630, V2).
func (s Store) read(ctx context.Context, id domain.UserID, after int64) ([]lineDTO, int64, error) {
	var etag string
	var first int64
	if s.Seen != nil {
		if l, ok := s.Seen.get(id); ok && after >= l.last {
			etag, first = l.etag, l.first
		}
	}
	o, err := s.Blob.GetIfChanged(ctx, key(id), etag)
	switch {
	case errors.Is(err, blob.ErrNotModified):
		return nil, first, nil
	case errors.Is(err, blob.ErrNotFound):
		return nil, 0, nil
	case err != nil:
		return nil, 0, fmt.Errorf("mailbox: read: %w", err)
	}
	lines, err := decode(o.Data)
	if err != nil || len(lines) == 0 {
		return lines, 0, err
	}
	first = lines[0].Seq
	if s.Seen != nil {
		s.Seen.put(id, seenLog{etag: o.ETag, first: first, last: lines[len(lines)-1].Seq})
	}
	return lines, first, nil
}

func decode(raw []byte) ([]lineDTO, error) {
	var lines []lineDTO
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, 4*domain.MaxMailSealed) // base64 и поля строки
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var l lineDTO
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("mailbox: broken log line: %w", err)
		}
		lines = append(lines, l)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("mailbox: read log: %w", err)
	}
	return lines, nil
}

func encode(lines []lineDTO) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, l := range lines {
		if err := enc.Encode(l); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

// Files keeps the mailbox's file pieces (#658), каждый отдельным объектом:
// mailfiles/users/<id>/<file>. Общий префикс — под правило жизненного цикла
// бакета: забытое удаляется по сроку.
type Files struct {
	Blob blob.Store
	Del  blob.Deleter
}

func fileKey(id domain.UserID, file string) (string, error) {
	if err := domain.ValidateMailFileID(file); err != nil {
		return "", err
	}
	return "mailfiles/users/" + id.String() + "/" + file, nil
}

// Put creates the piece; тот же id второй раз — отказ, кусок не переписывается.
func (f Files) Put(ctx context.Context, id domain.UserID, file string, sealed []byte) error {
	key, err := fileKey(id, file)
	if err != nil {
		return err
	}
	if _, err := f.Blob.Put(ctx, key, sealed, ""); err != nil {
		return fmt.Errorf("mailbox: file: %w", err)
	}
	return nil
}

// Get returns the piece; нет его или он чужой — domain.ErrNoSuchMailFile.
func (f Files) Get(ctx context.Context, id domain.UserID, file string) ([]byte, error) {
	key, err := fileKey(id, file)
	if err != nil {
		return nil, err
	}
	o, err := f.Blob.Get(ctx, key)
	if errors.Is(err, blob.ErrNotFound) {
		return nil, domain.ErrNoSuchMailFile
	}
	if err != nil {
		return nil, fmt.Errorf("mailbox: file: %w", err)
	}
	return o.Data, nil
}

// Delete removes the piece; нет его — не ошибка.
func (f Files) Delete(ctx context.Context, id domain.UserID, file string) error {
	key, err := fileKey(id, file)
	if err != nil {
		return err
	}
	if err := f.Del.Delete(ctx, key); err != nil {
		return fmt.Errorf("mailbox: file: %w", err)
	}
	return nil
}
