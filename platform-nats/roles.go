// Package natsroles is the single source of truth for who may say what on NATS
// (DESIGN.md, ADR-001).
//
// Every role below is an NKey in the server configuration with an exact list of
// subjects it may publish to and subscribe to. Only allow lists are used: a
// wildcard subscription that overlaps a deny is silently filtered by the
// server rather than rejected, so a deny list would look safe and not be.
//
// The subjects come from the contract packages, not from string literals, so a
// subject renamed in a contract changes the permission with it instead of
// leaving the old name allowed.
package natsroles

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	posterv1 "github.com/mrjvadi/platform-contracts/poster/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

// Role is one identity on the bus.
type Role struct {
	// Name is the file and key name: "creator", "agent-s1".
	Name string
	// Publish are the subjects the role may publish to.
	Publish []string
	// Subscribe are the subjects the role may subscribe to. An entry of the
	// form "subject queue" allows subscribing only as a member of that queue
	// group, so a role cannot listen to a responder subject as a plain
	// subscriber and read requests that another instance should answer.
	Subscribe []string
	// AllowResponses lets the role reply to the reply subject of a message it
	// received, without any publish right on _INBOX. Every responder has it.
	AllowResponses bool
	// InboxPrefix is set for a role that makes requests: its replies arrive on
	// InboxPrefix.> and nowhere any other role can read them. Empty for roles
	// that never request.
	InboxPrefix string
	// DevOnly marks a role that must never exist in production.
	DevOnly bool
	// IdentityID is the signing identity the role's process runs as when it
	// differs from Name: the full instance id of a product role, whose Name
	// carries only a hash token of it. Empty means the identity is Name.
	IdentityID string
	// Product marks a rented instance's role (or the dev template of one):
	// its env carries PRODUCT_INSTANCE_ID and PRODUCT_SIGNING_KEY, and it is
	// also written under env/instances/ for the agent to hand to that one
	// instance and no other.
	Product bool
}

func inbox(role string) string { return "_INBOX." + role }

// subQueue builds a queue-qualified subscribe entry.
func subQueue(subject, queue string) string { return subject + " " + queue }

func queued(queue string, subjects ...string) []string {
	out := make([]string, len(subjects))
	for i, s := range subjects {
		out[i] = subQueue(s, queue)
	}
	return out
}

func cat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func walletSubjects() []string {
	return []string{
		walletv1.SubjOpen, walletv1.SubjBalance, walletv1.SubjTransfer, walletv1.SubjPay,
		walletv1.SubjHold, walletv1.SubjCapture, walletv1.SubjRelease,
		walletv1.SubjStatement, walletv1.SubjP2P, walletv1.SubjLimits, walletv1.SubjTonQuote,
		walletv1.SubjNoticesClaim, walletv1.SubjNoticesAck,
		walletv1.SubjWithdrawRequest, walletv1.SubjWithdrawals, walletv1.SubjWithdrawCancel,
		walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawClaim,
		walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawTotals,
		walletv1.SubjAdminFinanceOverview, walletv1.SubjAdminLedger, walletv1.SubjAdminLedgerTx, walletv1.SubjAdminRefund,
	}
}

// adminWalletSubjects are the wallet's operator subjects: the withdrawal queue
// and the decision on each request, and the finance section (overview, the
// ledger and its transactions, and refunds). Only the panel holds them. No bot
// role may (see TestNoBotRoleHoldsAnyAdminSubject): a Telegram bot that could
// approve a withdrawal could pay itself.
func adminWalletSubjects() []string {
	return []string{
		walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawClaim,
		walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawTotals,
		walletv1.SubjAdminFinanceOverview, walletv1.SubjAdminLedger,
		walletv1.SubjAdminLedgerTx, walletv1.SubjAdminRefund,
	}
}

// customerCreatorSubjects are creator's customer subjects, without the domain
// writes and without anything operator-only: what the creator Telegram bot may
// ask.
func customerCreatorSubjects() []string {
	return append([]string{
		creatorv1.SubjCatalog, creatorv1.SubjPurchase, creatorv1.SubjPurchases,
		creatorv1.SubjInstances, creatorv1.SubjInstance, creatorv1.SubjRenew,
		creatorv1.SubjRenewalCancel, creatorv1.SubjRenewalResume,
		creatorv1.SubjTopup, creatorv1.SubjTopups,
		creatorv1.SubjTrafficStatus, creatorv1.SubjTrafficPurchase,
		// Customer-chosen versions (UPGRADE-CHOICE.md): asked on the
		// customer's behalf; creator checks that the user owns the instance.
		creatorv1.SubjInstanceVersions, creatorv1.SubjInstanceVersionSet,
	}, packageCustomerSubjects()...)
}

