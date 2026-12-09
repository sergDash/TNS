// Package health — модуль состояния TNS: один маршрут, по которому видно,
// что процесс жив и какой код в нём запущен. Служб и данных модуль не держит,
// поэтому это первый модуль новой сборки: он проверяет, что каркас работает.
package health

import (
	"fmt"
	"net/http"

	"tns/engine/config"
	"tns/engine/core"
	"tns/engine/version"
)

// module — модуль состояния; данных и служб не держит.
type module struct{}

// New отдаёт модуль для списка в точке сборки. Настройки модуль спрашивает
// сам — config.SectionFor("health"): своих настроек у него нет, поэтому
// любой ключ в config/health.json — ошибка, а не тишина.
func New() (core.Module, error) {
	var none struct{}
	if err := config.SectionFor("health").Decode(&none); err != nil {
		return nil, fmt.Errorf("health: настройки: %w", err)
	}
	return module{}, nil
}

func (module) Name() string { return "health" }

// Register объявляет маршрут. Работу выполняет обработчик, а не регистрация.
func (module) Register(r core.Registry) error {
	r.HTTP("GET", "/api/health", handle)
	return nil
}

// health — снимок состояния процесса для интерфейса.
// Поля JSON и имена полей стейта фронта совпадают: меняются вместе.
// Version — версия сборки: по ней видно, какой код запущен.
type health struct {
	OK      bool   `json:"ok"`
	Status  string `json:"status"`
	Version string `json:"version"`
}

func handle(*http.Request) (any, error) {
	return health{OK: true, Status: "сервер ответил", Version: version.String()}, nil
}
