package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/daniil/kb-engine/desktop/internal/ozonhandoff"
	"github.com/daniil/kb-engine/internal/adapter/desktopconfig"
	"github.com/daniil/kb-engine/internal/adapter/kbserver"
	"github.com/daniil/kb-engine/internal/adapter/marketledger"
	"github.com/daniil/kb-engine/internal/usecase/chat"
	"github.com/daniil/kb-engine/internal/usecase/machines"
	"github.com/daniil/kb-engine/internal/usecase/portrait"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// fileChecker is the part of the file index the app needs: the same trust
// boundary the API uses, so a path the index would refuse is not opened
// either. Check, а не Read: ради разрешения файл целиком не читается.
//
// ponytail: между проверкой и open файл можно подменить ссылкой (open
// получает путь, а не дескриптор). Потолок: нужен доступ на запись в
// индексируемую папку. Путь: открывать через NSWorkspace по дескриптору.
type fileChecker interface {
	Check(path string) error
}

// App is bound into the window: its exported methods are callable from the
// page as window.go.main.App.<Method>.
type App struct {
	comparison   comparisonDesk
	chatImages   chatImageGate
	firstLaunch  bool
	marketLedger *marketledger.Desk
	update       *updateDesk // обновление окна по нажатию (update.go, #651)
	ctx          context.Context
	files        fileChecker
	settings     *folderSettings
	listen       *dictation  // диктовка в поле чата (listen.go)
	voice        *speaker    // голос ответа в разговоре без рук (speak.go)
	google       *googleDesk // подключения Google (googleconn.go)
	index        *indexer
	chat         *chatDesk // nil — чата нет (тесты без него)
	access       *accessDesk
	memory       *memoryDesk
	browser      *browserDesk // кнопки вкладки «Браузер»
	filePreviews filePreviewStore
	storage      *storageDesk  // экран «Хранилище» (storage.go); nil — тесты без него
	versions     *versionsDesk // вкладка «Артефакты» (versions.go); nil — тесты без него
	ozonPreview  ozonhandoff.Inbox
	ozonTelegram *ozonTelegramDesk
	nicheLoad    onlyLatest // загрузка ниш MPStats: новая отменяет прежнюю (markets_mpstats.go)
	run          func(name string, args ...string) error
}

func newApp(files fileChecker, settings *folderSettings, index *indexer) *App {
	return &App{files: files, settings: settings, index: index, run: func(name string, args ...string) error {
		return command(name, args...).Run()
	}}
}

// Sources returns the sources in priority order with their state and counts.
// Открытие экрана заодно возвращает в индекс папки, что снова доступны, не
// дожидаясь плановой пересборки.
func (a *App) Sources() sourcesView {
	a.settings.reconcile()
	return a.settings.GetSources()
}

// SetSources validates and saves the sources, then reindexes in the background.
func (a *App) SetSources(list []desktopconfig.Source, exclude []string, tokens map[string]string) error {
	return a.settings.SetSources(list, exclude, tokens)
}

// Modules returns the window modules with whether each is on.
func (a *App) Modules() []desktopconfig.Module { return a.settings.Modules() }

// SetModules saves which modules are on.
func (a *App) SetModules(list []desktopconfig.Module) error { return a.settings.SetModules(list) }

// SetModuleServer saves where the module takes its data (финансы: сервер или этот Mac).
func (a *App) SetModuleServer(id desktopconfig.ModuleID, server string) error {
	return a.settings.SetModuleServer(id, server)
}

// Tabs returns the search tabs after «Все».
func (a *App) Tabs() []desktopconfig.Tab { return a.settings.Tabs() }

// SetTabs saves the search tabs.
func (a *App) SetTabs(list []desktopconfig.Tab) error { return a.settings.SetTabs(list) }

// Accents returns the window's look: режим и свой набор человека.
func (a *App) Accents() desktopconfig.Accents { return a.settings.Accents() }

// SetAccents saves the window's look.
func (a *App) SetAccents(look desktopconfig.Accents) error { return a.settings.SetAccents(look) }

