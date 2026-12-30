package settings

// MaxDownloadMB is the largest file the CDN takes.
const MaxDownloadMB = 500

// Downloads is who may move files and how large. A platform admin has no daily
// limit and their links stay; an allowed person may do both up to MaxMB; the
// switches and GuestMaxMB are for everyone else.
type Downloads struct {
	MaxMB          int  `json:"max_mb"`
	GuestDownloads bool `json:"guest_downloads"`
	GuestLinks     bool `json:"guest_links"`
	GuestMaxMB     int  `json:"guest_max_mb"`
	// DailyLimit is the files a day of anyone but an admin; 0 is no limit.
	DailyLimit int `json:"daily_limit"`
	// LinkDays is how long a link of anyone but an admin lives.
	LinkDays int `json:"link_days"`
}

// DefaultDownloads is what nobody has chosen.
func DefaultDownloads() Downloads {
	return Downloads{MaxMB: MaxDownloadMB, GuestDownloads: true, GuestMaxMB: 50, DailyLimit: 10, LinkDays: 30}
}

func (d Downloads) checks() []check {
	return []check{
		{d.MaxMB >= 1 && d.MaxMB <= MaxDownloadMB, "downloads.max_mb", "1 to 500"},
		{d.GuestMaxMB >= 1 && d.GuestMaxMB <= d.MaxMB, "downloads.guest_max_mb", "1 to downloads.max_mb"},
		{d.DailyLimit >= 0 && d.DailyLimit <= 1000, "downloads.daily_limit", "0 to 1000"},
		{d.LinkDays >= 1 && d.LinkDays <= 365, "downloads.link_days", "1 to 365"},
	}
}
