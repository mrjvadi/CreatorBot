package natsroles_test

import (
	"slices"
	"strings"
	"testing"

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

	natsroles "github.com/mrjvadi/platform-nats"
)

func allRoles(t *testing.T) []natsroles.Role {
	t.Helper()
	roles, err := natsroles.For([]string{"s1", "s2"}, true)
	if err != nil {
		t.Fatal(err)
	}
	return roles
}

func byName(t *testing.T, name string) natsroles.Role {
	t.Helper()
	for _, r := range allRoles(t) {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no role %q", name)
	return natsroles.Role{}
}

func TestEverySubscriptionToAResponderSubjectIsQueueQualified(t *testing.T) {
	// A plain subscriber on a responder subject would receive requests meant
	// for the queue and could answer them, so every role that answers must be
	// tied to its queue group. Roles that only listen to _INBOX are exempt.
	for _, r := range allRoles(t) {
		for _, s := range r.Subscribe {
			if strings.HasPrefix(s, "_INBOX.") {
				continue
			}
			// A per-instance entitlement event is heard by that instance
			// alone; queueing it would let one instance steal another's.
			if strings.HasPrefix(s, "evt.v1.creator.entitlement.changed.") {
				continue
			}
			if len(strings.Fields(s)) != 2 {
				t.Errorf("%s: subscribe %q has no queue group", r.Name, s)
			}
		}
	}
}

func TestNoRoleCanPublishOrSubscribeEverything(t *testing.T) {
	for _, r := range allRoles(t) {
		for _, s := range append(append([]string{}, r.Publish...), r.Subscribe...) {
			subj := strings.Fields(s)[0]
			if subj == ">" || subj == "*" || subj == "svc.v1.>" || subj == "evt.v1.>" || subj == "_INBOX.>" {
				t.Errorf("%s holds the over-broad permission %q", r.Name, s)
			}
		}
	}
}

func TestProductCanPublishExactlyTheSubjectsItNeeds(t *testing.T) {
	p := byName(t, "product")
	want := map[string]bool{
		memberv1.SubjCheck: true, sponsorv1.SubjSlots: true, sponsorv1.SubjMembership: true, sponsorv1.SubjView: true, sponsorv1.SubjJoinIntent: true,
		panelv1.SubjKeysResolve: true, linkv1.SubjAll: true, archivev1.SubjCatalog: true,
		creatorv1.SubjTrafficReport: true, "svc.v1.creator.entitlement.get": true, aiv1.SubjChat: true, aiv1.SubjStatus: true, emojiv1.SubjSearch: true,
	}
	for _, subject := range posterRequests() {
		want[subject] = true
	}
	if len(p.Publish) != len(want) {
		t.Fatalf("product publishes %v", p.Publish)
	}
	for _, s := range p.Publish {
		if !want[s] {
			t.Errorf("product may publish %q", s)
		}
	}
}

func TestOnlyTheProductRoleUsesTheLinkSubjects(t *testing.T) {
	for _, r := range allRoles(t) {
		var pub, sub bool
		for _, s := range r.Publish {
			pub = pub || strings.HasPrefix(s, linkv1.SubjPrefix+".")
		}
		for _, s := range r.Subscribe {
			sub = sub || strings.HasPrefix(s, linkv1.SubjPrefix+".")
		}
		if pub != (r.Name == "product") || sub != (r.Name == "product") {
			t.Errorf("%s: publishes link=%v subscribes link=%v", r.Name, pub, sub)
		}
	}
}

func TestAProductHearsLinkRequestsOnlyInTheLinkQueue(t *testing.T) {
	p := byName(t, "product")
	if !p.AllowResponses {
		t.Error("a product must be allowed to reply to a link request")
	}
	var found int
	for _, s := range p.Subscribe {
		if strings.HasPrefix(s, linkv1.SubjPrefix+".") {
			found++
			if s != linkv1.SubjAll+" "+linkv1.SubjQueue {
				t.Errorf("product subscribes to %q", s)
			}
		}
	}
	if found != 1 {
		t.Errorf("product has %d link subscriptions, want 1", found)
	}
}

func TestAnAgentHearsOnlyItsOwnServersCommands(t *testing.T) {
	for _, server := range []string{"s1", "s2"} {
		r := byName(t, natsroles.AgentRoleName(server))
		for _, s := range r.Subscribe {
			subj := strings.Fields(s)[0]
			if !strings.HasPrefix(subj, agentv1.Service+"."+server+".") || strings.ContainsAny(subj, "*>") {
				t.Errorf("%s may subscribe to %q", r.Name, s)
			}
		}
		want := map[string]bool{}
		for _, c := range []string{agentv1.CmdProvision, agentv1.CmdTeardown, agentv1.CmdStatus, agentv1.CmdReconfigure, agentv1.CmdUpgrade, agentv1.CmdJob, agentv1.CmdRestart} {
			want[agentv1.Subject(server, c)] = true
		}
		want[monitorv1.ObserveSubject(server)] = true
		got := map[string]bool{}
		for _, s := range r.Subscribe {
			got[strings.Fields(s)[0]] = true
		}
		if len(got) != len(want) {
			t.Errorf("%s hears %d commands, want %d", r.Name, len(got), len(want))
		}
		for subj := range want {
			if !got[subj] {
				t.Errorf("%s does not hear %q", r.Name, subj)
			}
		}
		if len(r.Publish) != 1 || r.Publish[0] != agentv1.SubjHeartbeat {
			t.Errorf("%s publishes %v", r.Name, r.Publish)
		}
	}
}

func TestOnlyAgentsMayPublishHeartbeats(t *testing.T) {
	for _, r := range allRoles(t) {
		can := false
		for _, s := range r.Publish {
			if s == agentv1.SubjHeartbeat {
				can = true
			}
		}
		if can != strings.HasPrefix(r.Name, "agent-") {
			t.Errorf("%s heartbeat publish = %v", r.Name, can)
		}
	}
}

func TestEveryRequesterHasItsOwnInbox(t *testing.T) {
	seen := map[string]string{}
	for _, r := range allRoles(t) {
		if r.InboxPrefix == "" {
			for _, s := range r.Subscribe {
				if strings.HasPrefix(s, "_INBOX") {
					t.Errorf("%s listens on %q without an inbox prefix", r.Name, s)
				}
			}
			continue
		}
		want := "_INBOX." + r.Name
		if strings.HasPrefix(r.Name, "product") {
			// An instance inbox is named for the instance, not the role.
			want = "_INBOX." + strings.TrimPrefix(r.InboxPrefix, "_INBOX.")
			if r.Name != "product" && r.InboxPrefix != "_INBOX."+strings.TrimPrefix(r.Name, "product-") {
				t.Errorf("%s inbox prefix %q", r.Name, r.InboxPrefix)
			}
		}
		if r.InboxPrefix != want {
			t.Errorf("%s inbox prefix %q", r.Name, r.InboxPrefix)
		}
		if other, dup := seen[r.InboxPrefix]; dup {
			t.Errorf("%s and %s share an inbox", r.Name, other)
		}
		seen[r.InboxPrefix] = r.Name
		found := false
		for _, s := range r.Subscribe {
			if s == r.InboxPrefix+".>" {
				found = true
			} else if strings.HasPrefix(s, "_INBOX") {
				t.Errorf("%s may read another inbox: %q", r.Name, s)
			}
		}
		if !found {
			t.Errorf("%s cannot read its own inbox", r.Name)
		}
	}
}

func TestEveryRoleThatAnswersMayRespond(t *testing.T) {
	for _, r := range allRoles(t) {
		answers := false
		for _, s := range r.Subscribe {
			// Events (evt.*) are heard, never answered.
			if !strings.HasPrefix(s, "_INBOX.") && !strings.HasPrefix(s, "evt.") {
				answers = true
			}
		}
		if answers != r.AllowResponses {
			t.Errorf("%s: answers=%v allow_responses=%v", r.Name, answers, r.AllowResponses)
		}
	}
}

func TestOnlyDevRolesAreMarkedDevAndTheyAreLeftOutByDefault(t *testing.T) {
	prod, err := natsroles.For([]string{"s1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range prod {
		if r.DevOnly || r.Name == "e2e" {
			t.Errorf("production set contains %s", r.Name)
		}
	}
	if !byName(t, "e2e").DevOnly {
		t.Error("e2e is not marked dev-only")
	}
}

func TestAServerIdThatWidensTheSubscriptionIsRefused(t *testing.T) {
	for _, bad := range []string{"", "a.b", "*", ">", "a b", "a>"} {
		if _, err := natsroles.Agent(bad); err == nil {
			t.Errorf("server id %q accepted", bad)
		}
	}
}

func TestOnlyTheEdgeMayAskForRoutes(t *testing.T) {
	// The routing table says which internal address serves which customer
	// domain; the console has no reason to read it.
	edgeSubj := map[string]bool{creatorv1.SubjEdgeAllow: true, creatorv1.SubjEdgeRoute: true,
		creatorv1.SubjEdgeNodes: true, creatorv1.SubjEdgeReport: true,
		creatorv1.SubjEdgeStay: true}
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if (edgeSubj[s] || s == "svc.v1.creator.>" || s == "svc.v1.creator.edge.>") && r.Name != "edge" {
				t.Errorf("%s may publish %q", r.Name, s)
			}
		}
	}
	e := byName(t, "edge")
	if len(e.Publish) != len(edgeSubj) {
		t.Errorf("edge publishes %v", e.Publish)
	}
	for _, s := range e.Publish {
		if !edgeSubj[s] {
			t.Errorf("edge publishes %q", s)
		}
	}
	if !slices.Contains(e.Subscribe, creatorv1.EvtEdgesChanged+" edge") || !slices.Contains(byName(t, "creator").Publish, creatorv1.EvtEdgesChanged) {
		t.Error("edged is never told that the edge servers changed")
	}
	if e.AllowResponses {
		t.Error("the edge answers nothing on NATS and must not be a responder")
	}
}

