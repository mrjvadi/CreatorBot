package api

import (
	"context"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Account traffic handlers (LAW-TRAFFIC-01).

type trafficStore interface {
	TrafficStatus(context.Context, string) (creatorv1.TrafficStatus, error)
	RecordTrafficUsage(context.Context, creatorv1.TrafficReport) (creatorv1.TrafficStatus, bool, error)
	EditTraffic(context.Context, creatorv1.AdminTrafficEdit) (creatorv1.TrafficStatus, error)
	CreditTrafficPurchase(context.Context, string, string, int64) (creatorv1.TrafficStatus, error)
	AdminTraffic(context.Context) (creatorv1.AdminTrafficReport, error)
}

func (a *API) traffic() (trafficStore, error) {
	ts, ok := a.store.(trafficStore)
	if !ok {
		return nil, fault(CodeUnavailable, "traffic is unavailable")
	}
	return ts, nil
}

// TrafficReport records measured usage from a bot/project or from baseprog
// (download/upload of its services). Only trusted services report; the
// account is derived from the instance in the store.
func (a *API) TrafficReport(ctx context.Context, req creatorv1.TrafficReport) (creatorv1.TrafficStatus, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	if (req.Source == "baseprog") != (req.Caller.ServiceID == "baseprog") {
		return creatorv1.TrafficStatus{}, fault(CodePermissionDenied, "traffic source does not match the caller")
	}
	if req.ReportID == "" || len(req.ReportID) > 200 || req.Instance == "" ||
		req.DownloadBytes < 0 || req.UploadBytes < 0 ||
		req.DownloadBytes > store.MaxTrafficReportBytes-req.UploadBytes ||
		req.DownloadBytes+req.UploadBytes == 0 ||
		(req.Source != "bot" && req.Source != "baseprog") ||
		(req.Source == "baseprog" && strings.TrimSpace(req.Service) == "") {
		return creatorv1.TrafficStatus{}, fault(CodeInvalidArgument, "invalid traffic report")
	}
	if req.OccurredAt.IsZero() {
		req.OccurredAt = a.now()
	}
	if req.OccurredAt.After(a.now().Add(time.Hour)) {
		return creatorv1.TrafficStatus{}, fault(CodeInvalidArgument, "traffic report is from the future")
	}
	ts, err := a.traffic()
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	st, crossed, err := ts.RecordTrafficUsage(ctx, req)
	if err != nil {
		return creatorv1.TrafficStatus{}, a.storeErr("traffic report", err)
	}
	if crossed {
		// The customer message: the account passed its traffic and the
		// purchase section is now open in the console and the Creator bot.
		a.log.Info("traffic limit crossed; purchase section opened", "user", st.User)
	}
	return st, nil
}

func (a *API) TrafficStatus(ctx context.Context, req creatorv1.TrafficStatusRequest) (creatorv1.TrafficStatus, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	if !telegramUserID(req.User) {
		return creatorv1.TrafficStatus{}, fault(CodeInvalidArgument, "a valid user is required")
	}
	ts, err := a.traffic()
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	st, err := ts.TrafficStatus(ctx, req.User)
	if err != nil {
		return creatorv1.TrafficStatus{}, a.storeErr("traffic status", err)
	}
	return st, nil
}

// TrafficPurchase buys account traffic at the one global fixed TON price.
// While the owner has not set that price and unit, sale is closed.
func (a *API) TrafficPurchase(ctx context.Context, req creatorv1.TrafficPurchase) (creatorv1.TrafficStatus, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	if !telegramUserID(req.User) || len(req.Key) < 8 || len(req.Key) > 128 || req.Units < 1 || req.Units > 100000 {
		return creatorv1.TrafficStatus{}, fault(CodeInvalidArgument, "invalid traffic purchase")
	}
	price := store.GlobalTrafficPrice
	if !price.PriceSet || price.NanoTON <= 0 || price.UnitBytes <= 0 {
		return creatorv1.TrafficStatus{}, fault(CodeFailedPrecondition, "traffic price is not set by the owner yet")
	}
	ts, err := a.traffic()
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	st, err := ts.TrafficStatus(ctx, req.User)
	if err != nil {
		return creatorv1.TrafficStatus{}, a.storeErr("traffic status", err)
	}
	if !st.Open {
		return creatorv1.TrafficStatus{}, fault(CodeFailedPrecondition, "traffic purchase opens after the account passes its traffic")
	}
	if price.NanoTON > (1<<62)/req.Units || price.UnitBytes > (1<<62)/req.Units {
		return creatorv1.TrafficStatus{}, fault(CodeInvalidArgument, "traffic purchase is too large")
	}
	amount, err := moneyv1.NewPositive(moneyv1.AssetTON, price.NanoTON*req.Units)
	if err != nil || a.wallet == nil || a.cfg.Treasury == "" {
		return creatorv1.TrafficStatus{}, fault(CodeUnavailable, "traffic purchase is unavailable")
	}
	// One shared payment path: wallet transfer, keyed by the purchase key,
	// then the account is credited once under the same key.
	if err := a.wallet.Transfer(ctx, "traffic:"+req.Key, req.User, a.cfg.Treasury, amount, "traffic_purchase"); err != nil {
		return creatorv1.TrafficStatus{}, fault(CodeFailedPrecondition, "traffic payment was refused")
	}
	st, err = ts.CreditTrafficPurchase(ctx, req.Key, req.User, price.UnitBytes*req.Units)
	if err != nil {
		return creatorv1.TrafficStatus{}, a.storeErr("credit traffic", err)
	}
	return st, nil
}

func (a *API) AdminTraffic(ctx context.Context, req creatorv1.AdminTrafficRequest) (creatorv1.AdminTrafficReport, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.AdminTrafficReport{}, err
	}
	ts, err := a.traffic()
	if err != nil {
		return creatorv1.AdminTrafficReport{}, err
	}
	out, err := ts.AdminTraffic(ctx)
	if err != nil {
		return creatorv1.AdminTrafficReport{}, a.storeErr("admin traffic", err)
	}
	return out, nil
}

func (a *API) AdminTrafficEdit(ctx context.Context, req creatorv1.AdminTrafficEdit) (creatorv1.TrafficStatus, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	if !telegramUserID(req.User) || len(req.Key) < 8 || len(req.Key) > 128 ||
		req.GrantedBytes < 0 || strings.TrimSpace(req.Reason) == "" {
		return creatorv1.TrafficStatus{}, fault(CodeInvalidArgument, "invalid traffic edit")
	}
	ts, err := a.traffic()
	if err != nil {
		return creatorv1.TrafficStatus{}, err
	}
	st, err := ts.EditTraffic(ctx, req)
	if err != nil {
		return creatorv1.TrafficStatus{}, a.storeErr("edit traffic", err)
	}
	return st, nil
}
