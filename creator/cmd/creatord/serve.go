package main

import (
	"context"
	"errors"
	"log/slog"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/api"
)

// serve registers svc.v1.creator.*.
func serve(conn *natsx.Conn, svc *api.API, log *slog.Logger) error {
	registrations := []struct {
		subject string
		handler natsx.Handler
	}{
		{creatorv1.SubjCatalog, handle(svc.Catalog)},
		{creatorv1.SubjUserStart, handle(svc.UserStart)},
		{creatorv1.SubjPurchase, handle(svc.Purchase)},
		{creatorv1.SubjPurchases, handle(svc.Purchases)},
		{creatorv1.SubjInstances, handle(svc.Instances)},
		{creatorv1.SubjInstance, handle(svc.Instance)},
		{creatorv1.SubjRenew, handle(svc.Renew)},
		{creatorv1.SubjInstanceVersions, handle(svc.InstanceVersions)},
		{creatorv1.SubjInstanceVersionSet, handle(svc.InstanceVersionSet)},
		{creatorv1.SubjInstanceToken, handle(svc.InstanceToken)},
		{creatorv1.SubjInstanceTokenSet, handle(svc.InstanceTokenSet)},
		{creatorv1.SubjRenewalCancel, handle(svc.RenewalCancel)},
		{creatorv1.SubjRenewalResume, handle(svc.RenewalResume)},
		{creatorv1.SubjTopup, handle(svc.Topup)},
		{creatorv1.SubjTopups, handle(svc.Topups)},
		{creatorv1.SubjDomainAdd, handle(svc.DomainAdd)},
		{creatorv1.SubjDomainVerify, handle(svc.DomainVerify)},
		{creatorv1.SubjDomainRemove, handle(svc.DomainRemove)},
		{creatorv1.SubjDomainMain, handle(svc.DomainMain)},
		{creatorv1.SubjDomains, handle(svc.Domains)},
		{creatorv1.SubjEdgeAllow, handle(svc.EdgeAllow)},
		{creatorv1.SubjEdgeRoute, handle(svc.EdgeRoute)},
		{creatorv1.SubjEdgeNodes, handle(svc.EdgeNodes)},
		{creatorv1.SubjEdgeReport, handle(svc.EdgeReport)},
		{creatorv1.SubjEdgeStay, handle(svc.EdgeStay)},
		{creatorv1.SubjEdgeHealth, handle(svc.EdgeHealth)},
		{creatorv1.SubjAdminEdges, handle(svc.AdminEdges)},
		{creatorv1.SubjAdminEdgeAdd, handle(svc.AdminEdgeAdd)},
		{creatorv1.SubjAdminEdgeJoin, handle(svc.AdminEdgeJoin)},
		{creatorv1.SubjAdminEdgeUpdate, handle(svc.AdminEdgeUpdate)},
		{creatorv1.SubjAdminEdgeRemove, handle(svc.AdminEdgeRemove)},
		{creatorv1.SubjAdminEdgeSettings, handle(svc.AdminEdgeSettings)},
		{creatorv1.SubjAdminCatalog, handle(svc.AdminCatalog)},
		{creatorv1.SubjAdminPlanCreate, handle(svc.AdminPlanCreate)},
		{creatorv1.SubjAdminCatalogVisibility, handle(svc.AdminCatalogVisibility)},
		{creatorv1.SubjTrafficReport, handle(svc.TrafficReport)},
		{creatorv1.SubjTrafficStatus, handle(svc.TrafficStatus)},
		{creatorv1.SubjTrafficPurchase, handle(svc.TrafficPurchase)},
		{creatorv1.SubjAdminTraffic, handle(svc.AdminTraffic)},
		{creatorv1.SubjAdminTrafficEdit, handle(svc.AdminTrafficEdit)},
		{creatorv1.SubjAdminUsers, handle(svc.AdminUsers)},
		{creatorv1.SubjAdminUser, handle(svc.AdminUser)},
		{creatorv1.SubjAdminUserCredit, handle(svc.AdminUserCredit)},
		{creatorv1.SubjAdminUserPanel, handle(svc.AdminUserPanel)},
		{creatorv1.SubjAdminPanelAccess, handle(svc.AdminPanelAccess)},
		{creatorv1.SubjAdminPanelAdmins, handle(svc.AdminPanelAdmins)},
		{creatorv1.SubjAdminPanelAdminSet, handle(svc.AdminPanelAdminSet)},
		{creatorv1.SubjAdminPanelAudit, handle(svc.AdminPanelAudit)},
		{creatorv1.SubjAdminPanelAuditAdd, handle(svc.AdminPanelAuditAdd)},
		{creatorv1.SubjAdminPanelNotes, handle(svc.AdminUserNotes)},
		{creatorv1.SubjAdminPanelNoteAdd, handle(svc.AdminUserNoteAdd)},
		{creatorv1.SubjAdminStats, handle(svc.AdminStats)},
		{creatorv1.SubjAdminReports, handle(svc.AdminReports)},
		{creatorv1.SubjAdminInstances, handle(svc.AdminInstances)},
		{creatorv1.SubjAdminPurchases, handle(svc.AdminPurchases)},
		{creatorv1.SubjAdminServers, handle(svc.AdminServers)},
		{creatorv1.SubjAdminServerPlacement, handle(svc.AdminServerPlacement)},
		{creatorv1.SubjAdminTopups, handle(svc.AdminTopups)},
		{creatorv1.SubjAdminTopupDecide, handle(svc.AdminTopupDecide)},
		{creatorv1.SubjAdminSlots, handle(svc.AdminSlots)},
		{creatorv1.SubjAdminDeposits, handle(svc.AdminDeposits)},
		{creatorv1.SubjAdminReconciliations, handle(svc.AdminReconciliations)},
		{creatorv1.SubjAdminVersions, handle(svc.AdminVersions)},
		{creatorv1.SubjAdminVersionPrepare, handle(svc.AdminVersionPrepare)},
		{creatorv1.SubjAdminVersionState, handle(svc.AdminVersionState)},
		{creatorv1.SubjAdminVersionLabel, handle(svc.AdminVersionLabel)},
		{creatorv1.SubjAdminVersionDelete, handle(svc.AdminVersionDelete)},
		{creatorv1.SubjAdminPlanVersion, handle(svc.AdminPlanVersion)},
		{creatorv1.SubjAdminVersionKind, handle(svc.AdminVersionKind)},
		{creatorv1.SubjAdminProductAutoFixes, handle(svc.AdminAutoFixes)},
		{creatorv1.SubjAdminRollouts, handle(svc.AdminRollouts)},
		{creatorv1.SubjAdminRollout, handle(svc.AdminRollout)},
		{creatorv1.SubjAdminRolloutStart, handle(svc.AdminRolloutStart)},
		{creatorv1.SubjAdminRolloutPause, handle(svc.AdminRolloutPause)},
		{creatorv1.SubjAdminRolloutResume, handle(svc.AdminRolloutResume)},
		{creatorv1.SubjAdminRolloutAbort, handle(svc.AdminRolloutAbort)},
		{creatorv1.SubjAdminInstanceUpgrade, handle(svc.AdminInstanceUpgrade)},
		{creatorv1.SubjAdminInstanceRollback, handle(svc.AdminInstanceRollback)},
		{creatorv1.SubjPackageCatalog, handle(svc.PackageCatalog)},
		{creatorv1.SubjPackageBuy, handle(svc.PackageBuy)},
		{creatorv1.SubjPackages, handle(svc.Packages)},
		{creatorv1.SubjPackageRenew, handle(svc.PackageRenew)},
		{creatorv1.SubjPackageRenewalCancel, handle(svc.PackageRenewalCancel)},
		{creatorv1.SubjPackageRenewalResume, handle(svc.PackageRenewalResume)},
		{creatorv1.SubjPackageBotCreate, handle(svc.PackageBotCreate)},
		{creatorv1.SubjPackageBotRemove, handle(svc.PackageBotRemove)},
		{creatorv1.SubjAdminPackagePlans, handle(svc.AdminPackagePlans)},
		{creatorv1.SubjAdminPackagePlanCreate, handle(svc.AdminPackagePlanCreate)},
		{creatorv1.SubjAdminUserPackages, handle(svc.AdminUserPackages)},
	}
	for _, r := range registrations {
		if err := conn.QueueRespond(r.subject, creatorv1.SubjQueue, r.handler); err != nil {
			return err
		}
		log.Info("serving", "subject", r.subject, "queue", creatorv1.SubjQueue)
	}
	return nil
}