func TestOnlyThePanelAsksForTheDepositList(t *testing.T) {
	for _, r := range allRoles(t) {
		has := false
		for _, s := range r.Publish {
			if s == creatorv1.SubjAdminDeposits {
				has = true
			}
		}
		if r.DevOnly {
			continue // dev roles drive every subject
		}
		if has != (r.Name == "panel") {
			t.Errorf("%s publishing %s = %v", r.Name, creatorv1.SubjAdminDeposits, has)
		}
	}
	c := byName(t, "creator")
	found := false
	for _, s := range c.Subscribe {
		if strings.HasPrefix(s, creatorv1.SubjAdminDeposits) {
			found = true
		}
	}
	if !found {
		t.Error("creator does not subscribe to the deposit list")
	}
}

// ── the three Telegram bot roles and the wallet's operator subjects ───────

var botRoles = []string{"walletbot", "creatorbot", "adsbot"}

func subjectsOf(r natsroles.Role) map[string]bool {
	m := map[string]bool{}
	for _, s := range r.Publish {
		m[s] = true
	}
	return m
}

func sameSet(t *testing.T, who string, got map[string]bool, want ...string) {
	t.Helper()
	w := map[string]bool{}
	for _, s := range want {
		w[s] = true
	}
	for s := range got {
		if !w[s] {
			t.Errorf("%s may publish %q and should not", who, s)
		}
	}
	for s := range w {
		if !got[s] {
			t.Errorf("%s may not publish %q and should", who, s)
		}
	}
}

func TestNoBotRoleHoldsAnyAdminSubject(t *testing.T) {
	for _, name := range append(append([]string{}, botRoles...), "product") {
		r := byName(t, name)
		for _, s := range append(append([]string{}, r.Publish...), r.Subscribe...) {
			subj := strings.Fields(s)[0]
			if strings.Contains(subj, ".admin.") || strings.HasSuffix(subj, ".admin") {
				t.Errorf("%s holds the admin subject %q", name, subj)
			}
			for _, adm := range []string{walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawClaim, walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawTotals,
				walletv1.SubjAdminFinanceOverview, walletv1.SubjAdminLedger, walletv1.SubjAdminLedgerTx, walletv1.SubjAdminRefund,
				creatorv1.SubjAdminStats, creatorv1.SubjAdminReports, creatorv1.SubjAdminInstances, creatorv1.SubjAdminPurchases, creatorv1.SubjAdminServers,
				creatorv1.SubjAdminTopups, creatorv1.SubjAdminTopupDecide, creatorv1.SubjAdminSlots, creatorv1.SubjAdminDeposits,
				creatorv1.SubjAdminVersions, creatorv1.SubjAdminVersionPrepare, creatorv1.SubjAdminRollouts, creatorv1.SubjAdminRollout,
				creatorv1.SubjAdminRolloutStart, creatorv1.SubjAdminRolloutPause, creatorv1.SubjAdminRolloutResume, creatorv1.SubjAdminRolloutAbort,
				creatorv1.SubjAdminInstanceUpgrade, creatorv1.SubjAdminInstanceRollback,
				creatorv1.SubjAdminVersionState, creatorv1.SubjAdminVersionLabel, creatorv1.SubjAdminVersionDelete, creatorv1.SubjAdminPlanVersion,
				adsv1.SubjDecideCampaign, adsv1.SubjSettings, adsv1.SubjSaveSettings, adsv1.SubjSettleNow,
				adsv1.SubjReleaseSettlement, adsv1.SubjVoidSettlement, adsv1.SubjSaveCategory, adsv1.SubjSetCategory} {
				if subj == adm {
					t.Errorf("%s holds the operator subject %q", name, adm)
				}
			}
		}
	}
}