// NewSourceID returns an id for a source the person is adding: к id сервера
// привязан токен, и он нужен странице до сохранения списка.
func (a *App) NewSourceID(kind string) string { return desktopconfig.NewID(desktopconfig.Kind(kind)) }

// ServerStates returns the live state of the server sources; панель зовет его
// после того, как нарисовала список.
func (a *App) ServerStates() []sourceRow { return a.settings.ServerStates() }

// StorageItems returns the «Хранилище» rows with current sizes.
func (a *App) StorageItems() []storageItem {
	if a.storage == nil {
		return nil
	}
	return a.storage.Items()
}

// Versions returns the document families for the «Артефакты» tab.
func (a *App) Versions(q string, fresh bool) ([]familyView, error) {
	if a.versions == nil {
		return []familyView{}, nil
	}
	return a.versions.Families(a.ctx, q, fresh)
}

// StorageClear wipes one «Хранилище» item; подтверждение человека — в окне.
func (a *App) StorageClear(id string) error {
	if a.storage == nil {
		return errors.New("хранилище недоступно")
	}
	return a.storage.Clear(id)
}

// CheckServer is the «Проверить» button of the server form.
func (a *App) CheckServer(id, url, token string) (kbserver.Info, error) {
	return a.settings.CheckServer(id, url, token)
}

// Problems returns what the sources cannot do now, with the reason and what
// to do. fresh — опросить серверы, как ServerStates (≤ probeTimeout, Связка
// ключей): открытие панели и сохранение. Без fresh — последний известный
// ответ: строка статуса обновляется каждые 30 с и не ходит ни в сеть, ни в
// Связку (ревью #457).
func (a *App) Problems(fresh bool) problemsView {
	rows := a.settings.GetSources().Sources
	servers := a.settings.cachedServerStates()
	if fresh {
		servers = a.settings.ServerStates()
	}
	live := map[string]sourceRow{}
	for _, r := range servers {
		live[r.ID] = r
	}
	for i, r := range rows {
		if s, ok := live[r.ID]; ok {
			rows[i] = s
		}
	}
	st := a.index.Status()
	st.Unrecognized, st.UnrecognizedCount = a.index.unrecognizedRows()
	return collectProblems(rows, st, a.settings.home)
}

// ChatSettings returns the chat model settings, без ключа.
func (a *App) ChatSettings() chatSettingsView { return a.chat.Settings() }

// SetChatSettings saves the chat model; key — новый ключ, пусто — прежний.
// Разрешения телефону страница не показывает и не правит: они остаются прежними
// (меняются переключателем «телефону» у модели, #657).
func (a *App) SetChatSettings(c desktopconfig.Chat, key string) error {
	f := a.chat.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	c.PhoneModels = f.cfg.Chat.PhoneModels
	c.SecondModel = f.cfg.Chat.SecondModel
	return a.chat.saveChatLocked(c, key)
}

// ChatModels returns the quick picker list under the chat field (#584).
func (a *App) ChatModels() (modelsView, error) { return a.chat.Models() }

// SetChatFavorite updates the literal ID in the active profile.
func (a *App) SetChatFavorite(scope, id string, on bool) error {
	return a.chat.setFavorite(scope, id, on)
}

// ChooseChatModel rejects picks made against a previous connection.
func (a *App) ChooseChatModel(scope, id string) error {
	if scope == "" {
		return errPickerChanged
	}
	return a.chat.chooseModel(scope, id)
}

// SetChatModel switches the chat model from the quick picker; остальное не трогает.
func (a *App) SetChatModel(model string) error { return a.chat.SetModel(model) }

// SetChatPhoneModel allows or forbids a model to the phone (#657).
func (a *App) SetChatPhoneModel(model string, allow bool) error {
	return a.chat.SetPhoneModel(model, allow)
}

// SetChatSecondModel sets the secondary chat model; "" — одна модель (#678).
func (a *App) SetChatSecondModel(model string) error { return a.chat.SetSecondModel(model) }

// ChatHint advises a model for the question being typed (#678).
func (a *App) ChatHint(question string, files int) hintView { return a.chat.Hint(question, files) }

// BrowserState returns the Browser tab's controls: установленные браузеры, выбор и работает ли сервер.
func (a *App) BrowserState() browserView { return a.browser.View() }