// packageCustomerSubjects are the resource-package subjects a chat may ask:
// see the packages for sale, buy, list, renew, cancel and resume. Creating or
// removing a bot inside a package is not here: creating carries the bot token,
// which must not travel through a Telegram chat, so it is panel only.
func packageCustomerSubjects() []string {
	return []string{
		creatorv1.SubjPackageCatalog, creatorv1.SubjPackageBuy, creatorv1.SubjPackages,
		creatorv1.SubjPackageRenew, creatorv1.SubjPackageRenewalCancel, creatorv1.SubjPackageRenewalResume,
	}
}

// packagePanelSubjects are the package subjects only the panel asks: the bot
// create (token) and remove, and the operator's package plans and a user's
// packages.
func packagePanelSubjects() []string {
	return []string{
		creatorv1.SubjPackageBotCreate, creatorv1.SubjPackageBotRemove,
		creatorv1.SubjAdminPackagePlans, creatorv1.SubjAdminPackagePlanCreate, creatorv1.SubjAdminUserPackages,
	}
}

// reportsPanelSubjects is the operator's trend report: read-only, asked only by
// the panel (never a bot or a product) and answered only by creator.
func reportsPanelSubjects() []string {
	return []string{creatorv1.SubjAdminReports}
}

// rolloutCreatorSubjects are creator's version-upgrade subjects: the versions
// listing, the rollout queries and the commands that start, pause, resume and
// abort a rollout or upgrade or roll back one instance. Operator-only, like
// every admin subject: only the panel asks them (and only creator answers), no
// Telegram bot and no product holds one. They are not in customerCreatorSubjects
// on purpose.
func rolloutCreatorSubjects() []string {
	return []string{
		creatorv1.SubjAdminVersions, creatorv1.SubjAdminVersionPrepare,
		creatorv1.SubjAdminRollouts, creatorv1.SubjAdminRollout,
		creatorv1.SubjAdminRolloutStart, creatorv1.SubjAdminRolloutPause,
		creatorv1.SubjAdminRolloutResume, creatorv1.SubjAdminRolloutAbort,
		creatorv1.SubjAdminInstanceUpgrade, creatorv1.SubjAdminInstanceRollback,
		// Which releases customers see: dev, released, withdrawn, the label,
		// deleting an unused one, and moving a plan to another release.
		creatorv1.SubjAdminVersionState, creatorv1.SubjAdminVersionLabel,
		creatorv1.SubjAdminVersionDelete, creatorv1.SubjAdminPlanVersion,
		creatorv1.SubjAdminVersionKind, creatorv1.SubjAdminProductAutoFixes,
	}
}

// consoleCreatorSubjects are creator's customer and operator subjects: what
// the console (panel) may ask.
func consoleCreatorSubjects() []string {
	return append([]string{
		creatorv1.SubjCatalog, creatorv1.SubjPurchase, creatorv1.SubjPurchases,
		creatorv1.SubjInstances, creatorv1.SubjInstance, creatorv1.SubjRenew,
		creatorv1.SubjRenewalCancel, creatorv1.SubjRenewalResume,
		creatorv1.SubjTopup, creatorv1.SubjTopups,
		creatorv1.SubjInstanceVersions, creatorv1.SubjInstanceVersionSet,
		creatorv1.SubjInstanceCheck, creatorv1.SubjInstanceRestart, creatorv1.SubjInstanceNames,
		// «تعویض ربات»: the customer's new bot token. Panel only, not in
		// customerCreatorSubjects: a token pasted into a Telegram chat stays in
		// that chat's history.
		creatorv1.SubjInstanceToken, creatorv1.SubjInstanceTokenSet,
		creatorv1.SubjDomainAdd, creatorv1.SubjDomainVerify, creatorv1.SubjDomainRemove, creatorv1.SubjDomainMain,
		creatorv1.SubjDomains,
		creatorv1.SubjAdminEdges, creatorv1.SubjAdminEdgeAdd, creatorv1.SubjAdminEdgeJoin,
		creatorv1.SubjAdminEdgeUpdate, creatorv1.SubjAdminEdgeRemove, creatorv1.SubjAdminEdgeSettings,
		creatorv1.SubjAdminStats, creatorv1.SubjAdminInstances, creatorv1.SubjAdminPurchases,
		creatorv1.SubjAdminServers, creatorv1.SubjAdminServerPlacement, creatorv1.SubjAdminTopups, creatorv1.SubjAdminTopupDecide,
		creatorv1.SubjAdminSlots, creatorv1.SubjAdminDeposits, creatorv1.SubjAdminReconciliations,
		creatorv1.SubjAdminCatalog, creatorv1.SubjAdminPlanCreate, creatorv1.SubjAdminCatalogVisibility,
		creatorv1.SubjTrafficStatus, creatorv1.SubjTrafficPurchase, creatorv1.SubjAdminTraffic, creatorv1.SubjAdminTrafficEdit,
		creatorv1.SubjAdminUsers, creatorv1.SubjAdminUser,
		creatorv1.SubjAdminUserCredit, creatorv1.SubjAdminUserPanel,
		creatorv1.SubjAdminPanelAccess, creatorv1.SubjAdminPanelAdmins, creatorv1.SubjAdminPanelAdminSet,
		creatorv1.SubjAdminPanelAudit, creatorv1.SubjAdminPanelAuditAdd, creatorv1.SubjAdminPanelNotes, creatorv1.SubjAdminPanelNoteAdd,
	}, cat(packageCustomerSubjects(), packagePanelSubjects(), reportsPanelSubjects(), rolloutCreatorSubjects())...)
}