func TestOnlyThePanelDecidesWithdrawalsAndCreatorReadsTotals(t *testing.T) {
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		pub := subjectsOf(r)
		for _, s := range []string{walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawClaim, walletv1.SubjAdminWithdrawDecide} {
			if pub[s] != (r.Name == "panel") {
				t.Errorf("%s publishing %s = %v", r.Name, s, pub[s])
			}
		}
		wantTotals := r.Name == "panel" || r.Name == "creator"
		if pub[walletv1.SubjAdminWithdrawTotals] != wantTotals {
			t.Errorf("%s publishing the totals = %v", r.Name, pub[walletv1.SubjAdminWithdrawTotals])
		}
	}
}

// The panel's finance section asks the wallet for its overview, ledger,
// ledger transactions and refunds; only the panel may publish those subjects,
// and no Telegram bot role may hold any of them.
func TestOnlyThePanelPublishesTheWalletFinanceAdminSubjects(t *testing.T) {
	finance := []string{walletv1.SubjAdminFinanceOverview, walletv1.SubjAdminLedger,
		walletv1.SubjAdminLedgerTx, walletv1.SubjAdminRefund}
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		pub := subjectsOf(r)
		for _, s := range finance {
			if pub[s] != (r.Name == "panel") {
				t.Errorf("%s publishing %s = %v", r.Name, s, pub[s])
			}
		}
	}
}

func TestWalletbotPublishesTheUserFacingWalletSubjectsAndNothingElse(t *testing.T) {
	r := byName(t, "walletbot")
	sameSet(t, "walletbot", subjectsOf(r),
		walletv1.SubjOpen, walletv1.SubjBalance, walletv1.SubjStatement, walletv1.SubjP2P, walletv1.SubjLimits, walletv1.SubjTonQuote,
		walletv1.SubjNoticesClaim, walletv1.SubjNoticesAck,
		walletv1.SubjWithdrawRequest, walletv1.SubjWithdrawals, walletv1.SubjWithdrawCancel,
		creatorv1.SubjTopup, creatorv1.SubjTopups, creatorv1.SubjUserStart,
		pbotv1.SubjConfig(pbotv1.Wallet), pbotv1.SubjSeen(pbotv1.Wallet), pbotv1.SubjGate(pbotv1.Wallet),
		pbotv1.SubjBroadcastClaim(pbotv1.Wallet), pbotv1.SubjBroadcastSettle(pbotv1.Wallet),
		pbotv1.SubjToken(pbotv1.Wallet), pbotv1.SubjNames)
	pub := subjectsOf(r)
	for _, s := range []string{walletv1.SubjTransfer, walletv1.SubjPay, walletv1.SubjHold, walletv1.SubjCapture, walletv1.SubjRelease} {
		if pub[s] {
			t.Errorf("walletbot may publish the general money subject %q", s)
		}
	}
}

func TestCreatorbotAsksOnlyTheCustomerSubjects(t *testing.T) {
	r := byName(t, "creatorbot")
	sameSet(t, "creatorbot", subjectsOf(r),
		creatorv1.SubjCatalog, creatorv1.SubjPurchase, creatorv1.SubjPurchases, creatorv1.SubjInstances,
		creatorv1.SubjInstance, creatorv1.SubjRenew, creatorv1.SubjRenewalCancel, creatorv1.SubjRenewalResume,
		creatorv1.SubjTopup, creatorv1.SubjTopups, creatorv1.SubjTrafficStatus, creatorv1.SubjTrafficPurchase, walletv1.SubjBalance,
		creatorv1.SubjInstanceVersions, creatorv1.SubjInstanceVersionSet, creatorv1.SubjUserStart,
		creatorv1.SubjPackageCatalog, creatorv1.SubjPackageBuy, creatorv1.SubjPackages,
		creatorv1.SubjPackageRenew, creatorv1.SubjPackageRenewalCancel, creatorv1.SubjPackageRenewalResume,
		pbotv1.SubjConfig(pbotv1.Creator), pbotv1.SubjSeen(pbotv1.Creator), pbotv1.SubjGate(pbotv1.Creator),
		pbotv1.SubjBroadcastClaim(pbotv1.Creator), pbotv1.SubjBroadcastSettle(pbotv1.Creator),
		pbotv1.SubjToken(pbotv1.Creator), pbotv1.SubjNames)
	pub := subjectsOf(r)
	for _, s := range []string{creatorv1.SubjDomainAdd, creatorv1.SubjDomainVerify, creatorv1.SubjDomainRemove,
		creatorv1.SubjDomainMain, creatorv1.SubjDomains, creatorv1.SubjEdgeAllow, creatorv1.SubjEdgeRoute,
		walletv1.SubjTransfer, walletv1.SubjPay, walletv1.SubjHold, walletv1.SubjP2P, walletv1.SubjWithdrawRequest} {
		if pub[s] {
			t.Errorf("creatorbot may publish %q", s)
		}
	}
}

func TestAdsbotAsksOnlyTheAdvertiserSubjects(t *testing.T) {
	r := byName(t, "adsbot")
	sameSet(t, "adsbot", subjectsOf(r),
		adsv1.SubjMyCampaigns, adsv1.SubjCreateCampaign, adsv1.SubjFundCampaign,
		adsv1.SubjPauseCampaign, adsv1.SubjDeleteCampaign, adsv1.SubjReadiness, adsv1.SubjCampaignLink, adsv1.SubjReports, adsv1.SubjReport, walletv1.SubjBalance,
		pbotv1.SubjConfig(pbotv1.Ads), pbotv1.SubjSeen(pbotv1.Ads), pbotv1.SubjGate(pbotv1.Ads),
		pbotv1.SubjBroadcastClaim(pbotv1.Ads), pbotv1.SubjBroadcastSettle(pbotv1.Ads),
		pbotv1.SubjToken(pbotv1.Ads), pbotv1.SubjNames)
}