// BrowserChoose saves the browser for the next start; пусто — «Автоматически».
func (a *App) BrowserChoose(path string) error { return a.browser.Choose(path) }

// BrowserStart launches the browser server (kbengine browser serve) with the chosen browser.
func (a *App) BrowserStart() error { return a.browser.Start() }

// BrowserStop stops the browser server this window started.
func (a *App) BrowserStop() error { return a.browser.Stop() }

// AccessOpen asks Touch ID to open the access container (#494).
func (a *App) AccessOpen() error { return a.access.Open() }

// AccessClose locks the access container.
func (a *App) AccessClose() { a.access.Close() }

// AccessList returns the access cards with every word of q — без паролей.
func (a *App) AccessList(q string) ([]accessView, error) { return a.access.List(q) }

// AccessAdd stores an access card and its password.
func (a *App) AccessAdd(in accessIn, password string) error { return a.access.Add(in, password) }

// AccessReveal returns a password after Touch ID.
func (a *App) AccessReveal(id string) (string, error) { return a.access.Reveal(id) }

// AccessUpdate changes an access card (and its password, if given) after Touch ID.
func (a *App) AccessUpdate(id string, in accessIn, password string) error {
	return a.access.Update(id, in, password)
}

// AccessDelete removes an access after Touch ID.
func (a *App) AccessDelete(id string) error { return a.access.Delete(id) }

// AccessCopy puts a password on the clipboard after Touch ID.
func (a *App) AccessCopy(id string) error { return a.access.Copy(id) }

// MachineList returns the machines with every word of q — без паролей, только в открытом хранилище (#549).
func (a *App) MachineList(q string) ([]machineView, error) { return a.access.Machines(q) }

// MachineAdd stores a machine and, for a password sign-in, its password.
func (a *App) MachineAdd(in machineIn, password string) error {
	return a.access.AddMachine(in, password)
}

// MachineUpdate changes a machine (and its password, if given).
func (a *App) MachineUpdate(id string, in machineIn, password string) error {
	return a.access.UpdateMachine(id, in, password)
}

// MachineDelete removes a machine after Touch ID.
func (a *App) MachineDelete(id string) error { return a.access.DeleteMachine(id) }

// MachineReveal returns a machine password after Touch ID.
func (a *App) MachineReveal(id string) (string, error) { return a.access.RevealMachinePassword(id) }

// MachineCopy puts a machine password on the clipboard after Touch ID.
func (a *App) MachineCopy(id string) error { return a.access.CopyMachinePassword(id) }

// MachineScanPlan returns what a machine scan will run, step by step.
func (a *App) MachineScanPlan() []string { return a.access.MachineScanPlan() }

// MachineScan reads the projects lying on a machine over ssh (read-only).
func (a *App) MachineScan(id string) ([]machines.Found, error) { return a.access.MachineScan(id) }

// Stats returns the model-call statistics of the last days (экран «Статистика»).
func (a *App) Stats(days int) (statsView, error) { return a.chat.Stats(days) }

// StatsMoney returns the spend of the current month (экран «Деньги», #493).
func (a *App) StatsMoney() (moneyView, error) { return a.chat.StatsMoney() }

// SetModelPrice sets a model's own price per million tokens; пустые — цена шлюза.
func (a *App) SetModelPrice(model, in, out string) error { return a.chat.SetModelPrice(model, in, out) }

// SetSpendLimit sets the monthly spend limit in dollars; пусто — без лимита.
func (a *App) SetSpendLimit(usd string) error { return a.chat.SetSpendLimit(usd) }

// Portrait returns «Что DVK помнит обо мне» (#479).
func (a *App) Portrait() (portraitView, error) { return a.chat.Portrait() }

// PortraitAdd adds a fact typed by the person.
func (a *App) PortraitAdd(section, text string) error { return a.chat.PortraitAdd(section, text) }

// PortraitRestore puts a forgotten fact back as it was.
func (a *App) PortraitRestore(f factView) error { return a.chat.PortraitRestore(f) }

