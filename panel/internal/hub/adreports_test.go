package hub

import (
	"context"
	"net/http"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
)

// reportAds records who the ads service was asked for.
type reportAds struct {
	*fakeAds
	asked []string
}

func (r *reportAds) see(user string) { r.asked = append(r.asked, user) }

func (r *reportAds) Reports(_ context.Context, q adsv1.ReportsRequest) (adsv1.ReportList, error) {
	r.see(q.User)
	return adsv1.ReportList{Items: []adsv1.ReportRow{}}, nil
}
func (r *reportAds) Report(_ context.Context, user, id string) (adsv1.Report, error) {
	r.see(user)
	return adsv1.Report{ID: id, Parts: []adsv1.ReportRow{}}, nil
}
func (r *reportAds) ReportUsers(context.Context, adsv1.ReportUsersRequest) (adsv1.ReportUsers, error) {
	r.see("people")
	return adsv1.ReportUsers{Items: []adsv1.ReportStay{}}, nil
}
func (r *reportAds) ShareReport(_ context.Context, user, id string, _ bool, by string) (adsv1.Report, error) {
	r.see(user + " by " + by)
	return adsv1.Report{ID: id, Parts: []adsv1.ReportRow{}}, nil
}
func (r *reportAds) ReportLimits(_ context.Context, user, _ string) (adsv1.ReportLimits, error) {
	r.see(user)
	return adsv1.ReportLimits{}, nil
}
func (r *reportAds) SaveReportLimits(_ context.Context, user, _ string, l adsv1.ReportLimits, _ string) (adsv1.ReportLimits, error) {
	r.see(user)
	return l, nil
}
func (r *reportAds) ReportSections(context.Context) (adsv1.ReportSections, error) {
	return adsv1.ReportSections{Hidden: []string{}}, nil
}
func (r *reportAds) SaveReportSections(_ context.Context, hidden []string, by string) (adsv1.ReportSections, error) {
	r.see(by)
	return adsv1.ReportSections{Hidden: hidden}, nil
}

func TestReportsAskAsThePersonAndAsAnOperatorOnlyUnderAdmin(t *testing.T) {
	ads := &reportAds{fakeAds: &fakeAds{}}
	h, _, _ := consoleHarness(t)
	h.h.cfg.Ads = ads
	c, a := h.login(100), h.login(900)

	expect(t, h.do("GET", "/api/ads/reports/J7K2QXAB", c, nil, ""), 200)
	expect(t, h.do("GET", "/api/instances/inst-c/reports", c, nil, ""), 200)
	expect(t, h.do("PUT", "/api/ads/reports/J7K2QXAB/share", c, origin, `{"on":true}`), 200)
	for _, path := range []string{"/api/admin/ads/reports", "/api/admin/ads/reports/J7K2QXAB", "/api/admin/ads/reports/J7K2QXAB/users", "/api/admin/ads/report-sections"} {
		expect(t, h.do("GET", path, c, nil, ""), http.StatusForbidden)
	}
	expect(t, h.do("PUT", "/api/admin/ads/report-sections", c, origin, `{"hidden":[]}`), http.StatusForbidden)
	// there is no list of people outside the operator's side
	expect(t, h.do("GET", "/api/ads/reports/J7K2QXAB/users", c, nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/api/admin/ads/reports/J7K2QXAB", a, nil, ""), 200)

	want := []string{"user:100", "user:100", "user:100 by user:100", ""}
	if len(ads.asked) != len(want) {
		t.Fatalf("asked %q", ads.asked)
	}
	for i, w := range want {
		if ads.asked[i] != w {
			t.Fatalf("asked %q, want %q", ads.asked, want)
		}
	}
}
