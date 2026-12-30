package runreport

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
)

// cell keeps a spreadsheet from reading a value as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteCSV writes stays; hidden times are empty columns.
func WriteCSV(w io.Writer, stays []Stay) error {
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	out := csv.NewWriter(w)
	if err := out.Write([]string{"user_id", "joined_at", "left_at", "seconds", "source", "left_time_approximate", "seconds_approximate"}); err != nil {
		return err
	}
	for _, s := range stays {
		secs := ""
		if s.Seconds != nil {
			secs = strconv.FormatInt(*s.Seconds, 10)
		}
		row := []string{strconv.FormatInt(s.UserID, 10), at(s.JoinedAt), at(s.LeftAt), secs, cell(s.Source), strconv.FormatBool(s.LeftApprox), strconv.FormatBool(s.Approx)}
		if err := out.Write(row); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}
