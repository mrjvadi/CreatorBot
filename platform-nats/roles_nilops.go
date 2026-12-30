package natsroles

import (
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

// nilops is nilopsd, the only way from the agent to the platform
// (nilagent/SPEC-4.md). It reads the day's figures, users, the newest bots, one bot, the live
// state and the errors, restarts one bot and writes the audit entry. It holds
// no money, deploy, token, access or settings subject.
func nilops() Role {
	return Role{
		Name:      "nilops",
		Subscribe: cat(queued(nilopsv1.Queue, nilopsv1.AllSubjects()...), []string{inbox("nilops") + ".>"}),
		Publish: []string{
			creatorv1.SubjAdminReports, creatorv1.SubjAdminStats, creatorv1.SubjAdminUser, creatorv1.SubjAdminInstances,
			creatorv1.SubjInstanceFind, creatorv1.SubjInstanceRestart, creatorv1.SubjAdminPanelAuditAdd,
			monitorv1.SubjOverview, monitorv1.SubjErrors,
		},
		AllowResponses: true,
		InboxPrefix:    inbox("nilops"),
	}
}

// nilagent is nilagentd. It reads hostile web pages, so its whole right on the
// bus is to ask the broker, and for its own bot's sealed token.
func nilagent() Role {
	return Role{
		Name:        "nilagent",
		Publish:     append(nilopsv1.AllSubjects(), pbotv1.SubjToken(pbotv1.Nil)),
		Subscribe:   []string{inbox("nilagent") + ".>"},
		InboxPrefix: inbox("nilagent"),
	}
}