func TestEveryBotRoleOnlyListensOnItsOwnInboxAndAnswersNothing(t *testing.T) {
	for _, name := range botRoles {
		r := byName(t, name)
		if r.AllowResponses || r.DevOnly {
			t.Errorf("%s: allow_responses=%v dev=%v", name, r.AllowResponses, r.DevOnly)
		}
		if r.InboxPrefix != "_INBOX."+name {
			t.Errorf("%s: inbox %q", name, r.InboxPrefix)
		}
		if len(r.Subscribe) != 1 || r.Subscribe[0] != r.InboxPrefix+".>" {
			t.Errorf("%s subscribes to %v", name, r.Subscribe)
		}
	}
}

func TestTheBotRolesAreInTheProductionSet(t *testing.T) {
	prod, err := natsroles.For([]string{"s1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, r := range prod {
		have[r.Name] = true
	}
	for _, name := range botRoles {
		if !have[name] {
			t.Errorf("%s is not generated for production", name)
		}
	}
}

func TestTheWalletAnswersEveryWalletSubjectInTheContract(t *testing.T) {
	w := byName(t, "wallet")
	got := map[string]bool{}
	for _, s := range w.Subscribe {
		f := strings.Fields(s)
		if len(f) == 2 && f[1] == walletv1.SubjQueue {
			got[f[0]] = true
		}
	}
	for _, s := range []string{
		walletv1.SubjBalance, walletv1.SubjTransfer, walletv1.SubjPay, walletv1.SubjHold, walletv1.SubjCapture,
		walletv1.SubjRelease, walletv1.SubjStatement, walletv1.SubjP2P, walletv1.SubjLimits, walletv1.SubjNoticesClaim, walletv1.SubjNoticesAck, walletv1.SubjWithdrawRequest,
		walletv1.SubjWithdrawals, walletv1.SubjWithdrawCancel, walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawClaim,
		walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawTotals,
		walletv1.SubjAdminFinanceOverview, walletv1.SubjAdminLedger, walletv1.SubjAdminLedgerTx, walletv1.SubjAdminRefund,
	} {
		if !got[s] {
			t.Errorf("wallet does not subscribe to %s", s)
		}
	}
}

func TestEveryPublishedSubjectHasAResponder(t *testing.T) {
	// A role allowed to ask a subject nobody answers is a dead permission, or
	// a typo that would silently never be served.
	answered := map[string]bool{}
	for _, r := range allRoles(t) {
		for _, s := range r.Subscribe {
			if !strings.HasPrefix(s, "_INBOX.") {
				answered[strings.Fields(s)[0]] = true
			}
		}
	}
	for _, name := range append([]string{"panel"}, botRoles...) {
		for _, s := range byName(t, name).Publish {
			if !answered[s] && !strings.HasSuffix(s, ".>") {
				t.Errorf("%s may publish %q but no role answers it", name, s)
			}
		}
	}
}

func TestOnlyWalletbotAndPanelAskForLimits(t *testing.T) {
	for _, r := range allRoles(t) {
		got := subjectsOf(r)[walletv1.SubjLimits]
		want := r.Name == "walletbot" || r.Name == "panel" || r.Name == "e2e" // e2e is the dev role that may ask everything
		if got != want {
			t.Errorf("role %s publishes limits = %v, want %v", r.Name, got, want)
		}
	}
}

func TestOnlyWalletbotClaimsAndAcknowledgesUserNotices(t *testing.T) {
	// Notices carry a user's id and payout; handing them out is a bot's job
	// and nobody else's, the panel included.
	for _, r := range allRoles(t) {
		for _, s := range []string{walletv1.SubjNoticesClaim, walletv1.SubjNoticesAck} {
			got := subjectsOf(r)[s]
			want := r.Name == "walletbot"
			if got != want {
				t.Errorf("role %s publishes %s = %v, want %v", r.Name, s, got, want)
			}
		}
	}
}

func TestOnlyThePanelMayPublishTheTgagentAdminSubjects(t *testing.T) {
	admin := map[string]bool{}
	for _, s := range tgagentv1.AdminSubjects() {
		admin[s] = true
	}
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if admin[s] && r.Name != "panel" && !r.DevOnly {
				t.Errorf("%s may publish the tgagent admin subject %q", r.Name, s)
			}
			// a wildcard that would cover them
			if strings.HasPrefix("svc.v1.tgagent.admin.x", strings.TrimSuffix(s, ">")) && strings.HasSuffix(s, ">") && r.Name != "panel" && !r.DevOnly {
				t.Errorf("%s publishes %q which covers tgagent admin", r.Name, s)
			}
		}
		for _, e := range r.Subscribe {
			s := strings.Fields(e)[0]
			if admin[s] && r.Name != "tgagent" {
				t.Errorf("%s may subscribe to the tgagent admin subject %q (login secrets)", r.Name, s)
			}
		}
	}
	p := subjectsOf(byName(t, "panel"))
	for s := range admin {
		if !p[s] {
			t.Errorf("panel cannot publish %q", s)
		}
	}
	if p[tgagentv1.SubjCall] {
		t.Error("the panel must not hold the call subject")
	}
}

func TestNoBotOrProductRoleHoldsTheTgagentCallSubject(t *testing.T) {
	for _, name := range append(append([]string{}, botRoles...), "product", "edge", "memberbot", "ads", "creator", "wallet") {
		for _, s := range byName(t, name).Publish {
			if s == tgagentv1.SubjCall || strings.HasPrefix(s, "svc.v1.tgagent") {
				t.Errorf("%s may publish %q", name, s)
			}
		}
	}
	c := byName(t, "tgagent-client")
	sameSet(t, "tgagent-client", subjectsOf(c), tgagentv1.SubjCall)
}

func TestTgagentAnswersEverySubjectOfItsContractInAQueue(t *testing.T) {
	r := byName(t, "tgagent")
	got := map[string]bool{}
	for _, e := range r.Subscribe {
		f := strings.Fields(e)
		if len(f) != 2 || f[1] != tgagentv1.SubjQueue {
			t.Errorf("%q is not queue-qualified", e)
		}
		got[f[0]] = true
	}
	for _, s := range tgagentv1.AllSubjects() {
		if !got[s] {
			t.Errorf("tgagent does not answer %s", s)
		}
	}
	if !r.AllowResponses || len(r.Publish) != 0 {
		t.Error("tgagent must only respond")
	}
}

// ── version upgrades ──────────────────────────────────────────────────────

