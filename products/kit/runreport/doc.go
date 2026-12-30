// Package runreport is the limits and the lasting report of one "run" of
// anything that is shown to people: a join button, an ad button, later a
// banner in a channel. It knows a run by a subject string the product chooses
// ("lock:12") and a label; it does not know what a lock is.
//
// A run has a short id, optional limits (members, viewers, start and end
// time) and keeps, for ever and in the product's own database, who saw the
// button, who joined after seeing it, who left, and the outages during which
// the bot could not see the chat. Ending a run by a limit happens exactly once.
// A metric a product does not supply is absent ("not available"), never 0.
//
// Recording never blocks the caller: Recorder queues events and one goroutine
// writes them in order, retrying a failed write a few times. An event that is
// dropped (queue full) or cannot be written is counted on the run, which the
// report shows for good, and a re-check repairs what Telegram can still answer;
// it never changes what the wall does. A crash (not a clean stop) still loses
// the queued events, at most 8192, with no mark on the report: only the next
// outage re-check or the person's next event corrects them.
//
// The product applies migration tables named report_runs, report_viewers,
// report_members and report_gaps (see Schema), under its tenant's RLS, with no
// foreign key onto them and no delete right for the app role.
package runreport
