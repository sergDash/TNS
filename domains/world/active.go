package world

import (
	"os"
	"path/filepath"
)

// Выбор открытого мира хранится полем active в настройках модуля
// (config/world.json) и пишется через config.Section. Здесь остаётся только
// сверка выбора с диском: что считается миром и как миры называются.

// worldSlugs перечисляет миры на диске. Миром считается папка с базой
// внутри: каталог, оставшийся от прерванного рождения, в список не попадает.
// Порядок — по имени папки, чтобы выбор при одном мире не зависел от
// порядка чтения каталога.
func worldSlugs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "world.db")); err != nil {
			continue
		}
		out = append(out, e.Name())
	}
	return out, nil
}