// edgeCreatorSubjects are what only the edge asks: may it get a certificate
// for a host, where does a host go, which edge servers to dial, and what it
// saw of them. Kept out of the console's list so the panel cannot read the
// routing table.
func edgeCreatorSubjects() []string {
	return []string{creatorv1.SubjEdgeAllow, creatorv1.SubjEdgeRoute, creatorv1.SubjEdgeNodes, creatorv1.SubjEdgeReport,
		creatorv1.SubjEdgeStay}
}

// creatorSubjects is everything creator answers.
func creatorSubjects() []string {
	return cat(consoleCreatorSubjects(), edgeCreatorSubjects(), []string{creatorv1.SubjUserStart, creatorv1.SubjInstanceFind, creatorv1.SubjTrafficReport, entitlementGetSubject})
}

func adsSubjects() []string {
	return append(append(append([]string{
		adsv1.SubjCategories, adsv1.SubjSaveCategory, adsv1.SubjCampaigns, adsv1.SubjSaveCampaign,
		adsv1.SubjSettings, adsv1.SubjSaveSettings, adsv1.SubjSettlements, adsv1.SubjStats,
		adsv1.SubjSettleNow, adsv1.SubjReleaseSettlement, adsv1.SubjVoidSettlement,
		adsv1.SubjInstance, adsv1.SubjSetCategory,
		adsv1.SubjMyCampaigns, adsv1.SubjCreateCampaign, adsv1.SubjFundCampaign,
		adsv1.SubjPauseCampaign, adsv1.SubjDeleteCampaign, adsv1.SubjDecideCampaign,
		adsv1.SubjCampaignLink,
		adsv1.SubjReadiness, adsv1.SubjMemberPool, adsv1.SubjCreativeGet,
	}, adsv1.OperatorSubjects()...), adsv1.OwnerSubjects()...), adsv1.ReportSubjects()...)
}

// publisherEvents are what the ads service listens to from the bots that
// serve publishers' chats. Each bot kind publishes only its own subset.
func publisherEvents() []string {
	return []string{
		publisherv1.SubjChatSeen, publisherv1.SubjChatMembers, publisherv1.SubjPostDone,
		publisherv1.SubjJoin, publisherv1.SubjGroupActivity, publisherv1.SubjAskAnswer,
	}
}

// publisherRequests are the per-bot request subjects of one bot kind.
func publisherRequests(kind string) []string {
	return []string{publisherv1.PostPattern(kind), publisherv1.UnpostPattern(kind), publisherv1.AskPattern(kind)}
}

// agentCommands are the commands creator may send to one server. upgrade and
// job are creator-only like the rest: no other role publishes any
// svc.v1.agent.* subject, so a product or a bot cannot upgrade, roll back or
// run a job on any server.
var agentCommands = []string{
	agentv1.CmdProvision, agentv1.CmdTeardown, agentv1.CmdStatus, agentv1.CmdReconfigure,
	agentv1.CmdUpgrade, agentv1.CmdJob, agentv1.CmdRestart,
}

// AgentRoleName is the role of the agent on one server.
func AgentRoleName(server string) string { return "agent-" + server }

// ValidServerID reports whether a server id can be one subject token. An id
// with a dot, a wildcard or a space would widen the agent's subscription past
// its own server, which is the one thing its role exists to prevent.
func ValidServerID(id string) error {
	if id == "" {
		return fmt.Errorf("natsroles: empty server id")
	}
	if strings.ContainsAny(id, ".*> \t\r\n\"'#{}[]=,;") {
		return fmt.Errorf("natsroles: server id %q is not a single literal subject token", id)
	}
	return nil
}

// Agent is the role of the agent on one server. It hears only that server's
// commands, so an agent cannot take another server's provision request.
func Agent(server string) (Role, error) {
	if err := ValidServerID(server); err != nil {
		return Role{}, err
	}
	var subs []string
	for _, c := range agentCommands {
		subs = append(subs, subQueue(agentv1.Subject(server, c), agentv1.SubjQueue))
	}
	// Read-only, and asked by monitord alone: not one of agentCommands, so
	// creator gets no publish right on it and monitord none on a command.
	subs = append(subs, subQueue(monitorv1.ObserveSubject(server), monitorv1.ObserveQueue))
	return Role{
		Name:           AgentRoleName(server),
		Publish:        []string{agentv1.SubjHeartbeat},
		Subscribe:      subs,
		AllowResponses: true,
	}, nil
}

