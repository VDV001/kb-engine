package main

// Работник ящика (#622, этап 3): раз в 10 с окно забирает новое из ящика
// каждого kb-сервера, к которому привязаны телефоны (есть ключ чата в Связке),
// и отвечает на вопросы телефона ходом модели — сама логика в
// usecase/mailrelay, здесь адаптеры: ящик, шифр, файл состояния, чат окна.

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/kbserver"
	"github.com/daniil/kb-engine/internal/adapter/keychain"
	"github.com/daniil/kb-engine/internal/adapter/mailcrypt"
	"github.com/daniil/kb-engine/internal/domain"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/daniil/kb-engine/internal/usecase/mailrelay"
)

// mailEvery — шаг опроса ящика: решение 15.11 (короткий опрос раз в 10 с;
// предел сервера — раз в 5 с).
const mailEvery = 10 * time.Second

// mailWorkerHTTP bounds one mailbox request: зависший запрос не держит круг.
var mailWorkerHTTP = &http.Client{Timeout: 30 * time.Second}

type askFn func(ctx context.Context, chat, question string) (string, string, error)

type mailWorker struct {
	settings    *folderSettings
	ask         askFn
	ozonSummary func(server, reference string) func() bool
	answer      answerFn             // ход модели с метками «взято»; nil — ask без меток
	find        mailrelay.Finder     // поиск с телефона; nil — отказ словами
	dir         string               // где лежат mail-<id>.json
	executor    string               // имя этого компьютера в шифрованном статусе
	changed     func(chat string)    // ответ записан в чат окна: странице перечитать список и чат
	turn        func(phoneTurn)      // ход по вопросу с телефона — странице (#646)
	memory      mailrelay.Memory     // решения телефона по «Запомнить о Вас?» (#647); nil — отказ словами
	desk        mailrelay.DeskInfo   // модель и источники окна для телефона (#647); nil — отказ словами
	hear        transcriber          // голос телефона (#648): запись → текст; nil — отказ кодом
	chats       mailrelay.ChatEditor // переименование и удаление чатов окна с телефона (#649)
	listen      *dictation           // помощник kb-listen для Apple Speech (#648)
	apple       string               // что сказал kb-listen --check: mailrelay.Hear* или ""
	appleAt     time.Time            // когда спрашивали: не чаще раза в 5 минут

	notesMu sync.Mutex
	notes   []mailrelay.Note       // «Запомнить о Вас?» для телефонов: пишет разбор ответа, забирает круг
	turns   []mailrelay.WindowTurn // ходы человека в окне для телефонов (#669)
	// keptTurns — ходы сервера, чей круг сорвался до исходящих (ревью #675).
	keptTurns map[string][]mailrelay.WindowTurn
	history   func(string) ([]mailrelay.Exchange, error) // чат окна для ящика
	quiet     func() bool                                // «новое — только в портрете»: телефону не предлагать (ревью #655)
	logf      func(string, ...any)
	creds     map[string]mailCreds // только горутина работника
}

// mailCreds is what the worker read from the keychain for a server: ключ чата
// и клиент с токеном. Связка — не каждые 10 с (два вызова security на сервер):
// заново после привязки и отвязки в этом окне (mailGen) и раз в mailCredsTTL.
type mailCreds struct {
	key    mailcrypt.Key
	client kbserver.Client
	none   bool // ключа нет: телефоны не привязаны
	gen    uint64
	at     time.Time
}

const mailCredsTTL = 5 * time.Minute

func newMailWorker(s *folderSettings, ask askFn, dir string) *mailWorker {
	return &mailWorker{settings: s, ask: ask, dir: dir, executor: mailExecutorName(), changed: func(string) {}, turn: func(phoneTurn) {}, logf: log.Printf, creds: map[string]mailCreds{}}
}

func mailExecutorName() string {
	host, err := os.Hostname()
	if err != nil {
		return "Компьютер"
	}
	name, err := domain.NewPhoneName(strings.TrimSuffix(host, ".local"))
	if err != nil {
		return "Компьютер"
	}
	return name
}

// run ticks until ctx ends; круги не перекрываются — одна горутина.
func (w *mailWorker) run(ctx context.Context) {
	t := time.NewTicker(mailEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := w.tick(ctx); err != nil {
				w.logf("mail: %v", err)
			}
		}
	}
}