var rolloutSubjects = []string{
	creatorv1.SubjAdminVersions, creatorv1.SubjAdminVersionPrepare, creatorv1.SubjAdminRollouts, creatorv1.SubjAdminRollout,
	creatorv1.SubjAdminRolloutStart, creatorv1.SubjAdminRolloutPause, creatorv1.SubjAdminRolloutResume, creatorv1.SubjAdminRolloutAbort,
	creatorv1.SubjAdminInstanceUpgrade, creatorv1.SubjAdminInstanceRollback,
	creatorv1.SubjAdminVersionState, creatorv1.SubjAdminVersionLabel, creatorv1.SubjAdminVersionDelete, creatorv1.SubjAdminPlanVersion,
}

func TestOnlyThePanelAsksTheRolloutAndUserAdminSubjects(t *testing.T) {
	subjects := append([]string{
		creatorv1.SubjAdminUsers, creatorv1.SubjAdminUser,
		creatorv1.SubjAdminUserCredit, creatorv1.SubjAdminUserPanel,
	}, rolloutSubjects...)
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue // the e2e role is the panel and ads at once
		}
		pub := subjectsOf(r)
		for _, s := range subjects {
			// The operations broker reads one user and their bots, for an owner.
			reads := r.Name == "nilops" && s == creatorv1.SubjAdminUser
			if pub[s] != (r.Name == "panel" || reads) {
				t.Errorf("%s publishing %s = %v", r.Name, s, pub[s])
			}
		}
	}
	c := byName(t, "creator")
	got := map[string]bool{}
	for _, e := range c.Subscribe {
		f := strings.Fields(e)
		if len(f) == 2 && f[1] == creatorv1.SubjQueue {
			got[f[0]] = true
		}
	}
	for _, s := range subjects {
		if !got[s] {
			t.Errorf("creator does not answer %s in its queue", s)
		}
	}
	// The creator answers them; it never asks them.
	for _, s := range subjects {
		if subjectsOf(c)[s] {
			t.Errorf("creator may publish %s", s)
		}
	}
}

func TestOnlyCreatorCommandsAnAgentToUpgradeOrRunAJob(t *testing.T) {
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		for _, cmd := range []string{agentv1.CmdUpgrade, agentv1.CmdJob} {
			for _, s := range r.Publish {
				isCmd := strings.HasPrefix(s, agentv1.Service+".") && strings.HasSuffix(s, "."+cmd)
				if isCmd && r.Name != "creator" {
					t.Errorf("%s may publish the agent command %q", r.Name, s)
				}
				if s == agentv1.Service+".>" && r.Name != "creator" {
					t.Errorf("%s publishes %q which covers the agent commands", r.Name, s)
				}
			}
		}
	}
	c := byName(t, "creator")
	pub := subjectsOf(c)
	for _, cmd := range []string{agentv1.CmdUpgrade, agentv1.CmdJob} {
		if !pub[agentv1.Subject("*", cmd)] {
			t.Errorf("creator cannot send %s", cmd)
		}
	}
	// Every agent hears both, for its own server only (the generic
	// own-server test also checks the exact set).
	for _, server := range []string{"s1", "s2"} {
		a := byName(t, natsroles.AgentRoleName(server))
		heard := map[string]bool{}
		for _, e := range a.Subscribe {
			heard[strings.Fields(e)[0]] = true
		}
		for _, cmd := range []string{agentv1.CmdUpgrade, agentv1.CmdJob} {
			if !heard[agentv1.Subject(server, cmd)] {
				t.Errorf("%s does not hear %s", a.Name, cmd)
			}
		}
	}
}

func TestTheRolloutSubjectsAreNotInTheCustomerList(t *testing.T) {
	// creatorbot's list is pinned by TestCreatorbotAsksOnlyTheCustomerSubjects;
	// this states the reason: a customer must not start a rollout or a rollback.
	pub := subjectsOf(byName(t, "creatorbot"))
	for _, s := range rolloutSubjects {
		if pub[s] {
			t.Errorf("creatorbot may publish %s", s)
		}
	}
}

func TestTheCustomerVersionSubjectsAreAskedByCreatorbotAndThePanelAndAnsweredByCreator(t *testing.T) {
	for _, subj := range []string{creatorv1.SubjInstanceVersions, creatorv1.SubjInstanceVersionSet} {
		var askers, answerers []string
		for _, r := range allRoles(t) {
			if r.DevOnly {
				continue
			}
			for _, p := range r.Publish {
				if strings.Fields(p)[0] == subj {
					askers = append(askers, r.Name)
				}
			}
			for _, sub := range r.Subscribe {
				if strings.Fields(sub)[0] == subj {
					answerers = append(answerers, r.Name)
				}
			}
		}
		slices.Sort(askers)
		if !slices.Equal(askers, []string{"creatorbot", "panel"}) {
			t.Errorf("%s is asked by %v, want creatorbot and panel", subj, askers)
		}
		if !slices.Equal(answerers, []string{"creator"}) {
			t.Errorf("%s is answered by %v, want creator", subj, answerers)
		}
	}
}

func TestTheTokenSubjectsAreAskedByThePanelOnlyAndAnsweredByCreator(t *testing.T) {
	for _, subj := range []string{creatorv1.SubjInstanceToken, creatorv1.SubjInstanceTokenSet} {
		var askers, answerers []string
		for _, r := range allRoles(t) {
			if r.DevOnly {
				continue
			}
			for _, p := range r.Publish {
				if strings.Fields(p)[0] == subj {
					askers = append(askers, r.Name)
				}
			}
			for _, sub := range r.Subscribe {
				if strings.Fields(sub)[0] == subj {
					answerers = append(answerers, r.Name)
				}
			}
		}
		if !slices.Equal(askers, []string{"panel"}) {
			t.Errorf("%s is asked by %v, want only the panel (creatorbot must not take a token over a chat)", subj, askers)
		}
		if !slices.Equal(answerers, []string{"creator"}) {
			t.Errorf("%s is answered by %v, want creator", subj, answerers)
		}
	}
}

func TestPackageSubjectsAreScopedAndAnsweredByCreator(t *testing.T) {
	panelOnly := []string{creatorv1.SubjPackageBotCreate, creatorv1.SubjPackageBotRemove,
		creatorv1.SubjAdminPackagePlans, creatorv1.SubjAdminPackagePlanCreate, creatorv1.SubjAdminUserPackages}
	chat := []string{creatorv1.SubjPackageCatalog, creatorv1.SubjPackageBuy, creatorv1.SubjPackages,
		creatorv1.SubjPackageRenew, creatorv1.SubjPackageRenewalCancel, creatorv1.SubjPackageRenewalResume}
	for _, subj := range append(append([]string{}, panelOnly...), chat...) {
		var askers, answerers []string
		for _, r := range allRoles(t) {
			if r.DevOnly {
				continue
			}
			for _, p := range r.Publish {
				if strings.Fields(p)[0] == subj {
					askers = append(askers, r.Name)
				}
			}
			for _, sub := range r.Subscribe {
				if strings.Fields(sub)[0] == subj {
					answerers = append(answerers, r.Name)
				}
			}
		}
		slices.Sort(askers)
		want := []string{"creatorbot", "panel"}
		if slices.Contains(panelOnly, subj) {
			want = []string{"panel"}
		}
		if !slices.Equal(askers, want) {
			t.Errorf("%s is asked by %v, want %v (bot tokens never travel through a chat)", subj, askers, want)
		}
		if !slices.Equal(answerers, []string{"creator"}) {
			t.Errorf("%s is answered by %v, want creator", subj, answerers)
		}
	}
}