// PortraitEdit changes a fact text.
func (a *App) PortraitEdit(id, text string) error { return a.chat.PortraitEdit(id, text) }

// PortraitRemove forgets a fact.
func (a *App) PortraitRemove(id string) error { return a.chat.PortraitRemove(id) }

// PortraitDecide decides a fact waiting for approval (карточка «Запомнить о
// Вас?» окна): уже решенный, например телефоном, — «уже решен», окно его не тронет.
func (a *App) PortraitDecide(id string, yes bool, text string) error {
	return a.chat.PortraitDecide(context.Background(), id, yes, text)
}

// PortraitApprove lets a fact into the chat; text — правка перед одобрением.
func (a *App) PortraitApprove(id, text string) error { return a.chat.PortraitApprove(id, text) }

// PortraitCompress asks the model for a shorter portrait.
func (a *App) PortraitCompress() (compressionView, error) { return a.chat.PortraitCompress() }

// PortraitApplyCompressed replaces the approved facts with the accepted proposal.
func (a *App) PortraitApplyCompressed(c compressionView) error {
	return a.chat.PortraitApplyCompressed(c)
}

// PickPortraitDir opens the folder chooser for the portrait; "" — отмена.
func (a *App) PickPortraitDir() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:                "Папка портрета «Что DVK помнит обо мне»",
		CanCreateDirectories: true,
	})
}

// Chats lists the chats, newest first.
func (a *App) Chats() ([]chatSummary, error) { return a.chat.List() }

// RenameChat gives chat id the title the person typed.
func (a *App) RenameChat(id, title string) error { return a.chat.RenameChat(id, title) }

// ChatComposer restores only the draft and attachment metadata for this chat.
func (a *App) ChatComposer(id string) (chatComposerDraft, error) { return a.chat.composerDraft(id) }

// SaveChatComposer commits the question and its attachment list together.
func (a *App) SaveChatComposer(id string, draft chatComposerDraft) error {
	return a.chat.saveComposerDraft(id, draft)
}

// ChatDraft returns the unsent text of chat id ("" — новый чат) saved before.
func (a *App) ChatDraft(id string) (string, error) { return a.chat.Draft(id) }

// SaveChatDraft keeps the unsent text of chat id; пустой текст черновик снимает.
func (a *App) SaveChatDraft(id, text string) error { return a.chat.SaveDraft(id, text) }

// Chat returns one chat with its messages and documents.
func (a *App) Chat(id string) (chatRecord, error) { return a.chat.Get(id) }

// Ask answers a question: чат, вопрос, приложенное и источники этого чата.
func (a *App) Ask(r askReq) (chatRecord, error) { return a.chat.Ask(r) }

// CompressChat folds the old part of a chat into a summary (#539).
func (a *App) CompressChat(id string) (chatRecord, error) { return a.chat.CompressChat(id) }

// MemoryState returns the memory screen: слои, очередь, журнал, нарушения (ADR-0008).
func (a *App) MemoryState() (memoryView, error) { return a.memory.State() }

// MemoryInit creates the memory skeleton.
func (a *App) MemoryInit() error { return a.memory.Init() }

// MemoryApprove moves a queued note to "cold" or "hot".
func (a *App) MemoryApprove(name, to string) error { return a.memory.Approve(name, to) }

// MemoryReject archives a queued note to the journal.
func (a *App) MemoryReject(name string) error { return a.memory.Reject(name) }

// MemorySetHotLimit saves the ceiling of the hot layer in characters.
func (a *App) MemorySetHotLimit(n int) error { return a.memory.SetHotLimit(n) }

// MemorySeal accepts the current HOT.md after a change made outside the window and
// kbengine; по Touch ID.
func (a *App) MemorySeal() error { return a.memory.Seal() }

// MemoryReview records an inspection of the memory (по Touch ID).
func (a *App) MemoryReview() error { return a.memory.Review() }

// MemoryConfirmRule records that the person keeps a rule of the hot layer (по Touch ID).
func (a *App) MemoryConfirmRule(text string) error { return a.memory.ConfirmRule(text) }

