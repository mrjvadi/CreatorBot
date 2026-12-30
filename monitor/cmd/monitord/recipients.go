package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/store"
)

var errRecipientsUsage = errors.New("usage: monitord recipients [group <chat id>... | allow <user id>... | group none | allow none]")

// recipients lets an operator on the server name the alert group and the people
// before the panel page exists. It prints the lists as they are afterwards.
func recipients(ctx context.Context, args []string, out io.Writer) error {
	list, ids, err := parseRecipients(args)
	if err != nil {
		return err
	}
	cfg, err := environment()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer st.Close()
	people, err := st.People(ctx)
	if err != nil {
		return err
	}
	if list != "" {
		if people, err = replaceList(ctx, st, people, list, ids); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(out, "group: %s\nallow: %s\n", joinIDs(people.Chats), joinIDs(people.Allowed))
	return err
}

// replaceList stores one new list, records it and returns what is stored.
func replaceList(ctx context.Context, st *store.Store, people monitorv1.Recipients, list string, ids []int64) (monitorv1.Recipients, error) {
	if list == "group" {
		people.Chats = ids
	} else {
		people.Allowed = ids
	}
	result, setErr := "ok", st.SetPeople(ctx, people)
	if setErr != nil {
		result = "failed"
	}
	action := store.Action{At: time.Now(), UserName: "cli", Action: "recipients", Target: list, Result: result}
	if err := errors.Join(setErr, st.Record(ctx, action)); err != nil {
		return people, err
	}
	return st.People(ctx)
}

// parseRecipients reads "" (show), or which list to replace and with what.
func parseRecipients(args []string) (list string, ids []int64, err error) {
	if len(args) == 0 {
		return "", nil, nil
	}
	if len(args) < 2 || (args[0] != "group" && args[0] != "allow") {
		return "", nil, errRecipientsUsage
	}
	ids = []int64{}
	if len(args) == 2 && args[1] == "none" {
		return args[0], ids, nil
	}
	for _, a := range args[1:] {
		id, err := strconv.ParseInt(a, 10, 64)
		if err != nil {
			return "", nil, errRecipientsUsage
		}
		ids = append(ids, id)
	}
	return args[0], ids, nil
}

func joinIDs(ids []int64) string {
	if len(ids) == 0 {
		return "none"
	}
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(s, " ")
}
