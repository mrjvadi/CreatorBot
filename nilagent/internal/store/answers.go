package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Link is a page an answer came from.
type Link struct {
	Title string `json:"title,omitempty"`
	URL   string `json:"url"`
}

// AnswerData is what an answer's buttons open and its pages.
type AnswerData struct {
	Text      string    `json:"text"`
	More      string    `json:"more,omitempty"`
	Sources   []Link    `json:"sources,omitempty"`
	Next      []string  `json:"next,omitempty"`
	Kind      string    `json:"kind,omitempty"`
	Lang      string    `json:"lang,omitempty"`
	Question  string    `json:"question,omitempty"`
	News      string    `json:"news,omitempty"`
	Items     []string  `json:"items,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

// Answer is one sent answer.
type Answer struct {
	ID      int64
	Chat    int64
	User    int64
	Message int64
	Entry   int64
	Data    AnswerData
	Created time.Time
}

const answerColumns = `id, chat_id, user_id, message_id, entry_id, data, created_at`

func scanAnswer(row pgx.CollectableRow) (Answer, error) {
	var a Answer
	var doc []byte
	if err := row.Scan(&a.ID, &a.Chat, &a.User, &a.Message, &a.Entry, &doc, &a.Created); err != nil {
		return a, err
	}
	return a, json.Unmarshal(doc, &a.Data)
}

// SaveAnswer records an answer before it is sent, so that its buttons know it.
func (s *Store) SaveAnswer(ctx context.Context, a Answer) (int64, error) {
	doc, err := json.Marshal(a.Data)
	if err != nil {
		return 0, fmt.Errorf("store: answer: %w", err)
	}
	var id int64
	err = s.pool.QueryRow(ctx, `insert into answers (chat_id, user_id, message_id, entry_id, data, created_at)
		values ($1, $2, $3, $4, $5, $6) returning id`, a.Chat, a.User, a.Message, a.Entry, doc, a.Created).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("store: answer: %w", err)
	}
	return id, nil
}

// AnswerSent keeps the message an answer went out in.
func (s *Store) AnswerSent(ctx context.Context, id, message int64) error {
	return s.exec(ctx, "answer sent", `update answers set message_id = $2 where id = $1`, id, message)
}

func (s *Store) oneAnswer(ctx context.Context, where string, args ...any) (Answer, error) {
	got, err := query(ctx, s, "answer", scanAnswer, `select `+answerColumns+` from answers where `+where+` order by id desc limit 1`, args...)
	if err != nil {
		return Answer{}, err
	}
	if len(got) == 0 {
		return Answer{}, ErrNotFound
	}
	return got[0], nil
}

// AnswerByID reads one answer of a chat.
func (s *Store) AnswerByID(ctx context.Context, chat, id int64) (Answer, error) {
	return s.oneAnswer(ctx, `chat_id = $1 and id = $2`, chat, id)
}

// AnswerByMessage reads the answer sent in a message.
func (s *Store) AnswerByMessage(ctx context.Context, chat, message int64) (Answer, error) {
	return s.oneAnswer(ctx, `chat_id = $1 and message_id = $2 and message_id <> 0`, chat, message)
}

// LastAnswer is the last answer a person had in a chat since a time.
func (s *Store) LastAnswer(ctx context.Context, t Talk, since time.Time) (Answer, error) {
	a, err := s.oneAnswer(ctx, `chat_id = $1 and user_id = $2 and created_at >= $3`, t.Chat, t.User, since)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}
