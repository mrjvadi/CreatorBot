package fa

// Status dots from the style guide (rules/22-bot-ux.md §4).
const (
	DotActive    = "🟢"  // فعال / انجام شد
	DotPending   = "🟡"  // در انتظار / در حال انجام
	DotGrace     = "🟠"  // در مهلت
	DotStopped   = "🔴"  // متوقف / رد شد
	DotCancelled = "⚪️" // لغو شد
)

// Status puts a dot before a label: Status(DotActive, "فعال") is "🟢 فعال".
// The label always stays, so the color is never the only signal.
func Status(dot, label string) string { return dot + " " + label }

// Active is "🟢 label".
func Active(label string) string { return Status(DotActive, label) }

// Pending is "🟡 label".
func Pending(label string) string { return Status(DotPending, label) }

// Grace is "🟠 label".
func Grace(label string) string { return Status(DotGrace, label) }

// Stopped is "🔴 label".
func Stopped(label string) string { return Status(DotStopped, label) }

// Cancelled is "⚪️ label".
func Cancelled(label string) string { return Status(DotCancelled, label) }