func wallet() Role {
	return Role{
		Name: "wallet",
		Subscribe: cat(
			queued(walletv1.SubjQueue, walletSubjects()...),
			[]string{inbox("wallet") + ".>"},
		),
		// The one Toman-to-TON path: wallet asks baseprog's currency
		// service for the live TON rate; the reply lands in its inbox.
		Publish:        []string{"svc.v1.currency.symbol"},
		AllowResponses: true,
		InboxPrefix:    inbox("wallet"),
	}
}

func creator() Role {
	var pub []string
	for _, c := range agentCommands {
		pub = append(pub, agentv1.Subject("*", c))
	}
	pub = append(pub,
		walletv1.SubjHold, walletv1.SubjCapture, walletv1.SubjRelease,
		walletv1.SubjTransfer, walletv1.SubjBalance, walletv1.SubjTonQuote,
		// The reconciler needs to know how much TON is waiting for an
		// operator, to tell a payout from a loss. This subject only carries
		// totals; creator cannot list or decide withdrawals.
		walletv1.SubjAdminWithdrawTotals,
		// «the edge servers changed»: edged asks for the list again.
		creatorv1.EvtEdgesChanged, entitlementChangedPrefix+"*",
		// Its notices are sent with creatorbot's and walletbot's tokens.
		pbotv1.SubjToken(pbotv1.Creator), pbotv1.SubjToken(pbotv1.Wallet), pbotv1.SubjNames)
	return Role{
		Name: "creator",
		Subscribe: cat(
			queued(creatorv1.SubjQueue, creatorSubjects()...),
			// Asked by monitord alone.
			queued(creatorv1.SubjQueue, creatorv1.SubjEdgeHealth),
			// Heartbeats are consumed in a queue group so that several creator
			// replicas do not each record the same beat.
			queued(creatorv1.SubjQueue, agentv1.SubjHeartbeat),
			[]string{inbox("creator") + ".>"},
		),
		Publish:        pub,
		AllowResponses: true,
		InboxPrefix:    inbox("creator"),
	}
}

func memberbot() Role {
	return Role{
		Name: "memberbot",
		Subscribe: cat(
			queued(memberv1.SubjQueue,
				memberv1.SubjCheck, memberv1.SubjStanding, memberv1.SubjSuggest, memberv1.SubjAdminPool,
				// The operator's changes to the pool; the panel alone sends them.
				memberv1.SubjAdminPoolAdd, memberv1.SubjAdminPoolTest, memberv1.SubjAdminPoolPreview,
				memberv1.SubjAdminPoolRemove, memberv1.SubjAdminPoolSuggest,
				// Poster roles, probes and the switch; the panel alone.
				memberv1.SubjAdminPoolRoles, memberv1.SubjAdminPoolProbe, memberv1.SubjAdminPoolPoster,
				// Invite links in the advertiser's channel.
				memberv1.SubjLinkCreate, memberv1.SubjLinkRevoke),
			// Posting through helpers, asked by products.
			queued(memberv1.SubjQueue, posterSubjects()...),
			// Publisher posts, removals and approval asks for the member kind only.
			queued(memberv1.SubjQueue, publisherRequests(publisherv1.BotMember)...),
			// ads confirms joins and coverage changes; the member-bot keeps
			// them until it does.
			[]string{inbox("memberbot") + ".>"},
		),
		// The pool member-bots also serve channel publishers: they post for ads and
		// report joins. Their request subjects are per bot id within the member kind only.
		Publish: []string{
			memberv1.SubjStandingChanged,
			// Asks ads before approving a shared-link join request
			// (LAW-ADS-LINK-01); only ads answers it.
			memberv1.SubjJoinDecide,
			publisherv1.SubjChatSeen, publisherv1.SubjChatMembers, publisherv1.SubjPostDone,
			publisherv1.SubjJoin, publisherv1.SubjAskAnswer,
			// Who owns the instance a poster request names.
			creatorv1.SubjInstance,
		},
		AllowResponses: true,
		InboxPrefix:    inbox("memberbot"),
	}
}

// posterSubjects are what a product asks a helper bot (poster/v1).
func posterSubjects() []string {
	return []string{posterv1.SubjEnroll, posterv1.SubjStatus, posterv1.SubjSuggest, posterv1.SubjChats,
		posterv1.SubjStanding, posterv1.SubjMedia, posterv1.SubjPost, posterv1.SubjEdit, posterv1.SubjDelete,
		posterv1.SubjPin, posterv1.SubjSend}
}

// groupwatch is the group-watcher bot: it joins publishers' groups, measures
// them without keeping text, posts and removes ads, and asks owners for approval.
func groupwatch() Role {
	return Role{
		Name:      "groupwatch",
		Subscribe: queued(publisherv1.QueueGroupWatch, publisherRequests(publisherv1.BotGroup)...),
		Publish: []string{
			publisherv1.SubjChatSeen, publisherv1.SubjChatMembers, publisherv1.SubjPostDone,
			publisherv1.SubjAskAnswer, publisherv1.SubjGroupActivity,
		},
		AllowResponses: true,
	}
}

