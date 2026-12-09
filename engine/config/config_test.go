package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requiredFiles — разделы, без которых приложение не запустится. Тесты
// добавляют их по умолчанию, чтобы проверять только то, что им важно.
var requiredFiles = map[string]string{
	"server.json":    `{"addr": "127.0.0.1:9000"}`,
	"interface.json": `{"dir": "interface"}`,
	"store.json":     `{"path": "data/store.json"}`,
}

// writeDir раскладывает каталог настроек: имя файла → содержимое. Файлы из
// requiredFiles добавляются, если тест не заменил их своим содержимым.
func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	all := make(map[string]string, len(requiredFiles)+len(files))
	for name, body := range requiredFiles {
		all[name] = body
	}
	for name, body := range files {
		all[name] = body
	}
	return writeRaw(t, all)
}

// writeRaw кладёт ровно те файлы, что переданы: так проверяется отсутствие
// обязательного раздела.
func writeRaw(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("запись %s: %v", name, err)
		}
	}
	return dir
}

// TestLoad — разделы движка из разных файлов собираются в настройки,
// а остальные файлы остаются модулям.
func TestLoad(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"server.json": `{"addr": "127.0.0.1:9000", "open": true}`,
		"jobs.json":   `{"keep": 7}`,
		"modules.json": `{
			"disabled": ["demo"]
		}`,
		"demo.json": `{"tickPeriod": "2s"}`,
	})

	c, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Server.Addr != "127.0.0.1:9000" {
		t.Fatalf("адрес: %q", c.Server.Addr)
	}
	if !c.Server.Open {
		t.Fatal("открытие браузера не прочиталось")
	}
	if c.Jobs.Keep != 7 {
		t.Fatalf("хранение очереди: %d", c.Jobs.Keep)
	}
	if len(c.Modules.Disabled) != 1 || c.Modules.Disabled[0] != "demo" {
		t.Fatalf("выключенные модули: %v", c.Modules.Disabled)
	}
	if c.Interface.Dir != "interface" {
		t.Fatalf("каталог: %q", c.Interface.Dir)
	}
	if c.Store.Path != "data/store.json" {
		t.Fatalf("хранилище: %q", c.Store.Path)
	}

	// Файл движка забран и модулям не достался: иначе модуль по имени
	// run получил бы чужие настройки.
	if v, err := SectionFor("server").String("addr", ""); err != nil || v != "" {
		t.Fatalf("раздел server утёк в настройки модулей: %q", v)
	}
	period, err := SectionFor("demo").Duration("tickPeriod", time.Second)
	if err != nil {
		t.Fatalf("tickPeriod: %v", err)
	}
	if period != 2*time.Second {
		t.Fatalf("tickPeriod: %v", period)
	}
}

// TestUnknownKey — опечатка внутри раздела движка даёт ошибку с именем файла.
func TestUnknownKey(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"server.json": `{"addr": "127.0.0.1:9000", "adr": "опечатка"}`,
	})

	_, err := Load(dir)
	if err == nil {
		t.Fatal("жали ошибку неизвестного ключа")
	}
	if !strings.Contains(err.Error(), "adr") || !strings.Contains(err.Error(), "server.json") {
		t.Fatalf("ошибка не называет файл и ключ: %v", err)
	}
}

// TestSectionInWrongFile — раздел движка, положенный не в свой файл,
// отвергается строгим разбором: в store.json нет ключа addr. Имя файла
// остаётся ключом раздела, поэтому путаница видна сразу.
func TestSectionInWrongFile(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"store.json": `{"addr": "127.0.0.1:9000", "path": "data/store.json"}`,
	})

	_, err := Load(dir)
	if err == nil {
		t.Fatal("жали ошибку чужого раздела")
	}
	if !strings.Contains(err.Error(), "store.json") || !strings.Contains(err.Error(), "addr") {
		t.Fatalf("ошибка не называет файл и ключ: %v", err)
	}
}