func TestReportsSubjectIsPanelOnlyAndAnsweredByCreator(t *testing.T) {
	var askers, answerers []string
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		for _, p := range r.Publish {
			if strings.Fields(p)[0] == creatorv1.SubjAdminReports {
				askers = append(askers, r.Name)
			}
		}
		for _, sub := range r.Subscribe {
			if strings.Fields(sub)[0] == creatorv1.SubjAdminReports {
				answerers = append(answerers, r.Name)
			}
		}
	}
	slices.Sort(askers)
	// The operations broker reads today's figures, for an owner.
	if !slices.Equal(askers, []string{"nilops", "panel"}) {
		t.Errorf("%s is asked by %v, want the panel and the broker", creatorv1.SubjAdminReports, askers)
	}
	if !slices.Equal(answerers, []string{"creator"}) {
		t.Errorf("%s is answered by %v, want creator", creatorv1.SubjAdminReports, answerers)
	}
}

func TestServiceKeyResolverIsPanelOnlyAndProductsMayAskIt(t *testing.T) {
	for _, r := range allRoles(t) {
		pub := slices.Contains(r.Publish, panelv1.SubjKeysResolve)
		sub := slices.Contains(r.Subscribe, panelv1.SubjKeysResolve+" "+panelv1.SubjQueue)
		for _, s := range r.Subscribe {
			if strings.Fields(s)[0] == panelv1.SubjKeysResolve && s != panelv1.SubjKeysResolve+" "+panelv1.SubjQueue {
				t.Errorf("%s subscribes to the resolver without the queue: %q", r.Name, s)
			}
		}
		if sub != (r.Name == "panel") {
			t.Errorf("%s answers the key resolver = %v", r.Name, sub)
		}
		// Asked by products (bots); the dev harness is the panel and ads at once, not a product.
		if pub != (r.Name == "product") {
			t.Errorf("%s asks the key resolver = %v", r.Name, pub)
		}
	}
	if !byName(t, "panel").AllowResponses {
		t.Error("the panel must be allowed to reply to resolve requests")
	}
}

// covers reports whether the set allows subject, directly or by an svc.v1.ads.> wildcard.
func covers(set map[string]bool, subject string) bool {
	return set[subject] || (set["svc.v1.ads.>"] && strings.HasPrefix(subject, "svc.v1.ads."))
}

func indexOfSub(r natsroles.Role, subject string) int {
	for i, s := range r.Subscribe {
		if strings.Fields(s)[0] == subject {
			return i
		}
	}
	return -1
}

func subscribes(r natsroles.Role, subject string) bool {
	for _, s := range r.Subscribe {
		if strings.Fields(s)[0] == subject {
			return true
		}
	}
	return false
}

func TestOnlyTheMemberBotServesThePoolSubjectsAndOnlyItPublishesTheEvent(t *testing.T) {
	served := []string{memberv1.SubjStanding, memberv1.SubjSuggest, memberv1.SubjAdminPool}
	for _, r := range allRoles(t) {
		for _, s := range served {
			if got := subscribes(r, s); got != (r.Name == "memberbot") {
				t.Errorf("%s: subscribes %q = %v", r.Name, s, got)
			}
		}
		if got := subjectsOf(r)[memberv1.SubjStandingChanged]; got != (r.Name == "memberbot") {
			t.Errorf("%s: publishes the standing event = %v", r.Name, got)
		}
	}
	sameSet(t, "memberbot", subjectsOf(byName(t, "memberbot")), memberv1.SubjStandingChanged, memberv1.SubjJoinDecide,
		publisherv1.SubjChatSeen, publisherv1.SubjChatMembers, publisherv1.SubjPostDone,
		publisherv1.SubjJoin, publisherv1.SubjAskAnswer, creatorv1.SubjInstance)
}

func posterRequests() []string {
	return []string{posterv1.SubjEnroll, posterv1.SubjStatus, posterv1.SubjSuggest, posterv1.SubjChats,
		posterv1.SubjStanding, posterv1.SubjMedia, posterv1.SubjPost, posterv1.SubjEdit, posterv1.SubjDelete,
		posterv1.SubjPin, posterv1.SubjSend}
}

func TestOnlyProductsAskTheHelpersAndOnlyTheMemberBotAnswers(t *testing.T) {
	for _, r := range allRoles(t) {
		for _, s := range posterRequests() {
			if got := subscribes(r, s); got != (r.Name == "memberbot") {
				t.Errorf("%s: subscribes %q = %v", r.Name, s, got)
			}
			if got := subjectsOf(r)[s]; got != (r.Name == "product") {
				t.Errorf("%s: publishes %q = %v", r.Name, s, got)
			}
		}
		for _, s := range []string{memberv1.SubjAdminPoolRoles, memberv1.SubjAdminPoolProbe, memberv1.SubjAdminPoolPoster} {
			if got := subjectsOf(r)[s]; r.Name != "e2e" && got != (r.Name == "panel") { // e2e plays every client
				t.Errorf("%s: publishes %q = %v", r.Name, s, got)
			}
		}
	}
}

func TestAdsAsksPoolQuestionsAndHearsTheEventButTheOperatorOnlyAsksForThePool(t *testing.T) {
	ads, panel := byName(t, "ads"), byName(t, "panel")
	for _, s := range []string{memberv1.SubjCheck, memberv1.SubjStanding, memberv1.SubjSuggest} {
		if !subjectsOf(ads)[s] {
			t.Errorf("ads cannot publish %q", s)
		}
	}
	if !subjectsOf(ads)[memberv1.SubjAdminPool] {
		t.Error("ads cannot proxy the pool view for the panel")
	}
	for _, s := range []string{adsv1.SubjReadiness, adsv1.SubjMemberPool} {
		if !subscribes(ads, s) || !covers(subjectsOf(panel), s) {
			t.Errorf("%s must be served by ads and asked by the panel", s)
		}
	}
	if !subscribes(ads, memberv1.SubjStandingChanged) || strings.Fields(ads.Subscribe[indexOfSub(ads, memberv1.SubjStandingChanged)])[1] != adsv1.SubjQueue {
		t.Error("ads must hear the standing event in its own queue only")
	}
	if !subscribes(ads, memberv1.SubjStandingChanged) {
		t.Error("ads cannot hear the standing event")
	}
	if !subjectsOf(panel)[memberv1.SubjAdminPool] {
		t.Error("panel cannot ask for the pool")
	}
	for _, s := range []string{memberv1.SubjStanding, memberv1.SubjSuggest, memberv1.SubjCheck} {
		if subjectsOf(panel)[s] {
			t.Errorf("panel may publish %q", s)
		}
	}
	if subscribes(panel, memberv1.SubjStandingChanged) {
		t.Error("panel hears the standing event")
	}
}