// handle turns a typed handler into a transport handler: decode, call,
// encode in the errors/v1 envelope. A decode failure is answered, not
// dropped, so a caller does not sit until its timeout over a typo.
func handle[Req any, Res any](fn func(context.Context, Req) (Res, error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil
		}
		res, err := fn(ctx, req)
		if err != nil {
			return errorsv1.Fail[Res](toWireError(err)), nil
		}
		return errorsv1.Ok(res), nil
	}
}

// toWireError maps the API's faults onto the ecosystem's error contract. An
// internal failure's detail stays in the logs (G-35).
func toWireError(err error) *errorsv1.Error {
	var f api.Fault
	if !errors.As(err, &f) {
		return errorsv1.New(errorsv1.CodeInternal, "internal error")
	}
	code := map[string]errorsv1.Code{
		api.CodeUnauthenticated:    errorsv1.CodeUnauthenticated,
		api.CodePermissionDenied:   errorsv1.CodePermissionDenied,
		api.CodeInvalidArgument:    errorsv1.CodeInvalidArgument,
		api.CodeFailedPrecondition: errorsv1.CodeFailedPrecondition,
		api.CodeNotFound:           errorsv1.CodeNotFound,
		api.CodeConflict:           errorsv1.CodeConflict,
		api.CodeUnavailable:        errorsv1.CodeUnavailable,
	}[f.Code]
	if code == "" {
		return errorsv1.New(errorsv1.CodeInternal, "internal error")
	}
	out := errorsv1.New(code, f.Message)
	if f.Reason != "" {
		out = out.WithReason(f.Reason)
	}
	return out
}