// TestMissingRequiredFile — нет обязательного раздела: отказ называет файл,
// а не поле внутри него.
func TestMissingRequiredFile(t *testing.T) {
	dir := writeRaw(t, map[string]string{
		"server.json": `{"addr": "127.0.0.1:9000"}`,
		"store.json":  `{"path": "data/store.json"}`,
	})

	_, err := Load(dir)
	if err == nil {
		t.Fatal("жали ошибку отсутствующего раздела")
	}
	if !strings.Contains(err.Error(), "interface.json") {
		t.Fatalf("ошибка не называет файл: %v", err)
	}
}

// TestExtraFile — лишний файл в каталоге не ошибка: движок не знает, чей он,
// и отдаёт его модулям. Что с ним делать, решает точка сборки: модуля с таким
// именем может не быть, и тогда она скажет об этом в журнале.
func TestExtraFile(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"srever.json": `{"addr": "127.0.0.1:9000"}`,
	})

	if _, err := Load(dir); err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Файл прочитан и лежит под своим именем; берёт его тот, кто спросит.
	if v, err := SectionFor("srever").String("addr", ""); err != nil || v != "127.0.0.1:9000" {
		t.Fatalf("лишний файл потерян: %q, %v", v, err)
	}
}

// TestBadJSON — испорченный файл или не объект в корне дают ошибку с именем
// файла: такой файл нельзя прочитать ни движку, ни модулю.
func TestBadJSON(t *testing.T) {
	for name, body := range map[string]string{
		"битый":     `{"addr":`,
		"не объект": `["addr"]`,
	} {
		dir := writeDir(t, map[string]string{"demo.json": body})
		_, err := Load(dir)
		if err == nil {
			t.Fatalf("%s: ждали ошибку", name)
		}
		if !strings.Contains(err.Error(), "demo.json") {
			t.Fatalf("%s: ошибка не называет файл: %v", name, err)
		}
	}
}

// TestOptionalSectionsAbsent — необязательные разделы выключаются
// отсутствием файла: журнала и словарей нет, правила остаются нулевыми.
func TestOptionalSectionsAbsent(t *testing.T) {
	c, err := Load(writeRaw(t, requiredFiles))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Journal != nil {
		t.Fatalf("журнал включён без journal.json: %+v", *c.Journal)
	}
	if c.Lang != nil {
		t.Fatalf("переводы включены без lang.json: %+v", *c.Lang)
	}
	if c.Jobs.Keep != 0 {
		t.Fatalf("хранение очереди: %d", c.Jobs.Keep)
	}
	if v, err := SectionFor("demo").String("tickPeriod", "нет"); err != nil || v != "нет" {
		t.Fatalf("раздел без файла что-то отдал: %q, %v", v, err)
	}
}

// TestEmptyAddr — пустой адрес не допускается.
func TestEmptyAddr(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"server.json": `{"addr": ""}`,
	})

	_, err := Load(dir)
	if err == nil {
		t.Fatal("жали ошибку пустого адреса")
	}
	if !strings.Contains(err.Error(), "server.addr") {
		t.Fatalf("ошибка не называет поле: %v", err)
	}
}

// TestShippedConfig — каталог из поставки читается: пример не расходится
// с загрузчиком.
func TestShippedConfig(t *testing.T) {
	if _, err := Load(filepath.Join("..", "..", "config")); err != nil {
		t.Fatalf("config/: %v", err)
	}
}

// TestEmptyStorePath — пустой путь к хранилищу не допускается.
func TestEmptyStorePath(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"store.json": `{"path": ""}`,
	})

	_, err := Load(dir)
	if err == nil {
		t.Fatal("жали ошибку пустого пути хранилища")
	}
	if !strings.Contains(err.Error(), "store.path") {
		t.Fatalf("ошибка не называет поле: %v", err)
	}
}