func ads() Role {
	return Role{
		Name: "ads",
		Subscribe: cat(
			queued(sponsorv1.SubjQueue, sponsorv1.SubjSlots, sponsorv1.SubjMembership, sponsorv1.SubjView,
				// The click intent of a campaign's one shared link
				// (LAW-ADS-LINK-01), reported by the origin product.
				sponsorv1.SubjJoinIntent),
			queued(adsv1.SubjQueue, adsSubjects()...),
			// The member-bot asks before approving a shared-link join
			// request; ads alone holds the intents and decides.
			queued(adsv1.SubjQueue, memberv1.SubjJoinDecide),
			// One ads worker reacts to each change, not every replica.
			queued(adsv1.SubjQueue, memberv1.SubjStandingChanged),
			queued(adsv1.SubjQueue, publisherEvents()...),
			[]string{inbox("ads") + ".>"},
		),
		Publish: []string{
			creatorv1.SubjInstance, walletv1.SubjTransfer, walletv1.SubjBalance,
			memberv1.SubjCheck, memberv1.SubjStanding, memberv1.SubjSuggest,
			memberv1.SubjLinkCreate, memberv1.SubjLinkRevoke,
			// Publisher posts, removals and approval asks, per bot kind.
			publisherv1.PostPattern(publisherv1.BotMember), publisherv1.UnpostPattern(publisherv1.BotMember), publisherv1.AskPattern(publisherv1.BotMember),
			publisherv1.PostPattern(publisherv1.BotGroup), publisherv1.UnpostPattern(publisherv1.BotGroup), publisherv1.AskPattern(publisherv1.BotGroup),
			// Proxied for the panel: tokens never leave memberbot, and the panel
			// does not talk to it directly.
			memberv1.SubjAdminPool,
			pbotv1.SubjToken(pbotv1.Ads), // decision notices use adsbot's token
			pbotv1.SubjNames,             // links in them follow the bot
		},
		AllowResponses: true,
		InboxPrefix:    inbox("ads"),
	}
}

func panel() Role {
	return Role{
		Name: "panel",
		// The key resolver: bots ask the panel for service-key values. Queued, so
		// the panel cannot be read as a plain subscriber by a second instance
		// of itself nobody meant to run, and it may reply to what it received.
		Subscribe:      cat([]string{inbox("panel") + ".>"}, queued(panelv1.SubjQueue, panelv1.SubjKeysResolve)),
		AllowResponses: true,
		// Listed, not "svc.v1.creator.>": the wildcard would also let the
		// console ask the edge's routing questions.
		Publish: cat(consoleCreatorSubjects(), adminWalletSubjects(), tgagentv1.AdminSubjects(), archivev1.AdminSubjects(),
			[]string{memberv1.SubjAdminPoolAdd, memberv1.SubjAdminPoolTest, memberv1.SubjAdminPoolPreview,
				memberv1.SubjAdminPoolRemove, memberv1.SubjAdminPoolSuggest,
				memberv1.SubjAdminPoolRoles, memberv1.SubjAdminPoolProbe, memberv1.SubjAdminPoolPoster},
			[]string{"svc.v1.ads.>", memberv1.SubjAdminPool, walletv1.SubjBalance, walletv1.SubjStatement, walletv1.SubjWithdrawals, walletv1.SubjLimits, walletv1.SubjTonQuote},
			monitorv1.AllSubjects(),
			aiv1.PanelSubjects(),
			[]string{pbotv1.SubjToken(pbotv1.Creator), pbotv1.SubjNames}), // the login is creatorbot's
		InboxPrefix: inbox("panel"),
	}
}

// tgagent is the daemon that holds Telegram user accounts. It answers its own
// subjects only; the admin ones (login secrets among them) are heard by nobody
// else and published by nobody but the panel.
func tgagent() Role {
	return Role{
		Name:           "tgagent",
		Subscribe:      queued(tgagentv1.SubjQueue, tgagentv1.AllSubjects()...),
		AllowResponses: true,
	}
}

// mediaarchive is the shared archive service. It answers the catalog query and
// the operator's archive subjects, and acts through a tgagent account over the
// call subject (a request, so it has an inbox). It holds no other right.
func mediaarchive() Role {
	return Role{
		Name:           "mediaarchive",
		Subscribe:      cat(queued(archivev1.SubjQueue, archivev1.AllSubjects()...), []string{inbox("mediaarchive") + ".>"}),
		Publish:        []string{tgagentv1.SubjCall},
		AllowResponses: true,
		InboxPrefix:    inbox("mediaarchive"),
	}
}

// aigate is the AI service. It answers the products' chat and status and the
// panel's switch and operator subjects; it asks creator who owns a bot and
// moves that owner's money through wallet holds, nothing else of the wallet.
func aigate() Role {
	return Role{
		Name:      "aigate",
		Subscribe: cat(queued(aiv1.SubjQueue, aiv1.AllSubjects()...), []string{inbox("aigate") + ".>"}),
		Publish: []string{creatorv1.SubjInstance, walletv1.SubjBalance, walletv1.SubjHold,
			walletv1.SubjCapture, walletv1.SubjRelease},
		AllowResponses: true,
		InboxPrefix:    inbox("aigate"),
	}
}

