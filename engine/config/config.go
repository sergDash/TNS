// Package config — настройки приложения из каталога config/: каждый *.json
// в нём — раздел, а имя файла без расширения — имя раздела. Девять имён
// заняты движком и разбираются в Settings; остальные отдаются модулям как
// Section по имени модуля. Лишний файл не ошибка: это либо раздел модуля,
// либо забытый раздел, и тогда о нём сообщает точка сборки, не найдя модуля
// с таким именем. Проверка значений идёт при загрузке: пустое обязательное
// поле и неизвестный ключ внутри известного раздела считаются ошибкой.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tns/engine/jobs"
)

// Settings — настройки движка, собранные из файлов каталога config/.
// Поле структуры и файл называются одинаково: Server читается из
// server.json, Journal — из journal.json. Тегов у полей нет намеренно:
// Settings не разбирается как один JSON-документ, его заполняют по частям,
// а ключи внутри раздела описаны тегами у самих структур разделов.
type Settings struct {
	Server    Server
	Interface Interface
	Lang      *Lang
	Store     Store
	Jobs      Jobs
	Services  Services
	Schedule  Schedule
	Modules   Modules
	Journal   *Journal
}

// section — раздел, который забирает движок: файл, поле, куда он читается,
// и признак обязательности. Список один: по нему идёт разбор, и именно он
// определяет, какие имена файлов заняты движком.
type section struct {
	File     string
	Into     any
	Required bool
}

// sectionsOf связывает разделы с полями Settings. Обязательны только те,
// без которых приложение не запустится; остальные выключаются отсутствием
// файла: нет journal.json — журнала нет, нет lang.json — переводов нет.
func sectionsOf(s *Settings) []section {
	return []section{
		{File: "server.json", Into: &s.Server, Required: true},
		{File: "interface.json", Into: &s.Interface, Required: true},
		{File: "lang.json", Into: &s.Lang},
		{File: "store.json", Into: &s.Store, Required: true},
		{File: "jobs.json", Into: &s.Jobs},
		{File: "services.json", Into: &s.Services},
		{File: "schedule.json", Into: &s.Schedule},
		{File: "modules.json", Into: &s.Modules},
		{File: "journal.json", Into: &s.Journal},
	}
}

// Значения по умолчанию для раздела lang: каталог словарей лежит в корне
// проекта, базовый язык — русский. Пустой раздел означает «включено
// с умолчаниями»: переводы нужны почти всегда, а путь и язык — нет.
const (
	DefaultLangDir  = "lang"
	DefaultLangBase = "ru-RU"
)

// Lang — словари переводов: каталог с локалями и базовая локаль, на которую
// опирается запасной путь. Отсутствие файла lang.json означает, что переводов
// нет и механизм не подключается: приложению без интерфейса он не нужен.
type Lang struct {
	Dir  string `json:"dir"`
	Base string `json:"base"`
}

// Server — настройки адреса HTTP-службы. Open — открыть страницу
// в браузере после запуска: удобно при разработке, на сервере без рабочего
// стола выключается.
//
// ReadHeaderTimeout и IdleTimeout — пределы ожидания на транспорте: медленный
// клиент не должен держать соединение бесконечно. Пустое значение оставляет
// предел службы по умолчанию. MaxBody — предел тела запроса в байтах; ноль
// означает, что предела нет.
type Server struct {
	Addr              string `json:"addr"`
	Open              bool   `json:"open"`
	ReadHeaderTimeout string `json:"readHeaderTimeout"`
	IdleTimeout       string `json:"idleTimeout"`
	MaxBody           *int64 `json:"maxBody"`
}

// Interface — настройки каталога статики.
type Interface struct {
	Dir string `json:"dir"`
}

// Store — настройки файла хранилища.
type Store struct {
	Path string `json:"path"`
}

// Schedule — пороги простоя: после какого простоя разрешён класс работы.
// Пустой список означает, что расписание не задаёт ограничений.
type Schedule struct {
	Rules []ScheduleRule `json:"rules"`
}

