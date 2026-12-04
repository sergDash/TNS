package models

import (
	"errors"
	"testing"
)

// TestProgressStates — состояния загрузки на проводе остаются значениями
// данных, а не подписями: по ним страница выбирает текст из словаря.
// Проверка держит формат: переименование значения молча оставило бы
// на экране латинское слово вместо подписи.
func TestProgressStates(t *testing.T) {
	prog := newProgressStore()
	prog.ensure("models/weaver", "Модель прозы")

	items, active := prog.snapshot()
	if len(items) != 1 || !active {
		t.Fatalf("после постановки: %+v, active=%v", items, active)
	}
	if items[0].State != "waiting" {
		t.Fatalf("состояние постановки: %q", items[0].State)
	}

	prog.update("models/weaver", 10, 100, stateRunning)
	items, active = prog.snapshot()
	if items[0].State != "running" || !active {
		t.Fatalf("состояние загрузки: %+v, active=%v", items[0], active)
	}

	prog.update("models/weaver", 100, 100, stateDone)
	items, active = prog.snapshot()
	if items[0].State != "done" || active {
		t.Fatalf("состояние готовности: %+v, active=%v", items[0], active)
	}

	prog.fail("models/weaver", errors.New("сумма не сошлась"))
	items, active = prog.snapshot()
	if items[0].State != "failed" || active || items[0].Error == "" {
		t.Fatalf("состояние отказа: %+v, active=%v", items[0], active)
	}
}
