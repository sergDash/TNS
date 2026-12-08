package world

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Пределы входа хода. Ключ повтора приходит от клиента и нужен только для
// идемпотентности; реплика — текст, который игрок уже набрал. Больше предела —
// признак ошибки клиента, а не длинного хода. Общий размер тела запроса
// ограничен настройкой сервера.
const (
	maxTurnKey    = 128
	maxPlayerText = 4000
)

// TurnRequest — вход хода: реплика игрока и ключ повтора от клиента. Ключ
// присылает клиент, потому что только он знает, что повтор после обрыва
// соединения — это тот же ход, а не новая реплика.
type TurnRequest struct {
	TurnKey    string `json:"turn_key"`
	PlayerText string `json:"player_text"`
}

// Turn — записанный обмен «реплика — ответ». Поля повторяют строку turns;
// Reused — ответ сервера: ход уже был записан и возвращён повторно.
type Turn struct {
	ID         int64  `json:"id"`
	SessionID  int64  `json:"session_id"`
	TurnKey    string `json:"turn_key"`
	PlayerText string `json:"player_text"`
	ReplyText  string `json:"reply_text"`
	LatencyMS  int64  `json:"latency_ms"`
	CreatedAt  string `json:"created_at"`
	Reused     bool   `json:"reused"`
}

// ValidateTurn проверяет вход хода и ничего не пишет. Причины собираются все
// сразу, как в анкете: клиент должен показать их рядом с полями.
func ValidateTurn(req TurnRequest) *ValidationError {
	var fields []FieldError

	if req.TurnKey == "" {
		fields = append(fields, FieldError{Field: "turn_key", Reason: "ключ повтора пустой"})
	} else if len([]rune(req.TurnKey)) > maxTurnKey {
		fields = append(fields, FieldError{
			Field:  "turn_key",
			Reason: fmt.Sprintf("не больше %d символов, введено %d", maxTurnKey, len([]rune(req.TurnKey))),
		})
	}

	if req.PlayerText == "" {
		fields = append(fields, FieldError{Field: "player_text", Reason: "реплика пустая"})
	} else if len([]rune(req.PlayerText)) > maxPlayerText {
		fields = append(fields, FieldError{
			Field:  "player_text",
			Reason: fmt.Sprintf("не больше %d символов, введено %d", maxPlayerText, len([]rune(req.PlayerText))),
		})
	}

	if len(fields) > 0 {
		return &ValidationError{Fields: fields}
	}
	return nil
}

// appendTurn записывает обмен в базу мира одной транзакцией: сессию, если она
// ещё не открыта, и строку хода. Повтор с тем же ключом в открытой сессии
// возвращает уже записанный ход — новой строки не появляется.
//
// answer пока пустой: ответ пишет вызывающий, а до подключения модели его нет.
// Сессию открывает первый ход, а не рождение мира: у мира без игры главы нет.
func appendTurn(path string, req TurnRequest, answer string, latencyMS int64, now time.Time) (Turn, error) {
	db, err := openWorld(path)
	if err != nil {
		return Turn{}, err
	}
	defer db.Close()

	tx, err := db.Begin()
	if err != nil {
		return Turn{}, err
	}
	// Коммит делает defer бесполезной работой; Rollback после Commit — no-op.
	defer tx.Rollback()

	sessionID, err := openSessionTx(tx, now)
	if err != nil {
		return Turn{}, fmt.Errorf("сессия: %w", err)
	}

	existing, ok, err := findTurnTx(tx, sessionID, req.TurnKey)
	if err != nil {
		return Turn{}, err
	}
	if ok {
		existing.Reused = true
		return existing, nil
	}

	createdAt := now.Format(time.RFC3339)
	res, err := tx.Exec(`INSERT INTO turns
		(session_id, turn_key, player_text, reply_text, latency_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		sessionID, req.TurnKey, req.PlayerText, answer, latencyMS, createdAt)
	if err != nil {
		return Turn{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Turn{}, err
	}

	if err := tx.Commit(); err != nil {
		return Turn{}, err
	}

	return Turn{
		ID:         id,
		SessionID:  sessionID,
		TurnKey:    req.TurnKey,
		PlayerText: req.PlayerText,
		ReplyText:  answer,
		LatencyMS:  latencyMS,
		CreatedAt:  createdAt,
	}, nil
}

// openSessionTx отдаёт открытую сессию или заводит новую. Открытая — та, у
// которой нет closed_at; ход всегда продолжает последнюю начатую главу.
func openSessionTx(tx *sql.Tx, now time.Time) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM sessions WHERE closed_at IS NULL ORDER BY id DESC LIMIT 1`).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	res, err := tx.Exec(`INSERT INTO sessions (opened_at) VALUES (?)`, now.Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// findTurnTx ищет ход по ключу повтора внутри сессии: ключ уникален в её
// пределах, поэтому одинаковые реплики в разных сессиях не склеиваются.
func findTurnTx(tx *sql.Tx, sessionID int64, turnKey string) (Turn, bool, error) {
	var t Turn
	err := tx.QueryRow(`SELECT id, session_id, turn_key, player_text, reply_text, latency_ms, created_at
		FROM turns WHERE session_id = ? AND turn_key = ?`, sessionID, turnKey).
		Scan(&t.ID, &t.SessionID, &t.TurnKey, &t.PlayerText, &t.ReplyText, &t.LatencyMS, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Turn{}, false, nil
	}
	if err != nil {
		return Turn{}, false, err
	}
	return t, true, nil
}