// TestScheduleRules — корректные пороги читаются, неверный срок и
// неизвестный класс отвергаются.
func TestScheduleRules(t *testing.T) {
	good := writeDir(t, map[string]string{
		"schedule.json": `{"rules": [
			{"after": "5m", "class": "background"},
			{"after": "0s", "class": "interactive"}
		]}`,
	})
	c, err := Load(good)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.Schedule.Rules) != 2 {
		t.Fatalf("порогов: %d", len(c.Schedule.Rules))
	}

	badTime := writeDir(t, map[string]string{
		"schedule.json": `{"rules": [{"after": "пять минут", "class": "background"}]}`,
	})
	if _, err := Load(badTime); err == nil || !strings.Contains(err.Error(), "schedule.rules[0].after") {
		t.Fatalf("неверный срок: %v", err)
	}

	badClass := writeDir(t, map[string]string{
		"schedule.json": `{"rules": [{"after": "5m", "class": "urgent"}]}`,
	})
	if _, err := Load(badClass); err == nil || !strings.Contains(err.Error(), "schedule.rules[0].class") {
		t.Fatalf("неизвестный класс: %v", err)
	}
}

// TestJournalSettings — журнал читается, пустой путь и нулевые пределы
// отвергаются.
func TestJournalSettings(t *testing.T) {
	good := writeDir(t, map[string]string{
		"journal.json": `{"path": "data/journal.log", "maxSize": 1024, "keep": 3}`,
	})
	c, err := Load(good)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Journal == nil || c.Journal.Path != "data/journal.log" || c.Journal.MaxSize != 1024 || c.Journal.Keep != 3 {
		t.Fatalf("журнал: %+v", c.Journal)
	}

	badPath := writeDir(t, map[string]string{
		"journal.json": `{"path": "", "maxSize": 1024, "keep": 3}`,
	})
	if _, err := Load(badPath); err == nil || !strings.Contains(err.Error(), "journal.path") {
		t.Fatalf("пустой путь: %v", err)
	}

	badSize := writeDir(t, map[string]string{
		"journal.json": `{"path": "data/journal.log", "maxSize": 0, "keep": 3}`,
	})
	if _, err := Load(badSize); err == nil || !strings.Contains(err.Error(), "journal.maxSize") {
		t.Fatalf("нулевой размер: %v", err)
	}
}

// TestTransportSettings — сроки транспорта читаются и проверяются: опечатка
// в сроке и отрицательный предел тела дают ошибку.
func TestTransportSettings(t *testing.T) {
	ok := writeDir(t, map[string]string{
		"server.json": `{
			"addr": "127.0.0.1:9000",
			"readHeaderTimeout": "3s",
			"idleTimeout": "90s",
			"maxBody": 1048576
		}`,
	})
	c, err := Load(ok)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Server.ReadHeaderTimeout != "3s" || c.Server.IdleTimeout != "90s" {
		t.Fatalf("транспорт: %+v", c.Server)
	}
	if c.Server.MaxBody == nil || *c.Server.MaxBody != 1048576 {
		t.Fatalf("предел тела: %v", c.Server.MaxBody)
	}

	for name, body := range map[string]string{
		"срок":   `{"addr": "127.0.0.1:9000", "readHeaderTimeout": "три секунды"}`,
		"ноль":   `{"addr": "127.0.0.1:9000", "idleTimeout": "0s"}`,
		"предел": `{"addr": "127.0.0.1:9000", "maxBody": -1}`,
	} {
		dir := writeDir(t, map[string]string{"server.json": body})
		if _, err := Load(dir); err == nil {
			t.Fatalf("%s: ждали ошибку", name)
		}
	}
}

// TestLangDefaults — пустой раздел lang означает «включено с умолчаниями»:
// каталог lang и базовая локаль ru-RU. Без файла переводов нет вовсе.
func TestLangDefaults(t *testing.T) {
	dir := writeDir(t, map[string]string{
		"lang.json": `{}`,
	})

	c, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Lang == nil {
		t.Fatal("раздел lang потерян")
	}
	if c.Lang.Dir != DefaultLangDir || c.Lang.Base != DefaultLangBase {
		t.Fatalf("умолчания: %+v", *c.Lang)
	}
}

