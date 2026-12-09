package world

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tns/engine/config"
)

// activeModule собирает модуль с временным каталогом миров и настоящим
// разделом настроек: выбор пишется в config/world.json, поэтому проверка
// держится за файл, а не за память. Второй результат — путь к настройкам:
// по нему видно, что записалось.
func activeModule(t *testing.T, dir string) (*module, string) {
	t.Helper()

	body, err := json.Marshal(map[string]string{"dir": filepath.ToSlash(dir)})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "world.json")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}

	section, err := config.Open(path)
	if err != nil {
		t.Fatalf("раздел настроек: %v", err)
	}
	var cfg Config
	if err := section.Decode(&cfg); err != nil {
		t.Fatalf("настройки: %v", err)
	}
	return &module{cfg: cfg.withDefaults(), settings: section}, path
}

// readActiveFile читает выбор из настроек так же, как это сделает следующий
// запуск: файл разбирается с начала, а не берётся из памяти модуля.
func readActiveFile(t *testing.T, path string) string {
	t.Helper()

	section, err := config.Open(path)
	if err != nil {
		t.Fatalf("раздел настроек: %v", err)
	}
	var cfg Config
	if err := section.Decode(&cfg); err != nil {
		t.Fatalf("настройки: %v", err)
	}
	return cfg.Active
}

// bornWorld рождает мир в каталоге миров: миром считается папка с базой
// внутри, поэтому проверка выбора работает с настоящими файлами.
func bornWorld(t *testing.T, dir, slug string) {
	t.Helper()
	a := validAnketa()
	a.Slug = slug
	path := filepath.Join(dir, slug, "world.db")
	if err := createWorld(path, a, time.Now().UTC()); err != nil {
		t.Fatalf("мир %s: %v", slug, err)
	}
}

// TestActiveChoice — выбор пишется в настройки модуля и читается обратно;
// пустой выбор убирает ключ, а не записывает пустую строку.
func TestActiveChoice(t *testing.T) {
	dir := t.TempDir()
	m, path := activeModule(t, dir)

	if got := readActiveFile(t, path); got != "" {
		t.Fatalf("без выбора: %q", got)
	}

	if err := m.setActive("dark-realm"); err != nil {
		t.Fatal(err)
	}
	if got := readActiveFile(t, path); got != "dark-realm" {
		t.Fatalf("прочитан выбор: %q", got)
	}
	if got := m.activeSlug(); got != "dark-realm" {
		t.Fatalf("выбор в памяти: %q", got)
	}

	if err := m.setActive(""); err != nil {
		t.Fatal(err)
	}
	if got := readActiveFile(t, path); got != "" {
		t.Fatalf("пустой выбор оставил значение: %q", got)
	}
}

// TestRestoreActive — при запуске выбор сверяется с папками миров: удалённый
// мир даёт пустой выбор, единственный мир открывается сам, а при двух мирах
// без выбора угадывать нечего.
func TestRestoreActive(t *testing.T) {
	cases := []struct {
		name   string
		worlds []string
		saved  string
		want   string
	}{
		{"мира нет, выбора нет", nil, "", ""},
		{"один мир открывается сам", []string{"dark-realm"}, "", "dark-realm"},
		{"два мира без выбора", []string{"dark-realm", "second"}, "", ""},
		{"сохранённый выбор главнее", []string{"dark-realm", "second"}, "second", "second"},
		{"удалённый мир не выбран", []string{"second"}, "dark-realm", "second"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, slug := range c.worlds {
				bornWorld(t, dir, slug)
			}

			m, path := activeModule(t, dir)
			if c.saved != "" {
				if err := m.setActive(c.saved); err != nil {
					t.Fatal(err)
				}
			}

			if err := m.restoreActive(); err != nil {
				t.Fatalf("восстановление: %v", err)
			}
			if got := m.activeSlug(); got != c.want {
				t.Fatalf("выбор: %q, ожидался %q", got, c.want)
			}
			if got := readActiveFile(t, path); got != c.want {
				t.Fatalf("выбор в настройках: %q, ожидался %q", got, c.want)
			}
		})
	}
}