// tgagentClient is what the MCP server and project services use to act through
// an account: the call subject and nothing administrative.
func tgagentClient() Role {
	return Role{
		Name:        "tgagent-client",
		Subscribe:   []string{inbox("tgagent-client") + ".>"},
		Publish:     []string{tgagentv1.SubjCall},
		InboxPrefix: inbox("tgagent-client"),
	}
}

// walletbot is the Telegram wallet bot. It is the most exposed service on the
// platform, so its role is the narrowest: the user-facing wallet subjects and
// nothing that moves money by general rule. Never Transfer, Pay, Hold, Capture
// or Release (the wallet refuses it on those too), never an admin subject, no
// edge, no domain writes. Its top-up requests go to creator, which owns them.
func walletbot() Role {
	return Role{
		Name:      "walletbot",
		Subscribe: []string{inbox("walletbot") + ".>"},
		Publish: []string{
			pbotv1.SubjConfig(pbotv1.Wallet), pbotv1.SubjSeen(pbotv1.Wallet), pbotv1.SubjGate(pbotv1.Wallet),
			pbotv1.SubjBroadcastClaim(pbotv1.Wallet), pbotv1.SubjBroadcastSettle(pbotv1.Wallet),
			pbotv1.SubjToken(pbotv1.Wallet), pbotv1.SubjNames,
			walletv1.SubjOpen, walletv1.SubjBalance, walletv1.SubjStatement, walletv1.SubjP2P, walletv1.SubjLimits, walletv1.SubjTonQuote,
			walletv1.SubjNoticesClaim, walletv1.SubjNoticesAck,
			walletv1.SubjWithdrawRequest, walletv1.SubjWithdrawals, walletv1.SubjWithdrawCancel,
			creatorv1.SubjTopup, creatorv1.SubjTopups, creatorv1.SubjUserStart,
		},
		InboxPrefix: inbox("walletbot"),
	}
}

// creatorbot is the Telegram bot customers buy and manage bots with. It asks
// creator's customer subjects and reads a balance; the purchase itself is
// charged by creator, not by the bot.
func creatorbot() Role {
	return Role{
		Name:      "creatorbot",
		Subscribe: []string{inbox("creatorbot") + ".>"},
		Publish: cat(customerCreatorSubjects(), []string{
			walletv1.SubjBalance, creatorv1.SubjUserStart, pbotv1.SubjToken(pbotv1.Creator), pbotv1.SubjNames,
			pbotv1.SubjConfig(pbotv1.Creator), pbotv1.SubjSeen(pbotv1.Creator), pbotv1.SubjGate(pbotv1.Creator),
			pbotv1.SubjBroadcastClaim(pbotv1.Creator), pbotv1.SubjBroadcastSettle(pbotv1.Creator),
		}),
		InboxPrefix: inbox("creatorbot"),
	}
}

// adsbot is the Telegram bot advertisers run campaigns from.
func adsbot() Role {
	return Role{
		Name:      "adsbot",
		Subscribe: []string{inbox("adsbot") + ".>"},
		Publish: []string{
			pbotv1.SubjConfig(pbotv1.Ads), pbotv1.SubjSeen(pbotv1.Ads), pbotv1.SubjGate(pbotv1.Ads),
			pbotv1.SubjBroadcastClaim(pbotv1.Ads), pbotv1.SubjBroadcastSettle(pbotv1.Ads),
			adsv1.SubjMyCampaigns, adsv1.SubjCreateCampaign, adsv1.SubjFundCampaign,
			adsv1.SubjPauseCampaign, adsv1.SubjDeleteCampaign, adsv1.SubjReadiness,
			// The advertiser's own shared link, or empty for a system one.
			adsv1.SubjCampaignLink,
			adsv1.SubjReports, adsv1.SubjReport,
			walletv1.SubjBalance, pbotv1.SubjToken(pbotv1.Ads), pbotv1.SubjNames,
		},
		InboxPrefix: inbox("adsbot"),
	}
}

// edge is the public HTTPS edge (edged). It asks creator about hosts and edge
// servers, hears that the servers changed, and does nothing else; the products
// it proxies to are reached over HTTP on the product network, not over NATS.
func edge() Role {
	return Role{
		Name:        "edge",
		Subscribe:   cat([]string{inbox("edge") + ".>"}, queued("edge", creatorv1.EvtEdgesChanged)),
		Publish:     edgeCreatorSubjects(),
		InboxPrefix: inbox("edge"),
	}
}