// ScheduleRule — один порог: срок в виде duration и класс работы.
type ScheduleRule struct {
	After string `json:"after"`
	Class string `json:"class"`
}

// Services — правила для внутренних служб.
type Services struct {
	Restart Restart `json:"restart"`
}

// Restart — правило перезапуска отказавшей службы: сколько ждать перед
// повтором и сколько раз пробовать. Max == 0 означает, что перезапуска нет:
// группа только сообщает об отказе.
type Restart struct {
	After string `json:"after"`
	Max   int    `json:"max"`
}

// Jobs — правило хранения очереди: сколько завершённых строк держать.
// Ноль оставляет все: сколько хранить, решает проект по объёму.
type Jobs struct {
	Keep int `json:"keep"`
}

// Modules — какие модули выключить. Настройки самих модулей лежат не здесь,
// а в файлах config/<имя модуля>.json: раздел модуля называется его именем.
// Список Disabled перечисляет выключенные; пустой список означает, что
// работают все. Выключенный модуль не объявляет ничего: ни маршрутов,
// ни работ, ни событий, ни служб.
type Modules struct {
	Disabled []string `json:"disabled"`
}

// Journal — настройки журнала работы. Отсутствие файла journal.json
// отключает журнал: движок пишет только в обычный журнал процесса.
type Journal struct {
	Path    string `json:"path"`
	MaxSize int64  `json:"maxSize"`
	Keep    int    `json:"keep"`
}

// sections — разделы, прочитанные последним Load. Модуль спрашивает свой
// раздел по имени: настройки — данные приложения, прочитанные один раз на
// старте, а не зависимость, которую передают аргументом. Разделы движка
// в эту карту не попадают: Load забирает их себе.
var sections map[string]Section

// Use подставляет разделы без чтения каталога: этим пользуются проверки
// и точки входа, которым настройки приходят не из файла.
func Use(m map[string]Section) {
	sections = m
}

// SectionFor отдаёт раздел по имени файла без расширения — так модуль
// получает свои настройки: config.SectionFor("demo") читает config/demo.json.
// Файла не было — пустой раздел с умолчаниями. Раздел движка тоже пустой:
// он принадлежит движку, а не модулю.
func SectionFor(name string) Section {
	return sections[name]
}

// Section — раздел настроек или документ модуля: значения по ключам,
// связанные с файлом. У раздела из Load путь — config/<имя>.json, у документа
// из Open — путь, который назвал модуль, у раздела из NewSection файла нет.
// Модуль не видит JSON: он либо разбирает раздел целиком в структуру через
// Decode, либо берёт отдельные ключи с умолчаниями, а записывает через Write.
//
// Пустой Section означает «настроек нет»: Decode ничего не делает, геттеры
// возвращают умолчания. Поэтому модуль без файла настроек работает так же,
// как модуль с пустым файлом.
type Section struct {
	doc *document
}

// document — общая часть раздела: имя для ошибок, путь к файлу, байты,
// разобранные ключи и замок. Section передаётся по значению, поэтому
// изменяемое состояние живёт здесь, за указателем: Write из одного места
// виден геттерам из другого.
type document struct {
	mu     sync.Mutex
	name   string                     // как раздел называется в тексте ошибки
	path   string                     // файл; пусто — раздела на диске нет
	raw    json.RawMessage            // исходные байты для Decode
	values map[string]json.RawMessage // значения по ключам верхнего уровня
}

// newDocument разбирает значения раздела. Пустые данные — пустой раздел:
// так выглядит отсутствующий файл и модуль без настроек.
func newDocument(name, path string, data []byte) (*document, error) {
	values := map[string]json.RawMessage{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &values); err != nil {
			return nil, err
		}
	}
	return &document{name: name, path: path, raw: data, values: values}, nil
}