// TestSectionDefaults — раздел без файла ведёт себя как пустой: умолчания
// вместо значений, разбор структуры ничего не меняет.
func TestSectionDefaults(t *testing.T) {
	empty, err := NewSection("", nil)
	if err != nil {
		t.Fatalf("NewSection: %v", err)
	}
	if v, err := empty.String("catalog", "models/catalog.json"); err != nil || v != "models/catalog.json" {
		t.Fatalf("строка: %q, %v", v, err)
	}
	if v, err := empty.Int("keep", 5); err != nil || v != 5 {
		t.Fatalf("число: %d, %v", v, err)
	}
	if v, err := empty.Bool("open", true); err != nil || !v {
		t.Fatalf("признак: %v, %v", v, err)
	}
	if v, err := empty.Duration("period", time.Minute); err != nil || v != time.Minute {
		t.Fatalf("срок: %v, %v", v, err)
	}
	var into struct{ Catalog string }
	if err := empty.Decode(&into); err != nil {
		t.Fatalf("Decode пустого раздела: %v", err)
	}
	if into.Catalog != "" {
		t.Fatalf("пустой раздел что-то заполнил: %+v", into)
	}
}

// TestSectionValues — значения читаются по ключам, пустая строка срока даёт
// умолчание, не тот тип даёт ошибку с именем файла и ключа.
func TestSectionValues(t *testing.T) {
	s, err := NewSection("demo.json", []byte(`{"period": "2s", "empty": "", "title": "Демо"}`))
	if err != nil {
		t.Fatalf("NewSection: %v", err)
	}
	if v, err := s.Duration("period", time.Second); err != nil || v != 2*time.Second {
		t.Fatalf("срок: %v, %v", v, err)
	}
	if v, err := s.Duration("empty", time.Second); err != nil || v != time.Second {
		t.Fatalf("пустой срок: %v, %v", v, err)
	}
	if v, err := s.String("title", ""); err != nil || v != "Демо" {
		t.Fatalf("строка: %q, %v", v, err)
	}

	bad, err := NewSection("demo.json", []byte(`{"period": 5}`))
	if err != nil {
		t.Fatalf("NewSection: %v", err)
	}
	if _, err := bad.Duration("period", time.Second); err == nil ||
		!strings.Contains(err.Error(), "demo.json") || !strings.Contains(err.Error(), "period") {
		t.Fatalf("ошибка типа: %v", err)
	}
}

// TestOpenMissing — отсутствие файла не ошибка: это пустой документ с путём,
// который создаст первая запись. Так выглядит «мир не выбран».
func TestOpenMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "active_world.json")
	doc, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if v, err := doc.String("slug", ""); err != nil || v != "" {
		t.Fatalf("пустой документ: %q, %v", v, err)
	}
}

// TestWriteCreatesFile — запись в несуществующий документ создаёт файл
// с отступами и переводом строки, а геттеры сразу видят новое значение.
func TestWriteCreatesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "active_world.json")

	doc, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := doc.Write(struct {
		Slug string `json:"slug"`
	}{Slug: "dark-realm"}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("файл не создан: %v", err)
	}
	if !strings.Contains(string(data), "\"slug\": \"dark-realm\"") || !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("файл записан не так: %q", data)
	}
	if v, err := doc.String("slug", ""); err != nil || v != "dark-realm" {
		t.Fatalf("значение после записи: %q, %v", v, err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("Open после записи: %v", err)
	}
	if v, err := again.String("slug", ""); err != nil || v != "dark-realm" {
		t.Fatalf("значение из файла: %q, %v", v, err)
	}
}

// TestWriteWithoutFile — раздел из проверки файла не имеет, писать некуда.
func TestWriteWithoutFile(t *testing.T) {
	doc, err := NewSection("demo.json", []byte(`{"title":"Демо"}`))
	if err != nil {
		t.Fatalf("NewSection: %v", err)
	}
	if err := doc.Write(map[string]string{"title": "Демо"}); err == nil {
		t.Fatal("запись раздела без файла прошла")
	}
}

