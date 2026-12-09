// Package userauth keeps the people of a multi-tenant server and their tokens.
//
// Реестр — объект auth/users.json в том же хранилище, что и базы: имя
// человека и SHA-256 его токена. Самих токенов на сервере нет нигде: add
// отдает токен вызывающему один раз (users add пишет его в файл 0600, не в
// терминал), и украденный реестр войти не дает. Запись реестра
// условная (blob.Store.Put с ETag), поэтому два одновременных add или revoke не
// теряют друг друга.
package userauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/blob"
	"github.com/daniil/kb-engine/internal/domain"
)

// RegistryKey is where the registry lives in the store.
const RegistryKey = "auth/users.json"

// RefreshEvery is how often the server re-reads the registry: отзыв токена
// доходит до сервера не позже чем за этот срок.
//
// ponytail: отзыв доходит до минуты. Путь апгрейда — перечитывать реестр по
// событию записи (уведомления Object Storage), а не по таймеру.
const RefreshEvery = time.Minute

// MaxStale is how long a failing store may keep the last read list: дольше —
// вход закрыт всем. Иначе отзыв токена открывался бы сбоем хранилища: прежний
// список, где отозванный еще есть, жил бы весь сбой.
const MaxStale = 5 * time.Minute

// writeAttempts bounds retries of a registry write after ErrConflict.
const writeAttempts = 5

// CatalogKey is where a person's catalog lives: база каждого — под своим
// users/<id>/, с той же раскладкой, что knowledge-base на диске.
func CatalogKey(id domain.UserID) string {
	return catalogKey(id.String())
}

// LocalFinanceCatalogKey identifies the catalog used by the managed local journal.
func LocalFinanceCatalogKey() string {
	return catalogKey("personal")
}

func catalogKey(id string) string {
	return "users/" + id + "/kb/_data/catalog.json"
}

// FinanceDir returns the finance directory alongside a catalog with the standard layout.
func FinanceDir(catalog string) (string, bool) {
	dataDir := path.Dir(catalog)
	kbRoot := path.Dir(dataDir)
	if path.Base(dataDir) != "_data" || path.Base(kbRoot) != "kb" {
		return "", false
	}
	return path.Join(path.Dir(kbRoot), "fin"), true
}

type registryDTO struct {
	Users []userDTO `json:"users"`
}

type userDTO struct {
	ID          string     `json:"id"`
	TokenSHA256 string     `json:"token_sha256"`
	Device      string     `json:"device,omitempty"` // только в DevicesKey: телефон человека
	At          *time.Time `json:"at,omitempty"`     // когда выпущен телефон
}

// Add registers id and returns its token. Вызывающий сохраняет токен один раз
// в надежное место (файл 0600, Связка ключей) и не выводит в терминал, логи
// и ответы; в хранилище только хэш. Человеку сразу заводится пустая база, если ее
// еще нет: сервер не падает на первом входе, а повторный add после revoke
// возвращает доступ к прежней базе.
func Add(ctx context.Context, s blob.Store, id domain.UserID) (string, error) {
	token, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := AddToken(ctx, s, id, token); err != nil {
		return "", err
	}
	return token, nil
}

// AddToken registers id with token, выпущенным NewToken. Токен у вызывающего
// на руках и при ошибке: ответ хранилища мог потеряться после записи, и откат
// RevokeToken снимает ровно эту запись.
func AddToken(ctx context.Context, s blob.Store, id domain.UserID, token string) error {
	if _, err := s.Put(ctx, CatalogKey(id), []byte("{\"entries\":[]}\n"), ""); err != nil && !errors.Is(err, blob.ErrConflict) {
		return fmt.Errorf("userauth: empty catalog for %s: %w", id, err)
	}
	sum := sha256.Sum256([]byte(token))
	return update(ctx, s, RegistryKey, func(r *registryDTO) error {
		if slices.ContainsFunc(r.Users, func(u userDTO) bool { return u.ID == id.String() }) {
			return fmt.Errorf("%w: %s", domain.ErrUserExists, id)
		}
		r.Users = append(r.Users, userDTO{ID: id.String(), TokenSHA256: hex.EncodeToString(sum[:])})
		return nil
	})
}