// NewSection собирает раздел из JSON. Этим пользуются проверки и те, кто
// держит настройки не в файле: подкоманда, тест, соседний процесс. Имя
// попадает в текст ошибки; пустое имя означает «раздел настроек модуля».
// Записать такой раздел нельзя — у него нет файла.
func NewSection(name string, data []byte) (Section, error) {
	doc, err := newDocument(name, "", data)
	if err != nil {
		return Section{}, fmt.Errorf("%s: %w", sectionName(name), err)
	}
	return Section{doc: doc}, nil
}

// Open читает документ модуля из файла path. Файла нет — не ошибка: пустой
// документ с путём, который создаст Write. Так выглядит «мир не выбран»:
// записи нет, а не запись с пустым значением. Испорченный файл — ошибка:
// молча начать с пустого значило бы потерять данные, о которых знает автор.
func Open(path string) (Section, error) {
	name := filepath.Base(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			doc, _ := newDocument(name, path, nil)
			return Section{doc: doc}, nil
		}
		return Section{}, fmt.Errorf("%s: %w", name, err)
	}
	doc, err := newDocument(name, path, data)
	if err != nil {
		return Section{}, fmt.Errorf("%s: %w", name, err)
	}
	return Section{doc: doc}, nil
}

// name — как раздел называется в тексте ошибки. У раздела из файла это имя
// файла, у раздела без файла — общее описание: важно, где ошибка, а не то,
// что файла не было.
func (s Section) name() string {
	if s.doc == nil {
		return sectionName("")
	}
	return sectionName(s.doc.name)
}

func sectionName(name string) string {
	if name == "" {
		return "раздел настроек модуля"
	}
	return name
}

// Decode разбирает раздел в структуру строго: неизвестный ключ — ошибка,
// как и в настройках движка. Форму раздела знает только модуль, поэтому
// проверка живёт здесь, а не в загрузчике.
func (s Section) Decode(into any) error {
	if s.doc == nil {
		return nil
	}
	s.doc.mu.Lock()
	defer s.doc.mu.Unlock()
	if len(s.doc.raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(s.doc.raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("%s: %w", s.name(), err)
	}
	return nil
}

// value отдаёт значение ключа под замком. Второй результат — был ли ключ:
// отсутствие ключа отличается от значения другого типа, и геттеры отвечают
// на эти случаи по-разному.
func (s Section) value(key string) (json.RawMessage, bool) {
	if s.doc == nil {
		return nil, false
	}
	s.doc.mu.Lock()
	defer s.doc.mu.Unlock()
	raw, ok := s.doc.values[key]
	return raw, ok
}

// String читает строку по ключу. Нет ключа — умолчание; значение другого
// типа — ошибка с именем файла и ключа, чтобы не искать её по всему проекту.
func (s Section) String(key, def string) (string, error) {
	raw, ok := s.value(key)
	if !ok {
		return def, nil
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", fmt.Errorf("%s: %s: ожидалась строка: %w", s.name(), key, err)
	}
	return v, nil
}

// Int читает целое число по ключу.
func (s Section) Int(key string, def int) (int, error) {
	raw, ok := s.value(key)
	if !ok {
		return def, nil
	}
	var v int
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, fmt.Errorf("%s: %s: ожидалось число: %w", s.name(), key, err)
	}
	return v, nil
}