// TestWriteNonObject — раздел состоит из ключей, поэтому значение обязано
// быть объектом: иначе следующий загрузчик его не разберёт.
func TestWriteNonObject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	doc, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := doc.Write("строка"); err == nil {
		t.Fatal("записано значение не объект")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("файл появился после отказа")
	}
}

// TestRemove — удаление убирает файл и очищает значения; повторное удаление
// не ошибка.
func TestRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "active_world.json")
	if err := os.WriteFile(path, []byte(`{"slug":"dark-realm"}`), 0o600); err != nil {
		t.Fatalf("файл: %v", err)
	}
	doc, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := doc.Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("файл остался после удаления")
	}
	if v, err := doc.String("slug", ""); err != nil || v != "" {
		t.Fatalf("значение после удаления: %q, %v", v, err)
	}
	if err := doc.Remove(); err != nil {
		t.Fatalf("повторное удаление: %v", err)
	}
}

// TestOpenBroken — испорченный файл даёт ошибку с именем файла: начинать
// с пустого значило бы потерять данные, о которых знает автор.
func TestOpenBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(path, []byte(`{"slug":`), 0o600); err != nil {
		t.Fatalf("файл: %v", err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "broken.json") {
		t.Fatalf("ошибка чтения: %v", err)
	}
}

// TestLoadedSectionWrites — раздел из каталога настроек помнит свой файл,
// поэтому запись в него видна следующему Load.
func TestLoadedSectionWrites(t *testing.T) {
	dir := writeDir(t, map[string]string{"demo.json": `{"tickPeriod": "2s"}`})
	// SectionFor отдаёт раздел, прочитанный последним Load: он же помнит
	// файл, поэтому запись видна следующему чтению.
	if _, err := Load(dir); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := SectionFor("demo").Write(map[string]string{"tickPeriod": "5s"}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	if _, err := Load(dir); err != nil {
		t.Fatalf("Load после записи: %v", err)
	}
	period, err := SectionFor("demo").Duration("tickPeriod", time.Second)
	if err != nil || period != 5*time.Second {
		t.Fatalf("значение из файла: %v, %v", period, err)
	}
}

// TestSetOneKey — модуль меняет одну настройку, не зная остальных: они
// остаются в файле, а геттеры сразу видят новое значение.
func TestSetOneKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "demo.json")
	if err := os.WriteFile(path, []byte(`{"tickPeriod":"2s","minIdle":"1s","note":"оставить"}`), 0o600); err != nil {
		t.Fatalf("файл: %v", err)
	}
	doc, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if err := doc.Set("tickPeriod", "15s"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	if v, err := doc.String("tickPeriod", ""); err != nil || v != "15s" {
		t.Fatalf("значение в памяти: %q, %v", v, err)
	}
	if v, err := doc.Duration("minIdle", 0); err != nil || v != time.Second {
		t.Fatalf("соседний ключ в памяти: %v, %v", v, err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("Open после записи: %v", err)
	}
	if v, err := again.String("note", ""); err != nil || v != "оставить" {
		t.Fatalf("соседний ключ в файле: %q, %v", v, err)
	}
	if v, err := again.Duration("tickPeriod", 0); err != nil || v != 15*time.Second {
		t.Fatalf("записанный ключ: %v, %v", v, err)
	}
}

// TestSetCreatesFile — запись в отсутствующий документ создаёт файл.
func TestSetCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "active_world.json")
	doc, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := doc.Set("slug", "dark-realm"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("файл не создан: %v", err)
	}
	if v, err := doc.String("slug", ""); err != nil || v != "dark-realm" {
		t.Fatalf("значение: %q, %v", v, err)
	}
}

// TestSetWithoutFile — раздел из проверки файла не имеет.
func TestSetWithoutFile(t *testing.T) {
	doc, err := NewSection("demo.json", []byte(`{"tickPeriod":"2s"}`))
	if err != nil {
		t.Fatalf("NewSection: %v", err)
	}
	if err := doc.Set("tickPeriod", "5s"); err == nil {
		t.Fatal("запись раздела без файла прошла")
	}
}