// MemoryConfirmRules records that the person keeps several rules (один Touch ID).
func (a *App) MemoryConfirmRules(texts []string) error { return a.memory.ConfirmRules(texts) }

// MemoryIndex rebuilds the vector index of the cold layer through the local Ollama.
func (a *App) MemoryIndex() (indexReport, error) { return a.memory.Index() }

// MemoryTopics rebuilds the topic list of the hot layer.
func (a *App) MemoryTopics() (bool, error) { return a.memory.Topics() }

// MemoryWho rewrites the «Кто я» block of the hot layer from the approved facts of
// the portrait (папка или kb-сервер — как выбрано в «Чат и модель»).
func (a *App) MemoryWho() (bool, error) {
	if a.chat == nil {
		return false, errNoPortraitDir
	}
	return a.memory.Who(portraitText(func() (string, error) {
		var text string
		err := a.chat.withPortrait(nil, func(s *portrait.Service) error {
			p, err := s.Portrait(context.Background())
			text = portrait.Text(p.Approved())
			return err
		})
		return text, portraitErr(err)
	}))
}

// Connections lists the window's accesses (раздел «Подключения»).
func (a *App) Connections() []connRow { return a.settings.Connections() }

// MailPairPhone pairs a phone with the kb server's mailbox (#622): QR без
// токена и ключа текстом.
func (a *App) MailPairPhone(id string) (phonePairing, error) { return a.settings.MailPairPhone(id) }

// MailCopyPhoneLink writes the link for the open QR directly to the system clipboard.
func (a *App) MailCopyPhoneLink(id, device string) error {
	return a.settings.copyPhoneLink(id, device, func(link string) error {
		return runtime.ClipboardSetText(a.ctx, link)
	})
}

// MailDiscardPhoneLink removes the copyable link for a QR that left the panel.
func (a *App) MailDiscardPhoneLink(id, device string) { a.settings.discardPhoneLink(id, device) }

// MailPhones lists the phones paired with the kb server's mailbox.
func (a *App) MailPhones(id string) ([]phoneRow, error) { return a.settings.MailPhones(id) }

// MailRenamePhone names a phone of the kb server's mailbox.
func (a *App) MailRenamePhone(id, device, name string) error {
	return a.settings.MailRenamePhone(id, device, name)
}

// MailRevokePhone unpairs a phone from the kb server's mailbox.
func (a *App) MailRevokePhone(id, device string) error { return a.settings.MailRevokePhone(id, device) }

// StartDictation starts listening; текст приходит событием dictation. pause > 0
// — разговор без рук: тишина pause секунд кончает вопрос.
func (a *App) StartDictation(pause float64) error {
	if a.listen == nil {
		return errors.New("диктовка работает только в окне приложения")
	}
	tr, err := a.settings.listenTranscriber()
	if err != nil {
		return err
	}
	return a.listen.StartWith(pause, tr)
}

// StopDictation ends listening; итог приходит событием dictation с final.
func (a *App) StopDictation() {
	if a.listen != nil {
		a.listen.Stop()
	}
}

// Speak reads an answer aloud with the voice from the chat settings; конец
// чтения приходит событием speech.
func (a *App) Speak(text string) error {
	if a.voice == nil {
		return errors.New("голос работает только в окне приложения")
	}
	c := a.chat.config()
	voice := c.Voice
	// Акцент на Маке: английский ответ читает английский голос нужного произношения.
	if !isCloudVoice(voice) {
		if lang := speechLang(speakable(text), c.Accent); lang != "" {
			if v := englishVoice(lang); v != "" {
				voice = v
			}
		}
	}
	return a.voice.Speak(voice, text)
}

// Voices lists the Russian voices of this Mac for the settings.
func (a *App) Voices() []string { return russianVoices() }

// CloudVoices lists the cloud voices for the settings (#478).
func (a *App) CloudVoices() []voiceOption {
	options := make([]voiceOption, 0, len(cloudVoices))
	for _, v := range cloudVoices {
		kind, _, _ := strings.Cut(v.ID, ":")
		options = append(options, voiceOption{cloudVoice: v, Model: ttsModel[kind]})
	}
	return options
}

type voiceOption struct {
	cloudVoice
	Model string `json:"model"`
}

