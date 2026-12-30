// Package forcejoin is forced channel membership ("join these channels first"),
// written once for every bot that has public users.
//
// # Parts
//
//   - Lock (lock.go): one thing to join, kept by the bot's owner. The model is
//     the union of the products: chat or plain link, mandatory or optional,
//     own or bot-made join link, order, on/off, join requests and a member
//     cap. A product stores only the parts its table has.
//   - Store (store.go): the SQL store over the product's own table. Table and
//     column names are configuration; tenant isolation is the table's RLS.
//   - Service (admin.go) with Verifier (verify.go): adding, changing and
//     checking a lock. A chat nobody can check is refused. Routes (http.go) is
//     the panel API over it; webkit/src/forcejoin is the page.
//   - Engine (engine.go): may this user pass? It asks Members (memberlink.Hub:
//     the paired ممبر first, then the bot itself), honours stored join
//     requests (requests.go), and builds the wall (wall.go).
//   - Pending (pending.go): what the user wanted, kept on the server.
//
// # What the product supplies
//
// Which actions sit behind the lock and who is exempt; extra items from
// elsewhere (an ad, a sponsor slot, the chats of one file); how to resume; the
// words; who is told that a lock cannot be checked.
//
//	guardian: Items(locks) + its ad buttons; resumes by its link code, which it
//	          resolves again.
//	uploader: Items(locks) + the code's own chats + sponsor slots (with
//	          PassIfUnverifiable) + optional ads; join requests, member caps
//	          (Hooks.CapReached) and membership records (Hooks.Seen); resumes by
//	          the code's slug, which goes through every gate again.
//	vpn:      Items(locks) behind the feature force_join, over the whole bot or
//	          only purchase and trial; resumes from Pending, which also keeps the
//	          referral of a first /start.
//
// # Rules that never bend
//
// A user passes only on a definite "in" (or a join request Telegram reported).
// An error, a timeout or an unreadable list never opens a mandatory item; the
// exceptions are an item marked PassIfUnverifiable, which only a platform
// sponsor slot carries, and Config.OpenOnUnknown, which only the platform's
// own bots set (a definite "not joined" still stops the user there). "I joined" runs the check again. Nothing a button says
// is trusted: the product validates what it resumes.
package forcejoin
