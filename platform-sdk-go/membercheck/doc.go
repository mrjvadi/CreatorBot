// Package membercheck answers "is this user in that chat?" for a bot that has
// to ask Telegram's getChatMember, many times, without being cut off.
//
// The rule that shapes it: Unknown is a real "I could not ask", never a guess.
// A caller that lets users through on "in" must treat Unknown as "not now",
// not as "in" and not as "out". Out is said only when Telegram itself said the
// user is not in the chat.
//
// What it provides: the mapping from Telegram's answer to In / Out / Unknown
// (a restricted user counts as in only when is_member allows it), a bounded
// cache that chat_member events update at once, one Telegram call for any
// number of identical concurrent questions, a global Telegram rate bucket with
// a pause on 429, optional per-caller limits, and what the bot knows about its
// own standing in each chat. It has no transport and no contract types: the
// caller maps Answer onto its own wire form.
package membercheck