func TestOnlyAdsHearsViewsAndOnlyThePanelFetchesCreatives(t *testing.T) {
	heard := false
	for _, s := range byName(t, "ads").Subscribe {
		if strings.HasPrefix(s, sponsorv1.SubjView) {
			heard = true
		}
	}
	if !heard {
		t.Error("ads does not subscribe to view events")
	}
	for _, r := range allRoles(t) {
		for _, s := range r.Publish {
			if s == adsv1.SubjCreativeGet && r.Name != "panel" {
				t.Errorf("%s may fetch creatives", r.Name)
			}
		}
	}
}

// ── publishers ────────────────────────────────────────────────────────────

func queueOf(r natsroles.Role, subject string) string {
	for _, e := range r.Subscribe {
		if f := strings.Fields(e); f[0] == subject && len(f) == 2 {
			return f[1]
		}
	}
	return ""
}

func TestPublisherBotsAnswerOnlyTheirOwnKindInTheirOwnQueue(t *testing.T) {
	mb, gw := byName(t, "memberbot"), byName(t, "groupwatch")
	for _, c := range []struct {
		r     natsroles.Role
		kind  string
		queue string
	}{{mb, publisherv1.BotMember, memberv1.SubjQueue}, {gw, publisherv1.BotGroup, publisherv1.QueueGroupWatch}} {
		for _, s := range []string{publisherv1.PostPattern(c.kind), publisherv1.UnpostPattern(c.kind), publisherv1.AskPattern(c.kind)} {
			if queueOf(c.r, s) != c.queue {
				t.Errorf("%s: %s queue = %q, want %q", c.r.Name, s, queueOf(c.r, s), c.queue)
			}
		}
		other := publisherv1.BotGroup
		if c.kind == publisherv1.BotGroup {
			other = publisherv1.BotMember
		}
		for _, s := range []string{publisherv1.PostPattern(other), publisherv1.UnpostPattern(other), publisherv1.AskPattern(other)} {
			if subscribes(c.r, s) {
				t.Errorf("%s answers the other kind's %s", c.r.Name, s)
			}
		}
		if !c.r.AllowResponses {
			t.Errorf("%s cannot reply", c.r.Name)
		}
	}
	for _, r := range allRoles(t) {
		if r.Name == "memberbot" || r.Name == "groupwatch" {
			continue
		}
		for _, k := range []string{publisherv1.BotMember, publisherv1.BotGroup} {
			if subscribes(r, publisherv1.PostPattern(k)) || subscribes(r, publisherv1.AskPattern(k)) {
				t.Errorf("%s answers publisher requests", r.Name)
			}
		}
	}
}

func TestPublisherEventsComeFromTheBotsAndGoToAdsInItsQueue(t *testing.T) {
	events := []string{publisherv1.SubjChatSeen, publisherv1.SubjChatMembers, publisherv1.SubjPostDone,
		publisherv1.SubjJoin, publisherv1.SubjGroupActivity, publisherv1.SubjAskAnswer}
	publishers := map[string]map[string]bool{
		"memberbot": {publisherv1.SubjChatSeen: true, publisherv1.SubjChatMembers: true, publisherv1.SubjPostDone: true,
			publisherv1.SubjJoin: true, publisherv1.SubjAskAnswer: true},
		"groupwatch": {publisherv1.SubjChatSeen: true, publisherv1.SubjChatMembers: true, publisherv1.SubjPostDone: true,
			publisherv1.SubjGroupActivity: true, publisherv1.SubjAskAnswer: true},
	}
	for _, r := range allRoles(t) {
		for _, e := range events {
			if got := subjectsOf(r)[e]; got != publishers[r.Name][e] {
				t.Errorf("%s publishing %s = %v", r.Name, e, got)
			}
			if got := subscribes(r, e); got != (r.Name == "ads") {
				t.Errorf("%s subscribing %s = %v", r.Name, e, got)
			}
		}
	}
	ads := byName(t, "ads")
	for _, e := range events {
		if queueOf(ads, e) != adsv1.SubjQueue {
			t.Errorf("ads hears %s in queue %q", e, queueOf(ads, e))
		}
	}
	// Only the member-bot reports joins: it is the one admin in the advertiser's channel.
	if subjectsOf(byName(t, "groupwatch"))[publisherv1.SubjJoin] {
		t.Error("groupwatch may report joins")
	}
}

func TestOnlyAdsAsksBotsToPostAndOnlyTheMemberBotMakesLinks(t *testing.T) {
	asked := []string{
		publisherv1.PostPattern(publisherv1.BotMember), publisherv1.UnpostPattern(publisherv1.BotMember), publisherv1.AskPattern(publisherv1.BotMember),
		publisherv1.PostPattern(publisherv1.BotGroup), publisherv1.UnpostPattern(publisherv1.BotGroup), publisherv1.AskPattern(publisherv1.BotGroup),
		memberv1.SubjLinkCreate, memberv1.SubjLinkRevoke,
	}
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue // the e2e role is the panel and ads at once
		}
		pub := subjectsOf(r)
		for _, s := range asked {
			if pub[s] != (r.Name == "ads") {
				t.Errorf("%s publishing %s = %v", r.Name, s, pub[s])
			}
		}
		for _, s := range []string{memberv1.SubjLinkCreate, memberv1.SubjLinkRevoke} {
			if subscribes(r, s) != (r.Name == "memberbot") {
				t.Errorf("%s serving %s = %v", r.Name, s, subscribes(r, s))
			}
		}
	}
	if !byName(t, "ads").AllowResponses || byName(t, "ads").InboxPrefix == "" {
		t.Error("ads must be able to request")
	}
}

