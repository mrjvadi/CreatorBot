package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestMuseAmbientIsSeparateBoundedAndForgotten(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	for i := 0; i < 45; i++ {
		at := now.Add(time.Duration(i) * time.Millisecond)
		if err := s.AddMuseAmbient(ctx, Talk{-42, ann}, fmt.Sprint(i), at); err != nil {
			t.Fatal(err)
		}
		for _, chat := range []int64{-42, ann} {
			if err := s.AddExchange(ctx, Talk{chat, ann}, "q", "a", nil, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	list, err := s.MuseTurns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ambient, groups, private := 0, 0, 0
	for _, v := range list {
		if v.UserID != ann || (v.Group && v.ChatID != -42) || (!v.Group && v.ChatID != ann) {
			t.Fatalf("wrong inbox identity: %+v", v)
		}
		if v.ID < 0 {
			ambient++
			if !v.Group || v.Answer != "" {
				t.Fatal(v)
			}
		} else if v.Group {
			groups++
		} else {
			private++
		}
	}
	if ambient != 40 || groups != 40 || private != 40 {
		t.Fatal(ambient, groups, private)
	}
	_, history, err := s.History(ctx, Talk{-42, ann})
	if err != nil || len(history) != 60 {
		t.Fatal(len(history), err)
	}
	if err = s.MoveGroup(ctx, -42, -43); err != nil {
		t.Fatal(err)
	}
	if err = s.Forget(ctx, Talk{-43, ann}); err != nil {
		t.Fatal(err)
	}
	list, err = s.MuseTurns(ctx)
	if err != nil || len(list) != 40 {
		t.Fatal(len(list), err)
	}
	if err = s.Erase(ctx, ann); err != nil {
		t.Fatal(err)
	}
	list, err = s.MuseTurns(ctx)
	if err != nil || len(list) != 0 {
		t.Fatal(len(list), err)
	}
	if err = s.AddMuseAmbient(ctx, Talk{-42, bob}, "old", now.AddDate(0, 0, -8)); err != nil {
		t.Fatal(err)
	}
	if err = s.Prune(ctx, 30, now); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = s.pool.QueryRow(ctx, `select count(*) from muse_ambient`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if err = s.AddMuseAmbient(ctx, Talk{-42, bob}, "delete", now); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteGroup(ctx, -42); err != nil {
		t.Fatal(err)
	}
	list, err = s.MuseTurns(ctx)
	if err != nil || len(list) != 0 {
		t.Fatal(len(list), err)
	}
}