// InstanceToken is the one name a rented instance gets wherever the id
// itself cannot go: the role name, the seed and env file names and the
// inbox subject. Instance ids carry a colon ("inst:pur_..."), which no file
// name or inbox token may hold, and replacing ':' with '-' would make
// "inst:a" and "inst-a" the same name. It is "inst-" + the first 24 hex
// digits of sha256(id), exactly the agent's LocalName, so the agent finds
// this instance's identity file by the name it already uses for it.
func InstanceToken(instance string) string {
	sum := sha256.Sum256([]byte(instance))
	return "inst-" + hex.EncodeToString(sum[:])[:24]
}

// ProductRoleName is the bus role of one rented instance. The role is named
// for the instance's token, so its inbox is its own and no other instance
// can read it (LAW-SECCLOSE-03); the entitlement subject keeps the raw id.
func ProductRoleName(instance string) string { return "product-" + InstanceToken(instance) }

// ValidInstanceID reports whether an instance id can be one entitlement
// subject token and one identity id. A colon is part of the id creator
// issues ("inst:pur_...") and stays; a dot, wildcard, space or slash would
// widen the instance's entitlement subscription past itself, or name a
// path, and is refused.
func ValidInstanceID(id string) error {
	if id == "" || len(id) > 96 {
		return fmt.Errorf("natsroles: empty or over-long instance id")
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == ':') {
			return fmt.Errorf("natsroles: instance id %q is not a single literal subject token", id)
		}
	}
	return nil
}

// entitlement subjects a product instance uses, named here because the
// plantype contract lives in the products kit, which this module cannot
// import. The instance publishes its own get and hears only its own change
// event.
const (
	entitlementGetSubject    = "svc.v1.creator.entitlement.get"
	entitlementChangedPrefix = "evt.v1.creator.entitlement.changed."
)

// Product is the role of one rented product instance. It can ask the
// questions a product has to ask and answer on the link subjects that a
// customer's bots use to talk to each other. The link subscription is queued
// and shared, so the signed link message (a key only the two paired bots
// hold) plus the transport signature under this instance's own key are what
// tell instances apart there; the inbox and entitlement subjects are this
// instance's alone.
func Product(instance string) (Role, error) {
	if err := ValidInstanceID(instance); err != nil {
		return Role{}, err
	}
	token := InstanceToken(instance)
	return Role{
		Name:       ProductRoleName(instance),
		IdentityID: instance,
		Product:    true,
		Subscribe: cat([]string{inbox(token) + ".>", entitlementChangedPrefix + instance},
			queued(linkv1.SubjQueue, linkv1.SubjAll)),
		Publish: cat([]string{creatorv1.SubjTrafficReport, memberv1.SubjCheck, sponsorv1.SubjSlots, sponsorv1.SubjMembership, sponsorv1.SubjView, sponsorv1.SubjJoinIntent, panelv1.SubjKeysResolve, linkv1.SubjAll, archivev1.SubjCatalog, emojiv1.SubjSearch, entitlementGetSubject},
			aiv1.ProductSubjects(), posterSubjects()),
		AllowResponses: true,
		InboxPrefix:    inbox(token),
	}, nil
}

// productDev is the shared product template for local fake-data tests only.
// It is never issued to a real instance: production instances get Product.
func productDev() Role {
	r, _ := Product("dev-instance")
	r.Name = "product"
	r.DevOnly = true
	return r
}

// platformbots holds the switches and users of the platform's own bots. It
// answers those three bots (they poll; a bot listens only on its inbox) and
// asks no other service anything.
func platformbots() Role {
	subscribe := []string{inbox("platformbots") + ".>"}
	for _, bot := range pbotv1.Bots() {
		subscribe = append(subscribe, queued("platformbots", pbotv1.SubjConfig(bot), pbotv1.SubjSeen(bot), pbotv1.SubjGate(bot),
			pbotv1.SubjBroadcastClaim(bot), pbotv1.SubjBroadcastSettle(bot))...)
	}
	for _, bot := range pbotv1.TokenBots() {
		subscribe = append(subscribe, queued("platformbots", pbotv1.SubjToken(bot))...)
	}
	subscribe = append(subscribe, queued("platformbots", pbotv1.SubjNames)...)
	return Role{
		Name:      "platformbots",
		Subscribe: subscribe,
		// Forced join: the pool member-bot answers who is in a channel, so no
		// bot's token is needed for that. The pool is listed so that none of
		// its bots is saved as a platform bot.
		Publish:        []string{memberv1.SubjCheck, memberv1.SubjStanding, memberv1.SubjSuggest, memberv1.SubjAdminPool},
		AllowResponses: true,
		InboxPrefix:    inbox("platformbots"),
	}
}

