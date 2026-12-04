package models

import (
	"net/http"
	"path/filepath"
	"testing"

	"tns/engine/core"
	"tns/engine/events"
	"tns/engine/jobs"
	"tns/engine/service"
)

// fakeRegistry — приёмник объявлений модуля для проверки: запоминает, каким
// видом маршрута объявлен поток обновлений и какой класс у видов работ.
type fakeRegistry struct {
	raw     []string
	updates []string
	specs   map[jobs.Kind]jobs.Spec
}

func newFakeRegistry() *fakeRegistry {
	return &fakeRegistry{specs: map[jobs.Kind]jobs.Spec{}}
}

func (f *fakeRegistry) HTTP(string, string, core.Handler) {}

func (f *fakeRegistry) HTTPRaw(_, path string, _ http.Handler) {
	f.raw = append(f.raw, path)
}

func (f *fakeRegistry) HTTPUpdates(_, path string, _ http.Handler) {
	f.updates = append(f.updates, path)
}

func (f *fakeRegistry) Job(kind string, spec jobs.Spec) error {
	f.specs[jobs.Kind(kind)] = spec
	return nil
}

func (f *fakeRegistry) Event(string, events.Rule) error { return nil }

func (f *fakeRegistry) Service(service.Service) {}

func (f *fakeRegistry) Command(string, core.CommandHandler) error { return nil }

// TestRegisterUpdatesStream — поток прогресса объявлен маршрутом обновлений,
// а работы загрузок не просят срочности: пустой класс означает «как решит
// вид», а у вида класс не задан, значит фон.
func TestRegisterUpdatesStream(t *testing.T) {
	m := module{
		cfg:     Config{Dir: filepath.Join(t.TempDir(), "models")},
		catalog: shippedCatalog(t),
		prog:    newProgressStore(),
	}
	reg := newFakeRegistry()
	if err := m.Register(reg); err != nil {
		t.Fatalf("объявление модуля: %v", err)
	}

	if len(reg.updates) != 1 || reg.updates[0] != "/api/models/events" {
		t.Fatalf("маршруты обновлений: %v, ожидался /api/models/events", reg.updates)
	}
	if len(reg.raw) != 0 {
		t.Fatalf("сырые маршруты: %v, поток должен идти обновлениями", reg.raw)
	}

	for _, kind := range []jobs.Kind{kindModel, kindServer} {
		spec, ok := reg.specs[kind]
		if !ok {
			t.Fatalf("вид %s не объявлен", kind)
		}
		if spec.Class != "" {
			t.Fatalf("вид %s: класс %q, ожидался пустой (фон по умолчанию)", kind, spec.Class)
		}
	}
}

// TestTasksAreBackground — постановка загрузок не помечает их срочными:
// иначе открытый поток прогресса запирал бы ровно ту работу, чьи обновления
// показывает.
func TestTasksAreBackground(t *testing.T) {
	cat := shippedCatalog(t)
	m := module{
		cfg:     Config{Dir: filepath.Join(t.TempDir(), "models"), Bin: filepath.Join(t.TempDir(), "bin")},
		catalog: cat,
		prog:    newProgressStore(),
	}

	selection := map[string]string{}
	for _, slot := range cat.Roles {
		selection[string(slot.Role)] = slot.Variants[0].ID
	}

	tasks, err := m.tasks(selection)
	if err != nil {
		t.Fatalf("список работ: %v", err)
	}
	if len(tasks) == 0 {
		t.Fatal("работ нет: пустой каталог должен ставить сервер и роли")
	}
	for _, task := range tasks {
		if task.request.Class != "" {
			t.Fatalf("%s: класс %q, ожидался пустой (фон по умолчанию)", task.request.Kind, task.request.Class)
		}
	}
}