// tick answers every server with paired phones; сбой одного не держит другие.
func (w *mailWorker) tick(ctx context.Context) error {
	var errs []error
	// Заметки — один раз за круг и каждому ящику целиком: свои чаты берет
	// каждый, иначе первый сервер съел бы факты чатов второго (#647).
	notes, turns := w.Take(), w.takeTurns()
	for _, id := range w.servers() {
		q, shared := w.turnsFor(id, turns), false
		err := w.tickServer(ctx, id, notes, q, func() { shared = true })
		if !shared {
			w.keepTurns(id, q)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// servers lists the enabled kb servers of the sources.
func (w *mailWorker) servers() []string {
	w.settings.mu.Lock()
	defer w.settings.mu.Unlock()
	var ids []string
	for _, s := range w.settings.cfg.WithSources().Sources {
		if s.Kind == desktopconfig.KindServer && s.Enabled {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// credsFor returns the server's key and client, из памяти, пока Связка не менялась.
func (w *mailWorker) credsFor(id string) (mailCreds, error) {
	gen := w.settings.mailGen.Load()
	if c, ok := w.creds[id]; ok && c.gen == gen && time.Since(c.at) < mailCredsTTL {
		return c, nil
	}
	c := mailCreds{gen: gen, at: time.Now()}
	stored, err := w.settings.tokens.Get(mailKeyAccount(id))
	switch {
	case errors.Is(err, keychain.ErrNotFound):
		c.none = true // телефоны не привязаны: сервер не опрашивается
		w.creds[id] = c
		return c, nil
	case err != nil:
		return c, fmt.Errorf("связка ключей: %w", err)
	}
	if c.key, err = mailcrypt.ParseKey(stored); err != nil {
		return c, fmt.Errorf("ключ чата испорчен: %w", err)
	}
	if c.client, err = w.settings.mailClient(id); err != nil {
		return c, err
	}
	if c.client.HTTP == nil {
		c.client.HTTP = mailWorkerHTTP
	}
	w.creds[id] = c
	return c, nil
}

// mailMaxText — предел текста ответа: JSON-обертка и экранирование (кавычки,
// переводы строк — до 2 байт на знак) не выводят шифротекст за предел ящика.
const mailMaxText = (mailcrypt.MaxPlain - 64) / 2

func (w *mailWorker) tickServer(ctx context.Context, id string, notes []mailrelay.Note, turns []mailrelay.WindowTurn, shared func()) error {
	c, err := w.credsFor(id)
	if err != nil || c.none {
		return err
	}
	file := &mailStateFile{path: filepath.Join(w.dir, "mail-"+url.PathEscape(id)+".json")}
	sender, err := file.sender()
	if err != nil {
		return err
	}
	keyID := c.key.ID()
	relay := mailrelay.Relay{
		Box:      mailBox{c.client},
		Crypto:   mailSeal{key: c.key, sender: sender},
		Asker:    workerAsker{w},
		Finder:   w.finder(),
		Executor: w.executor,
		Store:    file,
		KeyID:    hex.EncodeToString(keyID[:]),
		MaxText:  mailMaxText,
		// Шаги хода — не чаще раза в 3 с: телефон опрашивает раз в 10 с, а
		// предел отправки окна — раз в секунду.
		StepEvery: 3 * time.Second,
		Logf:      w.logf,
		Notifier:  mailNotify{c.client},
		Notes:     notes,
		Turns:     turns,
		Shared:    shared,
		HistoryOf: w.history,
		Memory:    w.memory,
		Desk:      w.desk,
		Files:     mailVoiceFiles{c.client},

		FindTimeout: phoneFindTimeout,
	}
	if w.ozonSummary != nil {
		relay.OzonSummary = func(reference string) func() bool { return w.ozonSummary(id, reference) }
	}
	relay.Open = mailOpener{c.key} // файлы с телефона (#650)
	if w.chats != nil {
		relay.Chats = w.chats
		if p, ok := w.chats.(mailrelay.Picker); ok { // выбор модели и источников с телефона (#657)
			relay.Picker = p
		}
	}
	if w.hear != nil { // без распознавания — отказ кодом, не интерфейс с nil внутри
		relay.Hear = phoneHearer{key: c.key, hear: w.hear}
	}
	return relay.Tick(ctx)
}

// useChat wires the worker to the window's chat: ход модели, поиск,
// «новое — только в портрете» и состояние окна для телефона. Здесь, а не в
// app.go: сборка проверяется тестом.
func (w *mailWorker) useChat(d *chatDesk) {
	w.answer = chatAnswerer(d)
	w.find = newPhoneFinder(d.find, d.openFound) // ставит useSources в main до старта окна
	w.quiet = func() bool { return d.config().MemoryQuiet }
	w.desk = phoneDesk{settings: d.settings, hear: w.hearLabel}
	// Один чат в двух местах (#649): правка с телефона — в чат окна, правка в
	// окне — заметкой телефону.
	w.chats = phoneChats{d: d, changed: func(id string) { w.changed(id) }}
	d.turned = w.shareTurn // ходы окна — телефонам (#669)
	w.history = chatHistory(d)
	prev := d.edited
	d.edited = func(id, title string, deleted bool) {
		if prev != nil {
			prev(id, title, deleted)
		}
		w.chatEdited(id, title, deleted)
	}
}

// phoneDesk tells the phone the window's state (#647): модель настроек — для
// чата без ответа, и названия источников — для галочек чата. Телефон только
// показывает, менять — в окне (решение 16.11): выбор с двух устройств требует
// явных прав.
type phoneDesk struct {
	settings *folderSettings
	hear     func() string // кто распознает голос телефона (#648); nil — голоса нет
}

// State lists what the chat searches: включенные источники, которые окно
// читает, и подключения, которые человек разрешил чату («Чату: разрешить»), —
// только когда чат их спрашивает (режим инструментов): в режиме «окно ищет»
// кабинет не спрашивается, и телефон его не называет (ревью #656).
func (d phoneDesk) State(context.Context) (mailrelay.DeskState, error) {
	d.settings.mu.Lock()
	cfg := d.settings.cfg
	d.settings.mu.Unlock()
	c := cfg.Chat.WithDefaults()
	// Модели телефона: модель окна первой, затем разрешенные «Телефону: разрешить» (#657).
	st := mailrelay.DeskState{Second: c.SecondModel, Model: c.Model, Models: append([]string{c.Model}, slices.DeleteFunc(slices.Clone(c.PhoneModels), func(m string) bool { return m == c.Model })...), Sources: phoneSources(cfg)}
	if d.hear != nil {
		st.Hear = d.hear()
	}
	return st, nil
}

// phoneSources are what a chat searches, as the phone sees them (#656, #657):
// включенные источники, которые окно читает, и подключения, разрешенные чату,
// — только когда чат их спрашивает (режим инструментов, ревью #656).
func phoneSources(cfg desktopconfig.Config) []mailrelay.DeskSource {
	out := []mailrelay.DeskSource{}
	for _, s := range cfg.WithSources().Sources {
		if s.Enabled && searched(cfg, s) {
			out = append(out, mailrelay.DeskSource{ID: s.ID, Name: sourceLabel(s)})
		}
	}
	if chatMode(cfg.Chat.WithDefaults()) != chat.ModeTools {
		return out
	}
	for _, c := range cfg.Connections {
		if name, ok := chatConnKinds[c.Kind]; ok && c.Enabled && c.Share {
			out = append(out, mailrelay.DeskSource{ID: c.ID, Name: name + " · " + cmp.Or(c.Name, name), Conn: true})
		}
	}
	return out
}

// phoneSourceIDs are the ids of phoneSources.
func phoneSourceIDs(cfg desktopconfig.Config) []string {
	var ids []string
	for _, s := range phoneSources(cfg) {
		ids = append(ids, s.ID)
	}
	return ids
}

// searched reports whether the window searches source s: вид, записанный
// более новой сборкой, хранится и не читается; папка Диска — только с
// включенным подключением Google.
func searched(cfg desktopconfig.Config, s desktopconfig.Source) bool {
	switch s.Kind {
	case desktopconfig.KindFolder, desktopconfig.KindCatalog, desktopconfig.KindServer:
		return true
	case desktopconfig.KindGDrive:
		g, ok := cfg.Connection(s.Conn)
		return ok && g.Enabled
	}
	return false
}

// chatConnKinds are the connections a chat can ask (CHAT_CONN в frontend/app.js).
var chatConnKinds = map[desktopconfig.ConnKind]string{desktopconfig.ConnOzon: "Ozon", desktopconfig.ConnMPStats: "MPStats"}

// hearLabel says who hears the phone's voice: mailrelay.Hear*; пусто — никто.
// Только то, что сработает: выключенное или чужое подключение, запрет Apple
// Speech — голоса нет (повторное ревью #660). Проверка Apple — раз в 5 минут.
func (w *mailWorker) hearLabel() string {
	if w.hear == nil {
		return ""
	}
	w.settings.mu.Lock()
	cfg := w.settings.cfg
	w.settings.mu.Unlock()
	id := cfg.Chat.Listen
	switch {
	case id != "" && cloudListen[id] != "":
		return mailrelay.HearCloud
	case id != "":
		c, ok := cfg.Connection(id)
		if !ok || !c.Enabled || c.Kind != desktopconfig.ConnSpeech {
			return ""
		}
		return mailrelay.HearServer
	}
	return w.appleLabel()
}

// appleLabel asks kb-listen --check, не чаще раза в 5 минут: Apple Speech
// без разрешения или недоступный — голоса нет.
func (w *mailWorker) appleLabel() string {
	if goruntime.GOOS != "darwin" || w.listen == nil || w.listen.bin == "" {
		return ""
	}
	if time.Since(w.appleAt) > 5*time.Minute {
		st := w.listen.Check()
		w.apple, w.appleAt = "", time.Now()
		switch {
		case st.Auth != "authorized" || !st.Available:
		case st.OnDevice:
			w.apple = mailrelay.HearDevice
		default:
			w.apple = mailrelay.HearApple
		}
	}
	return w.apple
}

// useVoice wires the phone's voice (#648): распознает то, что выбрано в «Чат и
// модель → Слушает»; Apple Speech — помощником kb-listen --file, только на Маке.
func (w *mailWorker) useVoice(listen *dictation) {
	w.listen, w.appleAt = listen, time.Time{}
	// Запись, оставленная упавшим окном, — расшифрованная речь: убрать до
	// первого круга (ревью безопасности #660).
	dir := cmp.Or(listen.tmpDir, os.TempDir())
	for _, pat := range []string{"kb-phone-*.wav", "kb-listen-*.wav"} {
		old, _ := filepath.Glob(filepath.Join(dir, pat))
		for _, f := range old {
			// Свежая — запись другого окна (отладочная сборка рядом): не трогать.
			if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) > 10*time.Minute {
				_ = os.Remove(f)
			}
		}
	}
	w.hear = func(ctx context.Context, wav []byte) (string, error) {
		tr, err := w.settings.listenTranscriber()
		switch {
		case err != nil:
			return "", err
		case tr != nil:
			return tr(ctx, wav)
		case goruntime.GOOS != "darwin" || listen == nil:
			return "", errors.New("компьютер не слышит телефон: выберите распознавание в «Чат и модель → Слушает»")
		}
		return listen.TranscribeFile(ctx, wav)
	}
}

// mailVoiceFiles is the server's mailbox files for the relay (#648).
type mailVoiceFiles struct{ c kbserver.Client }

func (f mailVoiceFiles) Get(ctx context.Context, id string) ([]byte, error) {
	return f.c.MailFileGet(ctx, id)
}

func (f mailVoiceFiles) Delete(ctx context.Context, id string) error {
	return f.c.MailFileDelete(ctx, id)
}

// chatEdited queues the window's rename or delete for the phones (#649).
func (w *mailWorker) chatEdited(id, title string, deleted bool) {
	p := mailrelay.Payload{Kind: mailrelay.KindRename, Text: title}
	if deleted {
		p = mailrelay.Payload{Kind: mailrelay.KindDelete, Text: "chat"}
	}
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	w.notes = append(w.notes, mailrelay.Note{Chat: id, Payload: p})
}

// phoneChats renames and deletes the window's chats for the relay (#649);
// changed — странице перечитать список.
type phoneChats struct {
	d       *chatDesk
	changed func(id string)
}

func (c phoneChats) RenameChat(_ context.Context, id, title string) error {
	if err := c.d.RenameChat(id, title); err != nil {
		return err
	}
	c.changed(id)
	return nil
}

func (c phoneChats) DeleteChat(_ context.Context, id string) error {
	if err := c.d.Delete(id); err != nil {
		return err
	}
	c.changed(id)
	return nil
}

// mailOpener opens the phone's file pieces with the chat key (#650).
type mailOpener struct{ key mailcrypt.Key }

func (o mailOpener) OpenFile(sealed []byte) ([]byte, error) { return mailcrypt.OpenFile(o.key, sealed) }

// phoneHearer opens the phone's recording with the chat key and hears it.
type phoneHearer struct {
	key  mailcrypt.Key
	hear transcriber
}

func (h phoneHearer) Hear(ctx context.Context, sealed []byte) (string, error) {
	wav, err := mailcrypt.OpenFile(h.key, sealed)
	if err != nil {
		return "", fmt.Errorf("запись с телефона не открылась: %w", err)
	}
	return h.hear(ctx, wav)
}

// phoneFindTimeout bounds one search or open for the phone: работник один на
// все серверы, подвисший источник или огромный PDF не держат его круг.
const phoneFindTimeout = time.Minute

// finder is the phone's search, или отказ словами, если окно собрано без него.
func (w *mailWorker) finder() mailrelay.Finder {
	if w.find == nil {
		return phoneSearchOff{}
	}
	return w.find
}

func (w *mailWorker) askAndTell(ctx context.Context, chat, question string) (string, string, error) {
	id, answer, err := w.ask(ctx, chat, question)
	if err == nil {
		w.changed(id)
	}
	return id, answer, err
}

// remember queues the facts found in a chat's answer for the phone (#647).
// maxPhoneFacts bounds one offer to the phone (ревью #655).
const maxPhoneFacts = 10

func (w *mailWorker) remember(n portraitNews) {
	if len(n.Facts) == 0 || w.quiet != nil && w.quiet() {
		return
	}
	facts := make([]mailrelay.Fact, 0, min(len(n.Facts), maxPhoneFacts))
	for _, f := range n.Facts[:min(len(n.Facts), maxPhoneFacts)] {
		facts = append(facts, mailrelay.Fact{ID: f.ID, Title: f.Title, Text: f.Text})
	}
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	w.notes = append(w.notes, mailrelay.Note{Chat: n.Chat, Payload: mailrelay.Payload{Kind: mailrelay.KindRemember, Facts: facts}})
}

// Take gives what the window queued for the phones and empties the queue.
func (w *mailWorker) Take() []mailrelay.Note {
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	q := w.notes
	w.notes = nil
	return q
}

// phoneMemory decides a fact from the phone with the window's portrait (#647):
// «Да» — одобрить с текстом, «Нет» — убрать; decided — странице снять свою карточку.
type phoneMemory struct {
	decide  func(ctx context.Context, id string, yes bool, text string) error
	decided func(id string, yes bool)
}

func (m phoneMemory) Decide(ctx context.Context, id string, yes bool, text string) error {
	if err := m.decide(ctx, id, yes, text); err != nil {
		return err // карточка окна остается: решение не состоялось
	}
	m.decided(id, yes)
	return nil
}

// answerFn runs a model turn and tells where the answer came from; step — ход
// модели по мере ответа (nil — без хода).
// began — чат окна, в котором пойдет ход, известен (до ответа модели, #646).
// files — приложенное телефоном (#650).
type answerFn func(ctx context.Context, chat, question string, files []mailrelay.File, began func(id string), step func(chat.Use)) (mailrelay.Answer, error)

// phoneTurn is what the window page hears about a phone's question (#646):
// начало хода, шаг или конец; Chat — чат окна.
type phoneTurn struct {
	Chat     string    `json:"chat"`
	Question string    `json:"question,omitempty"`
	Step     *chat.Use `json:"step,omitempty"`
	Done     bool      `json:"done,omitempty"`
}

// workerAsker is the relay's model: с метками «взято», когда окно их знает.
type workerAsker struct{ w *mailWorker }

func (a workerAsker) Ask(ctx context.Context, chat, question string) (string, string, error) {
	return a.w.askAndTell(ctx, chat, question)
}

// AskStepped is AskSourced with the turn's steps for the phone (#622); step
// nil — без хода.
func (a workerAsker) AskStepped(ctx context.Context, id, question string, step func(mailrelay.Step)) (mailrelay.Answer, error) {
	return a.AskAttached(ctx, id, question, nil, step)
}

// AskAttached is AskStepped with the phone's files (#650).
func (a workerAsker) AskAttached(ctx context.Context, id, question string, files []mailrelay.File, step func(mailrelay.Step)) (mailrelay.Answer, error) {
	if a.w.answer == nil && len(files) > 0 { // файл не выбрасывается молча (ревью #661)
		return mailrelay.Answer{}, errors.New("окно собрано без вложений с телефона")
	}
	if a.w.answer == nil {
		c, text, err := a.Ask(ctx, id, question)
		return mailrelay.Answer{Chat: c, Text: text}, err
	}
	// Странице — ход по вопросу с телефона (#646): начало с чатом окна, шаги и
	// конец, и при отказе модели — иначе «отвечает» в окне висело бы.
	turnChat := ""
	defer func() {
		if turnChat != "" {
			a.w.turn(phoneTurn{Chat: turnChat, Done: true})
		}
	}()
	began := func(c string) {
		turnChat = c
		a.w.turn(phoneTurn{Chat: c, Question: question})
	}
	each := func(u chat.Use) {
		if turnChat != "" {
			a.w.turn(phoneTurn{Chat: turnChat, Step: &u})
		}
		if step != nil {
			step(mailrelay.Step{Text: stepLabel(u)})
		}
	}
	ans, err := a.w.answer(ctx, id, question, files, began, each)
	if err == nil {
		a.w.changed(ans.Chat)
	}
	return ans, err
}

func (a workerAsker) AskSourced(ctx context.Context, id, question string) (mailrelay.Answer, error) {
	return a.AskStepped(ctx, id, question, nil)
}

// stepLabel words a step as the window shows it (useName в frontend/app.js):
// «Документы: …», «Интернет · … · вне Ваших источников», имя подключения.
func stepLabel(u chat.Use) string {
	name := u.Name
	switch u.Kind {
	case chat.UseDocs:
		name = "Документы"
	case chat.UseWeb:
		name = "Интернет · " + u.Name
	}
	if u.What != "" {
		name += ": " + u.What
	}
	if u.Kind == chat.UseWeb {
		name += " · вне Ваших источников"
	}
	return name
}

// chatAsker runs a quiet turn in the window's chat: без кусков на страницу —
// у человека может быть открыт другой чат. Чат окна удалили — новый: отказ
// чтения случается до хода модели, повтор не платный.
//
// ponytail: ход идет под общим замком чатов окна — пока модель отвечает
// телефону (до askTimeout), вопрос человека в окне ждет со своим «думаю».
// Путь апгрейда — замок на чат, а не на все чаты.
func chatAsker(d *chatDesk) askFn {
	answer := chatAnswerer(d)
	return func(ctx context.Context, chat, question string) (string, string, error) {
		a, err := answer(ctx, chat, question, nil, nil, nil)
		return a.Chat, a.Text, err
	}
}

// chatAnswerer is chatAsker with the «взято» labels of the answer (answerSources).
func chatAnswerer(d *chatDesk) answerFn {
	return func(ctx context.Context, chat, question string, files []mailrelay.File, began func(string), step func(chat.Use)) (mailrelay.Answer, error) {
		quiet := askOut{worker: true, step: step, began: began}
		if len(files) > 0 { // в чате окна вопрос назван с файлом (ревью #661)
			names := make([]string, 0, len(files))
			for _, f := range files {
				names = append(names, "📎 "+f.Name)
			}
			question = strings.Join(names, "\n") + "\n" + question
		}
		req := askReq{ID: chat, Question: question}
		for _, f := range files {
			doc, err := d.phoneDoc(ctx, f)
			if err != nil {
				return mailrelay.Answer{}, err
			}
			req.docs = append(req.docs, doc)
		}
		rec, err := d.ask(ctx, req, quiet)
		if chat != "" && errors.Is(err, fs.ErrNotExist) {
			req.ID = ""
			rec, err = d.ask(ctx, req, quiet)
		}
		if err != nil {
			return mailrelay.Answer{}, err
		}
		// Источники чата — телефону для показа (#647); пусто — все.
		a := mailrelay.Answer{Chat: rec.ID, Sources: answerSources(rec), Only: rec.Sources}
		a.Pick = &mailrelay.Pick{Model: rec.PhonePick, Only: rec.PhoneOnly} // выбор телефона, как его хранит окно (#657)
		if n := len(rec.Messages); n > 0 {
			a.Model = rec.Messages[n-1].Model // телефон подписывает ответ моделью, как окно (#685)
		}
		a.Context = (*mailrelay.ContextFill)(rec.Context) // круг контекста на телефоне (#647); та же форма
		if n := len(rec.Messages); n > 0 {
			a.Text = rec.Messages[n-1].Text
		}
		return a, nil
	}
}

// mailBox is the kb server's mailbox for the relay.
// mailNotify asks the kb-server to push the phones after an answer.
type mailNotify struct{ c kbserver.Client }

func (n mailNotify) Notify(ctx context.Context) error {
	_, err := n.c.Notify(ctx)
	return err
}

type mailBox struct{ c kbserver.Client }

func (b mailBox) Claim(ctx context.Context, seq int64) (bool, error) {
	return b.c.MailClaim(ctx, seq)
}

func (b mailBox) ClaimOzonSummary(ctx context.Context, seq int64) (bool, error) {
	return b.c.MailClaimOzonSummary(ctx, seq)
}

func (b mailBox) Since(ctx context.Context, after int64) (mailrelay.Page, error) {
	p, err := b.c.MailSince(ctx, after)
	if err != nil {
		return mailrelay.Page{}, err
	}
	out := mailrelay.Page{First: p.First, More: p.More}
	for _, m := range p.Messages {
		out.Messages = append(out.Messages, mailrelay.Message{Seq: m.Seq, Chat: m.Chat, From: domain.MailSide(m.From), At: m.At, Sealed: m.Sealed})
	}
	return out, nil
}

// Post marks a refusal for good (неверный чат, велико) as mailrelay.ErrRefused:
// такой ответ уходит из исходящих, а не затыкает ящик (ревью #635).
func (b mailBox) Post(ctx context.Context, chat string, sealed []byte) (int64, error) {
	seq, err := b.c.MailPost(ctx, chat, sealed)
	if errors.Is(err, kbserver.ErrRejected) {
		return 0, fmt.Errorf("%w: %w", mailrelay.ErrRefused, err)
	}
	return seq, err
}

// mailSeal opens with the chat key and seals as the window's sender.
type mailSeal struct {
	key    mailcrypt.Key
	sender mailcrypt.Sender
}

func (s mailSeal) Open(chat string, from domain.MailSide, sealed []byte) (mailrelay.Opened, error) {
	m, plain, err := mailcrypt.Open(s.key, chat, from, sealed)
	if err != nil {
		return mailrelay.Opened{}, err
	}
	return mailrelay.Opened{Sender: hex.EncodeToString(m.Sender[:]), Counter: m.Counter, Plain: plain}, nil
}

func (s mailSeal) Seal(chat string, counter uint64, plain []byte) ([]byte, error) {
	return mailcrypt.Seal(s.key, mailcrypt.Meta{Chat: chat, From: domain.MailDesk, Sender: s.sender, Counter: counter}, plain)
}

// mailStateFile keeps the relay state and the window's sender id per server;
// отправитель читается раз (sender), Save пишет файл, не перечитывая его.
type mailStateFile struct {
	path      string
	senderHex string
}

type mailStateDTO struct {
	Sender string          `json:"sender"` // hex 8 байт: отправитель окна в ящике
	State  mailrelay.State `json:"state"`
}

func (f *mailStateFile) read() (mailStateDTO, error) {
	var d mailStateDTO
	raw, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, fmt.Errorf("%s: %w", f.path, err)
	}
	return d, nil
}

func (f *mailStateFile) write(d mailStateDTO) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path) // целиком или никак: номер ящика не теряется наполовину
}

// sender returns the window's sender id, создавая его при первом круге.
func (f *mailStateFile) sender() (mailcrypt.Sender, error) {
	d, err := f.read()
	if err != nil {
		return mailcrypt.Sender{}, err
	}
	var s mailcrypt.Sender
	if b, err := hex.DecodeString(d.Sender); err == nil && len(b) == len(s) {
		f.senderHex = d.Sender
		return mailcrypt.Sender(b), nil
	}
	s = mailcrypt.NewSender()
	f.senderHex = hex.EncodeToString(s[:])
	d.Sender = f.senderHex
	return s, f.write(d)
}

func (f *mailStateFile) Load() (mailrelay.State, error) {
	d, err := f.read()
	return d.State, err
}

func (f *mailStateFile) Save(st mailrelay.State) error {
	return f.write(mailStateDTO{Sender: f.senderHex, State: st})
}

// windowTurn is the window's turn for the phones (#669): только последний
// обмен — историю ящик прочтет сам, если заводит чат (ревью #675).
func windowTurn(rec chatRecord) mailrelay.WindowTurn {
	t := mailrelay.WindowTurn{Chat: rec.ID, Title: rec.Title, New: rec.Phone}
	if h := exchangesOf(rec); len(h) > 0 {
		t.Last = h[len(h)-1]
	}
	return t
}

// exchangesOf is the chat's questions and answers in order.
func exchangesOf(rec chatRecord) []mailrelay.Exchange {
	var out []mailrelay.Exchange
	for i := 0; i+1 < len(rec.Messages); i += 2 {
		q, a := rec.Messages[i], rec.Messages[i+1]
		if q.Role == string(chat.RoleUser) && a.Role == string(chat.RoleAssistant) {
			out = append(out, mailrelay.Exchange{Question: q.Text, Answer: a.Text})
		}
	}
	return out
}

// shareTurn queues the window's turn for the next round (#669).
func (w *mailWorker) shareTurn(rec chatRecord) {
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	w.turns = append(w.turns, windowTurn(rec))
}

// takeTurns gives the queued window turns to the round.
func (w *mailWorker) takeTurns() []mailrelay.WindowTurn {
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	q := w.turns
	w.turns = nil
	return q
}

// chatHistory reads a window chat's exchanges for the mailbox (Relay.HistoryOf).
func chatHistory(d *chatDesk) func(string) ([]mailrelay.Exchange, error) {
	return func(id string) ([]mailrelay.Exchange, error) {
		// Без d.mu: замок держит весь ход модели (минуты), а файл чата пишется
		// атомарно (save: временный файл и rename) — читается целым.
		rec, err := d.load(id)
		if err != nil {
			return nil, err
		}
		return exchangesOf(rec), nil
	}
}

// turnsFor is server id's round: ходы, оставшиеся от его сорванного круга, и новые.
func (w *mailWorker) turnsFor(id string, fresh []mailrelay.WindowTurn) []mailrelay.WindowTurn {
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	q := append(w.keptTurns[id], fresh...)
	delete(w.keptTurns, id)
	return q
}

// keepTurns gives server id's turns back when its round failed before they
// reached the outbox (ревью #675): иначе связанный чат телефона пропустил бы ход.
func (w *mailWorker) keepTurns(id string, q []mailrelay.WindowTurn) {
	if len(q) == 0 {
		return
	}
	w.notesMu.Lock()
	defer w.notesMu.Unlock()
	if w.keptTurns == nil {
		w.keptTurns = map[string][]mailrelay.WindowTurn{}
	}
	w.keptTurns[id] = append(q, w.keptTurns[id]...)
}

// SetPick applies the phone's choice for its turns in chat id (#657): пустой
// список источников — как в окне.
func (c phoneChats) SetPick(_ context.Context, id string, p mailrelay.Pick) (mailrelay.Pick, error) {
	if err := c.d.SetPhonePick(id, p.Model, p.Only, len(p.Only) == 0); err != nil {
		return mailrelay.Pick{}, err
	}
	rec, err := c.d.load(id)
	return mailrelay.Pick{Model: rec.PhonePick, Only: rec.PhoneOnly}, err
}
