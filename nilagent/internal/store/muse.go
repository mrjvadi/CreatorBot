package store

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/mrjvadi/nilagent/internal/settings"
	"time"
)

type MusePolicy struct {
	Rules    string `json:"rules"`
	Learning string `json:"learning_guide"`
	Review   string `json:"review_guide"`
}

func PolicyOf(s settings.Settings) MusePolicy {
	return MusePolicy{s.Persona.Rules, s.Persona.LearningGuide, s.Persona.ReviewGuide}
}

type MuseTurn struct {
	ChatID     int64     `json:"-"`
	UserID     int64     `json:"-"`
	Thread     string    `json:"thread"`
	Sender     string    `json:"sender"`
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	Group      bool      `json:"group"`
	Question   string    `json:"question"`
	Answer     string    `json:"answer"`
	Suspicious bool      `json:"suspicious"`
}
type MuseRevision struct {
	Version int64      `json:"version"`
	At      time.Time  `json:"at"`
	Before  MusePolicy `json:"before"`
	After   MusePolicy `json:"after"`
}

func (s *Store) MuseTurns(ctx context.Context) ([]MuseTurn, error) {
	return query(ctx, s, "muse turns", func(row pgx.CollectableRow) (MuseTurn, error) {
		var t MuseTurn
		err := row.Scan(&t.ID, &t.At, &t.Group, &t.Question, &t.Answer, &t.ChatID, &t.UserID)
		return t, err
	}, `with ambient as (
 select -id as id,created_at,true as is_group,content as question,''::text as answer,chat_id,user_id
 from muse_ambient where created_at>now()-interval '7 days' order by created_at desc,muse_ambient.id desc limit 40
), group_pairs as (
 select u.id,u.created_at,true as is_group,u.content as question,a.content as answer,u.chat_id,u.user_id
 from turns u join turns a on a.muse_pair=u.muse_pair and a.role='assistant'
 where u.role='user' and u.muse_pair is not null and u.chat_id<0 and u.created_at>now()-interval '7 days'
 order by u.created_at desc,u.id desc limit 40
), private_pairs as (
 select u.id,u.created_at,false as is_group,u.content as question,a.content as answer,u.chat_id,u.user_id
 from turns u join turns a on a.muse_pair=u.muse_pair and a.role='assistant'
 where u.role='user' and u.muse_pair is not null and u.chat_id>0 and u.created_at>now()-interval '7 days'
 order by u.created_at desc,u.id desc limit 40
) select * from (select * from ambient union all select * from group_pairs union all select * from private_pairs) inbox
 order by created_at desc,id desc`)
}
func (s *Store) MuseHistory(ctx context.Context) ([]MuseRevision, error) {
	return query(ctx, s, "muse revisions", pgx.RowToStructByPos[MuseRevision], `select version,at,before_policy,after_policy from muse_changes order by version desc limit 10`)
}
func (s *Store) MuseSave(ctx context.Context, saved settings.Settings, p MusePolicy, now time.Time) error {
	old := PolicyOf(saved)
	saved.Persona.Rules, saved.Persona.LearningGuide, saved.Persona.ReviewGuide = p.Rules, p.Learning, p.Review
	saved.Version++
	doc, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `with changed as (update settings set doc=$1,version=$2,updated_at=$3 where version=$4 returning version)
 insert into muse_changes select version,$3,$5::jsonb,$6::jsonb from changed`, doc, saved.Version, now, saved.Version-1, old, p)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrVersion
	}
	return nil
}

// AddMuseAmbient records received human group text only for the operator inbox.
func (s *Store) AddMuseAmbient(ctx context.Context, t Talk, content string, now time.Time) error {
	return s.exec(ctx, "muse ambient", `insert into muse_ambient(chat_id,user_id,content,created_at) values ($1,$2,$3,$4)`, t.Chat, t.User, content, now)
}