// Bool читает признак по ключу.
func (s Section) Bool(key string, def bool) (bool, error) {
	raw, ok := s.value(key)
	if !ok {
		return def, nil
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err != nil {
		return false, fmt.Errorf("%s: %s: ожидался признак true или false: %w", s.name(), key, err)
	}
	return v, nil
}

// Duration читает срок по ключу: значение задаётся строкой в синтаксисе Go,
// например 10s или 5m. Пустая строка и отсутствие ключа дают умолчание.
func (s Section) Duration(key string, def time.Duration) (time.Duration, error) {
	raw, ok := s.value(key)
	if !ok {
		return def, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, fmt.Errorf("%s: %s: ожидался срок строкой: %w", s.name(), key, err)
	}
	if text == "" {
		return def, nil
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf("%s: %s: %w", s.name(), key, err)
	}
	return d, nil
}

// Write заменяет файл раздела целиком. Значение сериализуется с отступами
// (файл читает человек) и пишется атомарно; после записи геттеры и Decode
// видят новые значения. Заменять файл целиком, а не править ключи по одному,
// выбрано намеренно: иначе пришлось бы решать, что делать с ключами, которых
// в значении нет, и сохранять форматирование чужого файла.
func (s Section) Write(value any) error {
	if s.doc == nil {
		return errors.New("раздел настроек не связан с файлом: писать некуда")
	}
	d := s.doc
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.path == "" {
		return fmt.Errorf("%s: раздел не связан с файлом: писать некуда", s.name())
	}

	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("%s: %w", s.name(), err)
	}
	data = append(data, '\n')

	// Раздел — это ключи, поэтому значение обязано быть объектом: иначе
	// следующий Load не разберёт файл.
	values := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &values); err != nil {
		return fmt.Errorf("%s: значение должно быть объектом: %w", s.name(), err)
	}
	if err := writeAtomic(d.path, data); err != nil {
		return fmt.Errorf("%s: %w", s.name(), err)
	}
	d.raw, d.values = data, values
	return nil
}

// Set меняет одно значение верхнего уровня и записывает файл: остальные
// ключи раздела остаются как были. Модулю не нужно знать весь раздел, чтобы
// поменять одну настройку; за это платим порядком ключей — при записи они
// идут по алфавиту, потому что файл собирается из карты.
func (s Section) Set(key string, value any) error {
	if s.doc == nil {
		return errors.New("раздел настроек не связан с файлом: писать некуда")
	}
	d := s.doc
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.path == "" {
		return fmt.Errorf("%s: раздел не связан с файлом: писать некуда", s.name())
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("%s: %s: %w", s.name(), key, err)
	}
	values := make(map[string]json.RawMessage, len(d.values)+1)
	for k, v := range d.values {
		values[k] = v
	}
	values[key] = raw

	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return fmt.Errorf("%s: %w", s.name(), err)
	}
	data = append(data, '\n')
	if err := writeAtomic(d.path, data); err != nil {
		return fmt.Errorf("%s: %w", s.name(), err)
	}
	d.raw, d.values = data, values
	return nil
}

// Remove удаляет файл раздела: «значения нет» — это отсутствие файла,
// а не документ с пустым полем. У раздела без файла удалять нечего.
func (s Section) Remove() error {
	if s.doc == nil {
		return nil
	}
	d := s.doc
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.path == "" {
		return nil
	}
	if err := os.Remove(d.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", s.name(), err)
	}
	d.raw, d.values = nil, map[string]json.RawMessage{}
	return nil
}

// writeAtomic пишет файл целиком: временный файл рядом, сброс на диск,
// переименование. Сбой оставляет прежний файл, а не половину. Так же пишет
// engine/store; две реализации — осознанная цена, записанная в
// doc/capabilities/Недостатки.md.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	return nil
}

// Load читает настройки из каталога dir. Возвращает настройки движка, а
// разделы модулей оставляет в пакете: модуль спросит свой через SectionFor.
//
// Файлы читаются все: имя раздела — имя файла без расширения. Так модуль
// получает свои настройки из config/<имя>.json, не добавляя движку знания
// о своих ключах, а движок — свои девять разделов. Ошибка здесь только одна:
// файл не читается или в нём не объект.
func Load(dir string) (Settings, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Settings{}, fmt.Errorf("настройки: %w", err)
	}

	files := make(map[string]Section, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return Settings{}, fmt.Errorf("настройки %s: %w", name, err)
		}
		doc, err := newDocument(name, filepath.Join(dir, name), data)
		if err != nil {
			return Settings{}, fmt.Errorf("настройки %s: %w", name, err)
		}
		files[strings.TrimSuffix(name, ".json")] = Section{doc: doc}
	}

	var s Settings
	var missing []string
	for _, sec := range sectionsOf(&s) {
		key := strings.TrimSuffix(sec.File, ".json")
		part, ok := files[key]
		if !ok {
			// Отсутствие файла необязательного раздела оставляет поле нулевым;
			// обязательный раздел попадает в перечень и даёт отказ с именем
			// файла, а не с именем ключа внутри него.
			if sec.Required {
				missing = append(missing, sec.File)
			}
			continue
		}
		if err := part.Decode(sec.Into); err != nil {
			return Settings{}, err
		}
		delete(files, key)
	}
	if len(missing) > 0 {
		return Settings{}, fmt.Errorf("настройки %s: нет обязательных файлов: %s",
			dir, strings.Join(missing, ", "))
	}

	s.applyDefaults()
	if err := s.validate(); err != nil {
		return Settings{}, fmt.Errorf("настройки %s: %w", dir, err)
	}

	// Остаток карты — разделы модулей. Он живёт в пакете, потому что модуль
	// спрашивает свой раздел сам, а не получает его аргументом.
	sections = files
	return s, nil
}

