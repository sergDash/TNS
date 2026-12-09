package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"tns/engine/activity"
	"tns/engine/clock"
	"tns/engine/config"
	"tns/engine/core"
	"tns/engine/httpapi"
	"tns/engine/jobs"
	"tns/engine/process"
	"tns/engine/schedule"
)

// namedModule — модуль с заданным именем: для проверки отбора модулей.
type namedModule struct{ name string }

func (m namedModule) Name() string               { return m.name }
func (namedModule) Register(core.Registry) error { return nil }

// TestSelectModules — выключенные модули убираются, порядок остальных
// сохраняется, а неизвестное имя в disabled даёт ошибку с перечнем известных.
func TestSelectModules(t *testing.T) {
	all := []core.Module{namedModule{"health"}, namedModule{"tasks"}, namedModule{"demo"}}

	got, err := selectModules(all, nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("без отключений: %d модулей, ошибка %v", len(got), err)
	}

	got, err = selectModules(all, []string{"demo"})
	if err != nil {
		t.Fatalf("отключение demo: %v", err)
	}
	if len(got) != 2 || got[0].Name() != "health" || got[1].Name() != "tasks" {
		t.Fatalf("после отключения: %v", moduleNames(got))
	}

	_, err = selectModules(all, []string{"dmeo"})
	if err == nil {
		t.Fatal("опечатка в имени модуля принята")
	}
	if !strings.Contains(err.Error(), "health") {
		t.Fatalf("ошибка без перечня известных модулей: %v", err)
	}
}

// TestRestartRule — правило перезапуска читается из настроек: без предела
// перезапуска нет, срок по умолчанию — одна секунда.
func TestRestartRule(t *testing.T) {
	delay, attempts, err := restartRule(config.Restart{})
	if err != nil || delay != 0 || attempts != 0 {
		t.Fatalf("без правила: delay=%s attempts=%d err=%v", delay, attempts, err)
	}

	delay, attempts, err = restartRule(config.Restart{Max: 2})
	if err != nil || delay != time.Second || attempts != 2 {
		t.Fatalf("срок по умолчанию: delay=%s attempts=%d err=%v", delay, attempts, err)
	}

	delay, attempts, err = restartRule(config.Restart{After: "3s", Max: 1})
	if err != nil || delay != 3*time.Second || attempts != 1 {
		t.Fatalf("свой срок: delay=%s attempts=%d err=%v", delay, attempts, err)
	}
}

// TestOpenBrowserStopsOnCancel — открытие страницы не ждёт порт, если
// процесс останавливают: горутина завершается по отмене контекста.
func TestOpenBrowserStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		openBrowser(ctx, "127.0.0.1:1")
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("открытие не остановилось по отмене контекста")
	}
}

// fakeService — служба для проверки сбора: ничего не делает.
type fakeService struct{}

func (fakeService) Name() string                { return "fake" }
func (fakeService) Start(context.Context) error { return nil }
func (fakeService) Stop(context.Context) error  { return nil }

// TestRegistryDelegates — реестр сборки отдаёт маршруты HTTP-службе,
// виды работ — реестру работ, службы — общему списку.
func TestRegistryDelegates(t *testing.T) {
	api := httpapi.New("127.0.0.1:0", fstest.MapFS{})
	reg := &registry{
		api:      api,
		jobs:     jobs.NewRegistry(),
		commands: process.NewRegistry(),
	}

	reg.HTTP("GET", "/api/check", func(*http.Request) (any, error) { return "ok", nil })
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("маршрут: код %d", rec.Code)
	}

	spec := jobs.Spec{Handler: func(context.Context, jobs.Job) error { return nil }}
	if err := reg.Job("check", spec); err != nil {
		t.Fatalf("Job: %v", err)
	}
	if err := reg.Job("check", spec); err == nil {
		t.Fatal("повторный вид работы принят")
	}

	reg.Service(fakeService{})
	if len(reg.services) != 1 || reg.services[0].Name() != "fake" {
		t.Fatalf("службы: %+v", reg.services)
	}

	if err := reg.Command("check", func(context.Context, []string) error { return nil }); err != nil {
		t.Fatalf("Command: %v", err)
	}
	if _, ok := reg.commands.Lookup("check"); !ok {
		t.Fatal("подкоманда не собрана")
	}
}

