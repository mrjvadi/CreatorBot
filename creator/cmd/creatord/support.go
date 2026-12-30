package main

import (
	"log/slog"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/api"
)

// serveSupport registers the support operations on one customer bot.
func serveSupport(conn *natsx.Conn, svc *api.Support, log *slog.Logger) error {
	for subject, handler := range map[string]natsx.Handler{
		creatorv1.SubjInstanceFind:    handle(svc.Find),
		creatorv1.SubjInstanceCheck:   handle(svc.Check),
		creatorv1.SubjInstanceRestart: handle(svc.Restart),
		creatorv1.SubjInstanceNames:   handle(svc.Names),
	} {
		if err := conn.QueueRespond(subject, creatorv1.SubjQueue, handler); err != nil {
			return err
		}
		log.Info("serving", "subject", subject, "queue", creatorv1.SubjQueue)
	}
	return nil
}