// applyDefaults заполняет необязательные значения раздела lang. Раздел
// присутствует — значит переводы включены; пустые поля получают умолчания,
// чтобы файл настроек не повторял путь к каталогу в каждом проекте.
func (s *Settings) applyDefaults() {
	if s.Lang == nil {
		return
	}
	if strings.TrimSpace(s.Lang.Dir) == "" {
		s.Lang.Dir = DefaultLangDir
	}
	if strings.TrimSpace(s.Lang.Base) == "" {
		s.Lang.Base = DefaultLangBase
	}
}

// validate проверяет обязательные значения. Список короткий: адрес сервера,
// каталог интерфейса и путь к хранилищу, без которых приложение не запустится.
func (s Settings) validate() error {
	if strings.TrimSpace(s.Server.Addr) == "" {
		return errors.New("server.addr обязателен")
	}
	if strings.TrimSpace(s.Interface.Dir) == "" {
		return errors.New("interface.dir обязателен")
	}
	if strings.TrimSpace(s.Store.Path) == "" {
		return errors.New("store.path обязателен")
	}
	if s.Jobs.Keep < 0 {
		return errors.New("jobs.keep не может быть отрицательным")
	}
	if s.Services.Restart.Max < 0 {
		return errors.New("services.restart.max не может быть отрицательным")
	}
	if s.Services.Restart.After != "" {
		d, err := time.ParseDuration(s.Services.Restart.After)
		if err != nil {
			return fmt.Errorf("services.restart.after: %w", err)
		}
		if d < 0 {
			return errors.New("services.restart.after не может быть отрицательным")
		}
	}
	for i, r := range s.Schedule.Rules {
		if _, err := time.ParseDuration(r.After); err != nil {
			return fmt.Errorf("schedule.rules[%d].after: %w", i, err)
		}
		if !jobs.Class(r.Class).Valid() {
			return fmt.Errorf("schedule.rules[%d].class: неизвестный класс %q", i, r.Class)
		}
	}
	if err := checkDuration("server.readHeaderTimeout", s.Server.ReadHeaderTimeout); err != nil {
		return err
	}
	if err := checkDuration("server.idleTimeout", s.Server.IdleTimeout); err != nil {
		return err
	}
	if s.Server.MaxBody != nil && *s.Server.MaxBody < 0 {
		return errors.New("server.maxBody не может быть отрицательным")
	}
	if s.Journal != nil {
		if strings.TrimSpace(s.Journal.Path) == "" {
			return errors.New("journal.path обязателен")
		}
		if s.Journal.MaxSize <= 0 {
			return errors.New("journal.maxSize должен быть больше нуля")
		}
		if s.Journal.Keep <= 0 {
			return errors.New("journal.keep должен быть больше нуля")
		}
	}
	return nil
}

// checkDuration проверяет необязательный срок: пустое значение означает
// значение по умолчанию, а ноль и отрицательное — ошибка.
func checkDuration(name, value string) error {
	if value == "" {
		return nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if d <= 0 {
		return fmt.Errorf("%s: срок должен быть больше нуля", name)
	}
	return nil
}