// PreviewVoice says a sample phrase with voice for the settings (#478).
func (a *App) PreviewVoice(voice string) error {
	if a.voice == nil {
		return errors.New("голос работает только в окне приложения")
	}
	return previewVoice(a.voice, russianVoices, voice)
}

// OpenVoiceSettings opens the macOS pane where Premium and Enhanced voices
// are downloaded.
func (a *App) OpenVoiceSettings() error { return voiceSettingsCommand().Run() }

// ListenStatus says whether dictation works here and without the network.
func (a *App) ListenStatus() listenStatus {
	if a.listen == nil {
		return listenStatus{}
	}
	return a.listen.Check()
}

// StopSpeaking interrupts the reading.
func (a *App) StopSpeaking() {
	if a.voice != nil {
		a.voice.Stop()
	}
}

// ConnectGoogle signs in to Google with the person's OAuth client: окно
// открывает страницу согласия в браузере и ждет ответа до 5 минут.
func (a *App) ConnectGoogle(clientID, secret string) (connRow, error) {
	if a.google == nil || a.google.open == nil {
		return connRow{}, errors.New("подключение Google — в окне приложения")
	}
	return a.google.Connect(clientID, secret)
}

// AddSpeechConnection saves a speech recognition server (whisper и т. п.).
func (a *App) AddSpeechConnection(name, url, model, key string) (connRow, error) {
	return a.settings.AddSpeech(name, url, model, key)
}

// AddOzonConnection saves an Ozon cabinet: Client-Id и ключ Seller API.
func (a *App) AddOzonConnection(name, clientID, key string, share bool) (connRow, error) {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	return a.addOzonConnection(ctx, liveEndpoints(), name, clientID, key, share)
}

// SetOzonShare allows or forbids the chat model the cabinet's numbers.
func (a *App) SetOzonShare(id string, on bool) error { return a.settings.SetOzonShare(id, on) }

// SetConnectionEnabled turns a connection of the window on or off.
func (a *App) SetConnectionEnabled(id string, on bool) error { return a.google.SetEnabled(id, on) }

// RemoveConnection deletes a connection and its secrets.
func (a *App) RemoveConnection(id string) error { return a.google.Remove(id) }

// MountShare connects a network folder now (smb://… или afp://…) and returns
// its path in /Volumes: macOS спросит пароль и запомнит его в Связке ключей.
func (a *App) MountShare(addr string) (string, error) {
	vol := desktopconfig.ShareVolume(addr)
	if vol == "" {
		return "", errors.New("адрес сетевой папки — smb://сервер/папка, afp://… или https://… (WebDAV, Яндекс Диск), без пароля в адресе")
	}
	if err := mountShareCmd(addr); err != nil {
		return "", fmt.Errorf("сетевая папка не подключилась: %w", err)
	}
	p, ok := mountedVolume(addr, vol, systemMounts())
	if !ok {
		return "", fmt.Errorf("шара подключена, но не найдена в /Volumes (имя %s занято другим диском или папки нет) — проверьте адрес", vol)
	}
	return p, nil
}

// PickChatFile asks for a file to attach to the question; "" — передумали.
func (a *App) PickChatFile() (string, error) {
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "Приложить к вопросу"})
}

// ChatFind searches the chat's sources for a document to attach.
func (a *App) ChatFind(q string) ([]chatDoc, error) { return a.chat.Find(q) }

// DeleteChat moves a chat to the trash.
func (a *App) DeleteChat(id string) error { return a.chat.Delete(id) }

// ChatTrash lists deleted chats (неделя в корзине).
func (a *App) ChatTrash() ([]chatSummary, error) { return a.chat.Trash() }

// RestoreChat returns a deleted chat to the list.
func (a *App) RestoreChat(id string) error { return a.chat.Restore(id) }

// IndexStatus reports whether a build is running and how the last one went.
func (a *App) IndexStatus() indexStatus { return a.index.Status() }

// PickFolder opens the system folder chooser — the same one as when attaching
// files — and returns the chosen path, or "" if the person cancelled.
func (a *App) PickFolder() (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:                "Папка для поиска",
		CanCreateDirectories: false,
	})
}