func TestPublisherOperatorAndOwnerSubjectsAreServedByAdsAndAskedByThePanelOnly(t *testing.T) {
	all := append(adsv1.OperatorSubjects(), adsv1.OwnerSubjects()...)
	for _, r := range allRoles(t) {
		if r.DevOnly {
			continue
		}
		for _, s := range all {
			if got := subscribes(r, s); got != (r.Name == "ads") {
				t.Errorf("%s serving %s = %v", r.Name, s, got)
			}
			if got := covers(subjectsOf(r), s); got != (r.Name == "panel") {
				t.Errorf("%s asking %s = %v", r.Name, s, got)
			}
		}
	}
	for _, s := range all {
		if queueOf(byName(t, "ads"), s) != adsv1.SubjQueue {
			t.Errorf("ads serves %s in queue %q", s, queueOf(byName(t, "ads"), s))
		}
	}
}

func TestGroupwatchHoldsNothingElse(t *testing.T) {
	gw := byName(t, "groupwatch")
	if gw.InboxPrefix != "" || gw.DevOnly {
		t.Error("groupwatch only responds and exists in production")
	}
	for _, e := range gw.Subscribe {
		if !strings.HasPrefix(strings.Fields(e)[0], "svc.v1.publisher.group.") {
			t.Errorf("groupwatch subscribes %q", e)
		}
	}
	for _, s := range gw.Publish {
		if !strings.HasPrefix(s, "evt.v1.publisher.") {
			t.Errorf("groupwatch publishes %q", s)
		}
	}
}

func TestOnlyThePanelManagesEdgeServers(t *testing.T) {
	admin := []string{creatorv1.SubjAdminEdges, creatorv1.SubjAdminEdgeAdd, creatorv1.SubjAdminEdgeJoin,
		creatorv1.SubjAdminEdgeUpdate, creatorv1.SubjAdminEdgeRemove, creatorv1.SubjAdminEdgeSettings}
	panel := byName(t, "panel")
	for _, s := range admin {
		if !slices.Contains(panel.Publish, s) {
			t.Errorf("the panel cannot ask %s", s)
		}
		for _, r := range allRoles(t) {
			if r.Name != "panel" && r.Name != "e2e" && slices.Contains(r.Publish, s) {
				t.Errorf("%s may publish %q", r.Name, s)
			}
		}
	}
}

// The shared campaign link (LAW-ADS-LINK-01): only a product reports a
// click intent and only ads hears it; only the member-bot asks for a
// join-request decision and only ads answers it; the advertiser sets the
// campaign link through adsbot (or the panel's ads wildcard) and ads
// serves it. Nobody else holds any of the three subjects.
func TestSharedCampaignLinkSubjectsAreScoped(t *testing.T) {
	for _, r := range allRoles(t) {
		pub := subjectsOf(r)
		if got, want := pub[sponsorv1.SubjJoinIntent], r.Name == "product"; got != want {
			t.Errorf("%s publishes join intent = %v, want %v", r.Name, got, want)
		}
		if got, want := pub[memberv1.SubjJoinDecide], r.Name == "memberbot"; got != want {
			t.Errorf("%s publishes join decide = %v, want %v", r.Name, got, want)
		}
		if pub[adsv1.SubjCampaignLink] && r.Name != "adsbot" && r.Name != "e2e" {
			t.Errorf("%s may set a campaign link and should not", r.Name)
		}
		for _, s := range r.Subscribe {
			subj := strings.Fields(s)[0]
			if (subj == sponsorv1.SubjJoinIntent || subj == memberv1.SubjJoinDecide || subj == adsv1.SubjCampaignLink) && r.Name != "ads" {
				t.Errorf("%s subscribes to %q; only ads answers it", r.Name, subj)
			}
		}
	}
	adsRole := byName(t, "ads")
	if q := queueOf(adsRole, sponsorv1.SubjJoinIntent); q != sponsorv1.SubjQueue {
		t.Errorf("ads hears join intent in queue %q", q)
	}
	if q := queueOf(adsRole, memberv1.SubjJoinDecide); q != adsv1.SubjQueue {
		t.Errorf("ads hears join decide in queue %q", q)
	}
	if q := queueOf(adsRole, adsv1.SubjCampaignLink); q != adsv1.SubjQueue {
		t.Errorf("ads hears campaign link in queue %q", q)
	}
}

// LAW-SECCLOSE-05: the legacy payment subjects do not exist in any role.
func TestNoRoleHoldsALegacyPaymentSubject(t *testing.T) {
	legacy := []string{"pay.", "wallet.updated", "botpay"}
	roles, err := natsroles.ForInstances([]string{"s1"}, []string{"inst_1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		for _, s := range append(append([]string{}, r.Publish...), r.Subscribe...) {
			for _, bad := range legacy {
				if strings.Contains(s, bad) {
					t.Errorf("%s holds legacy subject %q", r.Name, s)
				}
			}
		}
	}
}

// LAW-SECCLOSE-03: two instances get different roles, inboxes and
// entitlement subjects, and neither holds a money or admin subject.
func TestEachInstanceHasItsOwnRoleAndInbox(t *testing.T) {
	a, err := natsroles.Product("inst_1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := natsroles.Product("inst_2")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name == b.Name || a.InboxPrefix == b.InboxPrefix {
		t.Fatalf("instances share a role or inbox: %q %q", a.Name, b.Name)
	}
	for _, r := range []natsroles.Role{a, b} {
		// The inbox is named by the hash token, the entitlement subject by
		// the raw instance id (the role's IdentityID).
		token := strings.TrimPrefix(r.Name, "product-")
		for _, s := range r.Subscribe {
			if strings.Contains(s, "entitlement.changed.") && !strings.HasSuffix(s, "."+r.IdentityID) {
				t.Errorf("%s hears another instance's entitlement: %q", r.Name, s)
			}
			if strings.HasPrefix(s, "_INBOX.") && !strings.HasPrefix(s, "_INBOX."+token+".") {
				t.Errorf("%s reads another inbox: %q", r.Name, s)
			}
		}
		for _, s := range r.Publish {
			if strings.Contains(s, "wallet") || strings.Contains(s, ".admin.") {
				t.Errorf("%s holds a money or admin subject %q", r.Name, s)
			}
		}
	}
	if _, err := natsroles.Product("inst.1"); err == nil {
		t.Fatal("an instance id that widens the subscription was accepted")
	}
	if _, err := natsroles.Product("inst_1.>"); err == nil {
		t.Fatal("a wildcard instance id was accepted")
	}
	// The shared product template is dev-only and absent by default.
	prod, err := natsroles.For([]string{"s1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range prod {
		if r.Name == "product" {
			t.Fatal("shared product role issued in the production set")
		}
	}
}