// NewToken returns a fresh token: 32 случайных байта, 43 печатных символа.
func NewToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("userauth: token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// RevokeToken removes id only while its entry holds token's hash — откат
// неудачного выпуска. Вход того же человека, выданный раньше или параллельно
// другим оператором, другого хэша и остается; тогда ErrNoSuchUser.
func RevokeToken(ctx context.Context, s blob.Store, id domain.UserID, token string) error {
	sum := sha256.Sum256([]byte(token))
	mine := hex.EncodeToString(sum[:])
	return update(ctx, s, RegistryKey, func(r *registryDTO) error {
		n := len(r.Users)
		r.Users = slices.DeleteFunc(r.Users, func(u userDTO) bool { return u.ID == id.String() && u.TokenSHA256 == mine })
		if len(r.Users) == n {
			return fmt.Errorf("%w: %s with this token", domain.ErrNoSuchUser, id)
		}
		return nil
	})
}

// Revoke removes id from the registry and its phones. База человека остается в
// хранилище: отзыв закрывает вход, а не удаляет данные. Телефоны уходят вместе
// с ним: отозванного некому отвязать (ревью #630); сервер к тому же не пускает
// телефон без живого хозяина.
func Revoke(ctx context.Context, s blob.Store, id domain.UserID) error {
	var absent error // человека в реестре нет: старый или прерванный отзыв
	err := update(ctx, s, RegistryKey, func(r *registryDTO) error {
		n := len(r.Users)
		r.Users = slices.DeleteFunc(r.Users, func(u userDTO) bool { return u.ID == id.String() })
		if len(r.Users) == n {
			absent = fmt.Errorf("%w: %s", domain.ErrNoSuchUser, id)
			return errUnchanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Остальное чистится и когда в реестре человека уже нет: прежний Revoke,
	// отозвавший до чистки push, или сбой между записями оставлял телефоны,
	// push и входы навсегда, а повтор на ErrNoSuchUser выходил ни с чем.
	// Пишется только то, что изменилось: опечатка в имени не переписывает общие
	// файлы и не спорит с другими экземплярами за их версию.
	err = update(ctx, s, DevicesKey, func(r *registryDTO) error {
		n := len(r.Users)
		r.Users = slices.DeleteFunc(r.Users, func(u userDTO) bool { return u.ID == id.String() })
		if len(r.Users) == n {
			return errUnchanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Адреса push-уведомлений: после отзыва они остались бы в auth/push.json,
	// хотя телефонов у человека уже нет (#545).
	err = update(ctx, s, PushKey, func(r *pushRegistryDTO) error {
		n := len(r.Subs)
		r.Subs = slices.DeleteFunc(r.Subs, func(p pushDTO) bool { return p.ID == id.String() })
		if len(r.Subs) == n {
			return errUnchanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Входы телефонов — следом; не вышло — не беда: окно их уже не спросит, а
	// новый вход без живого телефона не пишется (ревью #652).
	_ = clearSeen(ctx, s, id, func(string) bool { return true })
	return absent
}

// update reads the registry, applies change and writes it back under the
// version it read, retrying when someone else wrote in between.
func update[T any](ctx context.Context, s blob.Store, key string, change func(*T) error) error {
	return updateKey(ctx, s, key, false, nil, change)
}

// errUnchanged from change: менять нечего, update ничего не пишет и не ошибается.
var errUnchanged = errors.New("userauth: unchanged")

// updateKey is update; check, если задан, отказывает до разбора и до записи; loose — испорченный объект читается пустым: так только
// для подсказок окну (входы телефонов), реестры токенов — строго.
func updateKey[T any](ctx context.Context, s blob.Store, key string, loose bool, check func([]byte) error, change func(*T) error) error {
	for range writeAttempts {
		var r T
		o, err := readForUpdate(ctx, s, key, loose, check, &r)
		if err != nil {
			return err
		}
		if err := change(&r); errors.Is(err, errUnchanged) {
			return nil
		} else if err != nil {
			return err
		}
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return err
		}
		_, err = s.Put(ctx, key, append(data, '\n'), o.ETag)
		if errors.Is(err, blob.ErrConflict) {
			time.Sleep(mrand.N(10 * time.Millisecond)) // разойтись с соседним писателем, а не столкнуться снова (ревью #630)
			continue
		}
		if err != nil {
			return fmt.Errorf("userauth: write registry: %w", err)
		}
		return nil
	}
	return fmt.Errorf("userauth: registry kept changing under %d attempts: %w", writeAttempts, blob.ErrConflict)
}

// readForUpdate reads the object and decodes it into r (пустой, если объекта нет). check
// видит те же байты, чей ETag уйдет в запись: между проверкой и записью файл не подменить,
// а при повторе после конфликта проверка идет заново.
func readForUpdate[T any](ctx context.Context, s blob.Store, key string, loose bool, check func([]byte) error, r *T) (blob.Object, error) {
	o, err := s.Get(ctx, key)
	switch {
	case errors.Is(err, blob.ErrNotFound):
		return o, nil
	case err != nil:
		return o, fmt.Errorf("userauth: read %s: %w", key, err)
	}
	if check != nil {
		if err := check(o.Data); err != nil {
			return o, err
		}
	}
	if err := json.Unmarshal(o.Data, r); err != nil {
		if !loose {
			return o, fmt.Errorf("userauth: registry %s: %w", key, err)
		}
		*r = *new(T)
	}
	return o, nil
}

// refreshTimeout bounds one re-read of the registry.
const refreshTimeout = 10 * time.Second

// Registry answers whose token a request carries.
type Registry struct {
	ctx   context.Context
	store blob.Store
	now   func() time.Time
	key   string // RegistryKey или DevicesKey

	mu        sync.Mutex
	checked   time.Time     // последняя попытка чтения
	lastOK    time.Time     // последнее чтение, давшее известное состояние
	refreshed chan struct{} // identity and completion of the current refresh
	etag      string
	users     []knownUser
}

type knownUser struct {
	id     domain.UserID
	sum    []byte
	device string // только в DevicesKey
}

// Option configures a Registry.
type Option func(*Registry)

// WithClock replaces time.Now (tests).
func WithClock(now func() time.Time) Option { return func(r *Registry) { r.now = now } }

// WithKey reads another registry object: DevicesKey — телефоны людей.
func WithKey(key string) Option { return func(r *Registry) { r.key = key } }

// NewRegistry reads the registry from s lazily, on the first Lookup.
func NewRegistry(ctx context.Context, s blob.Store, opts ...Option) *Registry {
	r := &Registry{ctx: ctx, store: s, now: time.Now, key: RegistryKey}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Has reports whether id is in the registry: телефон входит, только пока жив его хозяин (ревью #630).
func (r *Registry) Has(id domain.UserID) bool {
	return slices.ContainsFunc(r.current(), func(u knownUser) bool { return u.id == id })
}

// Invalidate makes the next Lookup re-read the registry: этот же процесс
// только что его изменил — привязка и отвязка телефона действуют сразу.
//
// ponytail: сбрасывается кэш только этого экземпляра; другие экземпляры
// Serverless Container узнают через RefreshEvery. Потолок — минута при
// нескольких экземплярах (сейчас один); путь апгрейда — уведомления хранилища.
func (r *Registry) Invalidate() {
	r.mu.Lock()
	r.checked, r.lastOK = time.Time{}, time.Time{}
	r.etag, r.users, r.refreshed = "", nil, nil
	r.mu.Unlock()
}

// LookupDevice returns the person of the token and, in DevicesKey, the phone.
// Хэш токена сравнивается со всеми записями за постоянное время и без раннего
// выхода: время ответа не выдает, на какой записи остановились.
func (r *Registry) LookupDevice(token string) (domain.UserID, string, bool) {
	var found knownUser
	if token == "" {
		return found.id, "", false
	}
	sum := sha256.Sum256([]byte(token))
	ok := false
	for _, u := range r.current() {
		if subtle.ConstantTimeCompare(sum[:], u.sum) == 1 {
			found, ok = u, true
		}
	}
	return found.id, found.device, ok
}

// Lookup returns the person whose token this is (LookupDevice без телефона).
func (r *Registry) Lookup(token string) (domain.UserID, bool) {
	id, _, ok := r.LookupDevice(token)
	return id, ok
}

// IsCurrent reports whether the credential still belongs to id in the last
// usable registry snapshot. It performs no storage I/O, so a caller can check
// it while holding a lock on resources tied to the registration.
func (r *Registry) IsCurrent(id domain.UserID, credential [sha256.Size]byte) bool {
	r.mu.Lock()
	users := r.fresh(r.now())
	r.mu.Unlock()

	return slices.ContainsFunc(users, func(u knownUser) bool {
		return u.id == id && subtle.ConstantTimeCompare(credential[:], u.sum) == 1
	})
}

// current returns the known users, re-reading the registry once RefreshEvery
// has passed.
//
// Перечитывает один вызов, остальные в это время отвечают по прежнему списку и
// не ждут. Битый реестр не пускает никого (закрыто, а не открыто). Сбой связи
// оставляет прежний список не дольше MaxStale, потом вход закрыт всем. Пока
// реестр ни разу не прочитан, каждый запрос пробует снова.
func (r *Registry) current() []knownUser {
	r.mu.Lock()
	now := r.now()
	due := r.lastOK.IsZero() || now.Sub(r.checked) >= RefreshEvery
	if r.refreshed != nil && r.lastOK.IsZero() {
		// Реестр еще ни разу не прочитан: ответить по пустому списку значило
		// бы отказать всем запросам холодного старта. Ждем идущее чтение.
		done := r.refreshed
		r.mu.Unlock()
		<-done
		r.mu.Lock()
		users := r.fresh(r.now())
		r.mu.Unlock()
		return users
	}
	if !due || r.refreshed != nil {
		users := r.fresh(now)
		r.mu.Unlock()
		return users
	}
	done := make(chan struct{})
	r.refreshed = done
	etag := r.etag
	r.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.ctx, refreshTimeout)
	o, err := r.store.GetIfChanged(ctx, r.key, etag)
	cancel()

	r.mu.Lock()
	defer r.mu.Unlock()
	defer close(done)
	if r.refreshed != done {
		// Invalidate detached this refresh. Its response belongs to the previous registry.
		return r.fresh(r.now())
	}
	r.refreshed, r.checked = nil, now
	switch {
	case errors.Is(err, blob.ErrNotModified):
		r.lastOK = now
	case errors.Is(err, blob.ErrNotFound):
		r.etag, r.users, r.lastOK = "", nil, now
	case err != nil:
		// lastOK не двигается: сбой длиннее MaxStale закроет вход.
	default:
		users, derr := decodeUsers(o.Data)
		if derr != nil {
			users = nil
			o.ETag = ""
		}
		r.etag, r.users, r.lastOK = o.ETag, users, now
	}
	return r.fresh(now)
}

// fresh returns the list while it is younger than MaxStale.
func (r *Registry) fresh(now time.Time) []knownUser {
	if r.lastOK.IsZero() || now.Sub(r.lastOK) > MaxStale {
		return nil
	}
	return r.users
}

func decodeUsers(data []byte) ([]knownUser, error) {
	var dto registryDTO
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&dto); err != nil {
		return nil, err
	}
	users := make([]knownUser, 0, len(dto.Users))
	for _, u := range dto.Users {
		id, err := domain.NewUserID(u.ID)
		if err != nil {
			return nil, err
		}
		sum, err := hex.DecodeString(u.TokenSHA256)
		if err != nil || len(sum) != sha256.Size {
			return nil, fmt.Errorf("userauth: %s: bad token_sha256", u.ID)
		}
		users = append(users, knownUser{id: id, sum: sum, device: u.Device})
	}
	return users, nil
}