// TakeOzonAnalogPreview consumes a pending SKU from the native launcher.
func (a *App) TakeOzonAnalogPreview() string { return a.ozonPreview.Take() }

// TakeOzonHandoff consumes an Ozon preview or summary link from the native launcher.
func (a *App) TakeOzonHandoff() ozonhandoff.Link { return a.ozonPreview.TakeLink() }

// MarketsOzonTelegramSummary opens the locally stored source data for a Telegram summary.
func (a *App) MarketsOzonTelegramSummary(ref string) (desktopconfig.OzonTelegramSummary, error) {
	if a.ozonTelegram == nil {
		return desktopconfig.OzonTelegramSummary{}, errOzonTelegramSummaryUnavailable
	}
	return a.ozonTelegram.summary(ref)
}

func (a *App) startup(ctx, workerCtx context.Context) {
	a.ctx = ctx
	if a.update != nil { // проверка выпуска при запуске и по таймеру (#651)
		tick := time.NewTicker(updateEvery)
		go func() {
			defer tick.Stop()
			emit := func(s updateState) { runtime.EventsEmit(ctx, "update:state", s) }
			a.update.emit = emit
			watchUpdates(ctx, a.update, tick.C, emit)
		}()
	}
	// Кусок уходит странице весь (она перерисовывает текст целиком), поэтому
	// не чаще раза в 50 мс. Устаревший кусок после ответа прийти не может:
	// событие и ответ Ask идут в одну очередь главного потока (ExecJS →
	// dispatch_async), куски показаны до возврата Ask — значит, раньше ответа.
	if a.chat != nil {
		a.chat.show = everyAtMost(50*time.Millisecond, time.Now, func(text string) { runtime.EventsEmit(ctx, "chat:delta", text) })
		a.chat.step = func(u chat.Use) { runtime.EventsEmit(ctx, "chat:step", u) }
		a.chat.memoryNew = func(n portraitNews) { runtime.EventsEmit(ctx, "portrait:new", n) }
		a.chat.versionNew = func(p iterationView) { runtime.EventsEmit(ctx, "versions:proposal", p) }
	}
	if a.listen != nil {
		a.listen.emit = func(ev listenEvent) { runtime.EventsEmit(ctx, "dictation", ev) }
	}
	if a.voice != nil {
		a.voice.done = func() { runtime.EventsEmit(ctx, "speech") }
	}
	if a.google != nil {
		a.google.open = func(u string) { runtime.BrowserOpenURL(ctx, u) }
	}
	// Работник ящика (#622): отвечает телефону, пока окно открыто.
	if a.chat != nil && a.settings != nil {
		w := newMailWorker(a.settings, chatAsker(a.chat), filepath.Dir(a.settings.path))
		w.ozonSummary = a.preparePhoneOzonSummary
		w.useChat(a.chat)
		w.useVoice(a.listen)
		w.changed = func(chat string) { runtime.EventsEmit(ctx, "chats:changed", chat) }
		w.turn = func(t phoneTurn) { runtime.EventsEmit(ctx, "phone:turn", t) }
		// «Запомнить о Вас?» и на телефоне (#647): найденное в ответе — и странице,
		// и в очередь работника; решение телефона — портретом окна.
		pageNews := a.chat.memoryNew
		a.chat.memoryNew = func(n portraitNews) { pageNews(n); w.remember(n) }
		w.memory = phoneMemory{decide: a.chat.PortraitDecide,
			decided: func(id string, yes bool) {
				runtime.EventsEmit(ctx, "portrait:decided", map[string]any{"id": id, "yes": yes})
			}}
		go w.run(workerCtx)
	}
}

// Open opens a found file in its default application.
//
// Путь приходит со страницы, то есть снаружи: прежде чем звать open, он
// проходит ту же проверку, что и чтение через API. Иначе окно открыло бы
// любой файл диска, включая .env, по одному вызову из консоли страницы.
func (a *App) Open(path string) error {
	if err := a.files.Check(path); err != nil {
		return err
	}
	return a.runArgv(openCmd(path))
}