// TestScheduleRules — настройки переводятся в пороги; пустой список даёт
// оба класса без ограничения, неверный срок отвергается.
func TestScheduleRules(t *testing.T) {
	rules, err := scheduleRules(nil)
	if err != nil {
		t.Fatalf("scheduleRules: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("пустой список: %d порогов", len(rules))
	}

	rules, err = scheduleRules([]config.ScheduleRule{{After: "5m", Class: "background"}})
	if err != nil {
		t.Fatalf("scheduleRules: %v", err)
	}
	if len(rules) != 1 || rules[0].Idle != 5*time.Minute || rules[0].Class != jobs.ClassBackground {
		t.Fatalf("порог: %+v", rules)
	}

	if _, err := scheduleRules([]config.ScheduleRule{{After: "пять минут", Class: "background"}}); err == nil {
		t.Fatal("неверный срок принят")
	}
}

// TestAllowedNow — пока запрос активен или службы не готовы, фон убирается
// из набора классов.
func TestAllowedNow(t *testing.T) {
	clk := clock.NewManual(time.Unix(1000, 0))
	meter := activity.New(clk)
	sched, err := schedule.New([]schedule.Rule{
		{Idle: 0, Class: jobs.ClassInteractive},
		{Idle: 0, Class: jobs.ClassBackground},
	})
	if err != nil {
		t.Fatalf("schedule.New: %v", err)
	}

	got := allowedNow(sched, meter, clk.Now(), true)
	if len(got) != 2 {
		t.Fatalf("свободно: %v", got)
	}

	done := meter.Begin()
	got = allowedNow(sched, meter, clk.Now(), true)
	if len(got) != 1 || got[0] != jobs.ClassInteractive {
		t.Fatalf("запрос активен: %v", got)
	}

	done()
	got = allowedNow(sched, meter, clk.Now(), true)
	if len(got) != 2 {
		t.Fatalf("после запроса: %v", got)
	}

	got = allowedNow(sched, meter, clk.Now(), false)
	if len(got) != 1 || got[0] != jobs.ClassInteractive {
		t.Fatalf("службы не готовы: %v", got)
	}
}

// TestModuleSettings — отбор модулей смотрит только на список выключенных:
// разделы настроек к нему не относятся, их берут модули по своим именам.
// Файл без модуля (документ, который модуль читает сам через config.Open)
// никого не касается, а опечатка в disabled по-прежнему ошибка.
func TestModuleSettings(t *testing.T) {
	all := []core.Module{namedModule{"health"}, namedModule{"book"}, namedModule{"world"}}

	got, err := selectModules(all, nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("без отключений: %d модулей, ошибка %v", len(got), err)
	}

	got, err = selectModules(all, []string{"book"})
	if err != nil || len(got) != 2 {
		t.Fatalf("выключенный модуль: %d модулей, ошибка %v", len(got), err)
	}
}

// section собирает раздел настроек прямо в проверке: модулю не важен путь,
// у раздела без файла запись запрещена.
func section(t *testing.T, body string) config.Section {
	t.Helper()
	part, err := config.NewSection("", []byte(body))
	if err != nil {
		t.Fatalf("раздел: %v", err)
	}
	return part
}

// TestBuildModulesSettings — модуль берёт настройки сам, через config, а
// неизвестный ключ в разделе модуля останавливает сборку с понятным текстом,
// а не проходит молча. Пути заданы от каталога проверки: без них модули
// читают config/ и schemas/ от каталога запуска.
func TestBuildModulesSettings(t *testing.T) {
	config.Use(map[string]config.Section{
		"models": section(t, `{"dir":"../../models","bin":"../../bin","server":{"file":"llama-server"},"roles":[{"role":"weaver","title":"Модель прозы","variants":[{"id":"a","title":"А","file":"a.gguf","bytes":10,"ramGb":5,"source":"https://example"}]}]}`),
		"world":  section(t, `{"enums":"../../schemas/enums.db","dir":"../../worlds","langs":["ru"],"heroDefaults":{"estate":"крестьянин","arrival":"очнулся в чужом теле"}}`),
	})
	t.Cleanup(func() { config.Use(nil) })

	modules, err := buildModules(deps{})
	if err != nil {
		t.Fatalf("buildModules: %v", err)
	}
	if len(modules) != 3 {
		t.Fatalf("модулей: %d", len(modules))
	}
	names := []string{modules[0].Name(), modules[1].Name(), modules[2].Name()}
	if names[0] != "health" || names[1] != "models" || names[2] != "world" {
		t.Fatalf("модули: %v", names)
	}

	config.Use(map[string]config.Section{"health": section(t, `{"period":"2s"}`)})
	_, err = buildModules(deps{})
	if err == nil || !strings.Contains(err.Error(), "health") {
		t.Fatalf("ошибка настроек: %v", err)
	}
}