// monitor is monitord: it hears the agents' heartbeats, asks each agent what
// its containers are doing, reads from creator whose bot is whose, and answers
// the panel. It can change nothing on any server and holds no wallet subject.
func monitor() Role {
	return Role{
		Name: "monitor",
		Subscribe: cat(
			queued(monitorv1.Queue, monitorv1.AllSubjects()...),
			queued(monitorv1.Queue, agentv1.SubjHeartbeat),
			[]string{inbox("monitor") + ".>"},
		),
		Publish: []string{
			monitorv1.ObserveSubject("*"), creatorv1.SubjInstances, creatorv1.SubjInstance,
			creatorv1.SubjInstanceFind, creatorv1.SubjInstanceCheck, creatorv1.SubjInstanceRestart,
			creatorv1.SubjInstanceNames, creatorv1.SubjEdgeHealth, pbotv1.SubjToken(pbotv1.Monitor),
		},
		AllowResponses: true,
		InboxPrefix:    inbox("monitor"),
	}
}

// botmanager and apimanager are the legacy managers. They hold their own
// signed identities like every other service (LAW-SECCLOSE-01) and may ask
// the wallet only on svc.v1.wallet.* (LAW-SECCLOSE-05); the legacy pay.*
// subjects are in no role. Their remaining subjects are the legacy deploy,
// license and source-worker lines, named exactly.
func botmanager() Role {
	return Role{
		Name: "botmanager",
		Subscribe: cat(
			queued("managers", "agent.*.heartbeat", "agent.*.result"),
			queued("botmanager", "source.worker.register", "source.worker.update", "source.worker.heartbeat", "freebot.created", "membership.joined"),
			[]string{inbox("botmanager") + ".>"},
		),
		Publish: []string{
			walletv1.SubjBalance, walletv1.SubjPay, walletv1.SubjTransfer,
			"deploy.*", "license.issue", "license.revoke", "license.verify",
			"gateway.register", "gateway.unregister",
		},
		AllowResponses: true,
		InboxPrefix:    inbox("botmanager"),
	}
}

func apimanager() Role {
	return Role{
		Name: "apimanager",
		Subscribe: cat(
			queued("managers", "agent.*.heartbeat", "agent.*.result"),
			[]string{inbox("apimanager") + ".>"},
		),
		Publish: []string{
			walletv1.SubjBalance, walletv1.SubjPay, walletv1.SubjTransfer,
			"deploy.*", "license.issue", "license.revoke", "license.verify",
			"gateway.register", "gateway.unregister",
		},
		AllowResponses: true,
		InboxPrefix:    inbox("apimanager"),
	}
}

// e2e is the role the end-to-end test harness uses to play panel and ads at
// once. NEVER in production: it is the union of two roles' publish rights.
func e2e() Role {
	p, a := panel(), ads()
	return Role{
		Name:        "e2e",
		Publish:     cat(p.Publish, a.Publish),
		Subscribe:   []string{inbox("e2e") + ".>"},
		InboxPrefix: inbox("e2e"),
		DevOnly:     true,
	}
}

// For returns every central role for the given servers, in a stable order.
// includeDev adds the dev-only roles. Real instances are added with
// ForInstances; the shared product template exists only as a dev role.
func For(servers []string, includeDev bool) ([]Role, error) {
	return ForInstances(servers, nil, includeDev)
}

// ForInstances is For plus one role per rented instance.
func ForInstances(servers, instances []string, includeDev bool) ([]Role, error) {
	roles := []Role{wallet(), creator()}
	seen := map[string]bool{}
	for _, s := range servers {
		if seen[s] {
			continue
		}
		seen[s] = true
		r, err := Agent(s)
		if err != nil {
			return nil, err
		}
		roles = append(roles, r)
	}
	roles = append(roles, baseprog(), memberbot(), groupwatch(), ads(), panel(), edge(),
		walletbot(), creatorbot(), adsbot(), tgagent(), tgagentClient(), mediaarchive(), aigate(), monitor(), platformbots(), nilops(), nilagent(), emojisearch(), botmanager(), apimanager())
	seenInst := map[string]bool{}
	for _, inst := range instances {
		if seenInst[inst] {
			continue
		}
		seenInst[inst] = true
		r, err := Product(inst)
		if err != nil {
			return nil, err
		}
		roles = append(roles, r)
	}
	if includeDev {
		roles = append(roles, e2e(), productDev())
	}
	return roles, nil
}

// baseprog is the owner's shared base services. It reports the download and
// upload traffic it measured for a requesting project's instance, and asks
// nothing else of creator (LAW-TRAFFIC-01).
func baseprog() Role {
	return Role{
		Name:        "baseprog",
		Subscribe:   []string{inbox("baseprog") + ".>"},
		Publish:     []string{creatorv1.SubjTrafficReport},
		InboxPrefix: inbox("baseprog"),
	}
}

// emojisearch answers the products' custom emoji searches. It may only call
// tgagent, which lets its caller run the emoji search tools and nothing else.
func emojisearch() Role {
	return Role{
		Name:           "emojisearch",
		Subscribe:      []string{subQueue(emojiv1.SubjSearch, emojiv1.Queue), inbox("emojisearch") + ".>"},
		Publish:        []string{tgagentv1.SubjCall},
		AllowResponses: true,
		InboxPrefix:    inbox("emojisearch"),
	}
}