// Reveal shows a found file in Finder (Проводнике), under the same check as Open.
func (a *App) Reveal(path string) error {
	if err := a.files.Check(path); err != nil {
		return err
	}
	return revealResult(a.runArgv(revealCmd(path)))
}

// Preview opens the file in Quick Look without waiting for the window to close.
func (a *App) Preview(path string) error {
	if err := a.files.Check(path); err != nil {
		return err
	}
	// qlmanage -p держит окно, пока его не закроют, поэтому ждем только мгновенный
	// отказ (нет программы, нет превью): он иначе остался бы молчаливой кнопкой.
	// ponytail: каждый клик — отдельный процесс qlmanage до закрытия его окна.
	// Потолок: десяток окон просмотра, если кликать не закрывая. Путь: держать
	// один процесс и убивать прежний.
	done := make(chan error, 1)
	go func() { done <- a.runArgv(previewCmd(path)) }()
	select {
	case err := <-done:
		return err
	case <-time.After(previewGrace):
		return nil
	}
}

// runArgv runs a command given as one slice: имя и аргументы из openCmd и соседей.
func (a *App) runArgv(argv []string) error { return a.run(argv[0], argv[1:]...) }

// previewGrace — сколько ждем, не упал ли просмотр сразу.
const previewGrace = 400 * time.Millisecond

var errNoVersions = errors.New("артефакты недоступны")

// VersionMark saves the note to a version of the «Артефакты» tab.
func (a *App) VersionMark(path, note string) error {
	if a.versions == nil {
		return errNoVersions
	}
	return a.versions.Mark(path, note)
}

// VersionCurrent puts or takes off the «актуальная» badge.
func (a *App) VersionCurrent(path string, on bool) error {
	if a.versions == nil {
		return errNoVersions
	}
	return a.versions.SetCurrent(path, on)
}

// VersionCompare returns two versions side by side.
func (a *App) VersionCompare(older, newer string) (compareView, error) {
	if a.versions == nil {
		return compareView{}, errNoVersions
	}
	return a.versions.Compare(a.ctx, older, newer)
}

// VersionDescribe asks the model to describe what changed in the newer version;
// consent — человек подтвердил, что строки версий уйдут провайдеру модели.
func (a *App) VersionDescribe(older, newer string, consent bool) (string, error) {
	if a.chat == nil {
		return "", errNoVersions
	}
	return a.chat.DescribeVersion(older, newer, consent)
}

// VersionProposals returns the new iterations that the chat offered and nobody answered yet.
func (a *App) VersionProposals() []iterationView {
	if a.chat == nil {
		return []iterationView{}
	}
	return a.chat.versionProposals()
}

// SaveVersionProposal creates the offered iteration as a new document next to
// the family: description и note — то, что человек оставил после правки.
// Возвращает путь нового файла и предупреждение, если после записи что-то не удалось.
func (a *App) SaveVersionProposal(id, description, note string) (savedVersion, error) {
	if a.chat == nil {
		return savedVersion{}, errNoVersions
	}
	return a.chat.saveVersionProposal(a.ctx, id, description, note)
}

// DropVersionProposal discards an offered iteration; файл не создается.
func (a *App) DropVersionProposal(id string) {
	if a.chat != nil {
		a.chat.dropVersionProposal(id)
	}
}

// FirstLaunch reports whether this window created a new local profile.
func (a *App) FirstLaunch() bool { return a.firstLaunch }

// VersionConfirmExternal saves an approved description without editing the document.
func (a *App) VersionConfirmExternal(path, review, description, change string) error {
	if a.versions == nil {
		return errNoVersions
	}
	return a.versions.ConfirmExternal(a.ctx, path, review, description, change)
}

// DisconnectChatKey removes only the saved chat credential after confirmation.
func (a *App) DisconnectChatKey(address, model string) error {
	f := a.chat.settings
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cfg.Chat.WithDefaults()
	if address != c.URL || model != c.Model {
		return errors.New("настройки чата изменились, откройте их заново")
	}
	return a.chat.changeChatKeyLocked(f.cfg.Chat, func() error {
		return f.tokens.Delete(chatKeyAccount)
	})
}
