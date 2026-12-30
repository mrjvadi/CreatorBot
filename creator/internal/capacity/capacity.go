// Package capacity advises the operator how many bots a server can hold right
// now. Pure arithmetic: facts in, a number and a sentence out. The operator's
// own number stays the real limit; this only suggests one.
package capacity

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	DefaultPerBotMB  = 60   // what one bot is counted as, not what it uses today
	DefaultReserveMB = 1024 // kept free for the host itself
	DefaultHighLoad  = 0.7  // load per core above which the suggestion shrinks
	DefaultMax       = 1000 // sanity ceiling
)

// Facts are what the server last reported. Known is false for an agent that
// does not report host facts or has been silent: Suggest then guesses nothing.
type Facts struct {
	Known          bool
	MemAvailableMB int64
	CPUCount       int
	Load1          float64
	// Bots is how many bots the server holds now (running or placed).
	Bots int
}

// Params are the accounting numbers; zero values take the defaults.
type Params struct {
	PerBotMB  int64
	ReserveMB int64
	HighLoad  float64
	Max       int
}

func (p Params) withDefaults() Params {
	if p.PerBotMB <= 0 {
		p.PerBotMB = DefaultPerBotMB
	}
	if p.ReserveMB < 0 {
		p.ReserveMB = 0
	} else if p.ReserveMB == 0 {
		p.ReserveMB = DefaultReserveMB
	}
	if p.HighLoad <= 0 {
		p.HighLoad = DefaultHighLoad
	}
	if p.Max <= 0 {
		p.Max = DefaultMax
	}
	return p
}

// Suggestion is the advice.
type Suggestion struct {
	Known     bool
	Suggested int    // meaningful only when Known
	ByRAM     int    // slots by memory alone
	CPUHigh   bool   // load per core is above the threshold
	Reason    string // one Persian sentence
}

// Suggest is min(by RAM, by CPU), never below the bots already held and never
// above Max. By RAM: bots + floor((available - reserve) / perBot). By CPU: the
// RAM figure scaled by HighLoad / (load per core) once that ratio passes
// HighLoad.
func Suggest(f Facts, p Params) Suggestion {
	if !f.Known || f.CPUCount <= 0 || f.MemAvailableMB < 0 {
		return Suggestion{Reason: "هنوز اطلاعات رم و CPU این سرور نرسیده است (agent قدیمی یا بی‌صدا)؛ پیشنهادی نمی‌دهم."}
	}
	p = p.withDefaults()
	bots := max(f.Bots, 0)

	spare := f.MemAvailableMB - p.ReserveMB
	byRAM := bots
	if spare > 0 {
		byRAM = bots + int(spare/p.PerBotMB)
	}

	out := byRAM
	ratio := f.Load1 / float64(f.CPUCount)
	high := ratio > p.HighLoad
	if high {
		out = int(math.Floor(float64(byRAM) * p.HighLoad / ratio))
	}
	out = min(out, p.Max)
	out = max(out, bots)

	s := Suggestion{Known: true, Suggested: out, ByRAM: min(byRAM, p.Max), CPUHigh: high}
	s.Reason = reason(f, p, s, spare > 0)
	return s
}

func reason(f Facts, p Params, s Suggestion, hasSpare bool) string {
	if !hasSpare {
		return fmt.Sprintf("%s رم آزاد است و %s برای خود سرور باید بماند؛ جای ربات تازه نیست، پیشنهاد %s (همان ربات‌های فعلی).",
			mem(f.MemAvailableMB), mem(p.ReserveMB), fa(s.Suggested))
	}
	out := fmt.Sprintf("%s رم آزاد است؛ با %s برای هر ربات و %s ذخیره، تا %s ربات جا می‌شود.",
		mem(f.MemAvailableMB), mem(p.PerBotMB), mem(p.ReserveMB), fa(s.ByRAM))
	if s.CPUHigh {
		return out + fmt.Sprintf(" بار CPU بالاست، پس پیشنهاد %s است.", fa(s.Suggested))
	}
	return out + fmt.Sprintf(" پیشنهاد %s است.", fa(s.Suggested))
}

// mem writes megabytes as «۳٫۷ گیگ» from one gigabyte up, else «۶۰ مگابایت».
func mem(mb int64) string {
	if mb < 1024 {
		return fa(int(mb)) + " مگابایت"
	}
	g := float64(mb) / 1024
	if mb%1024 == 0 {
		return fa(int(g)) + " گیگ"
	}
	return faDecimal(strconv.FormatFloat(math.Round(g*10)/10, 'f', 1, 64)) + " گیگ"
}

var digits = strings.NewReplacer("0", "۰", "1", "۱", "2", "۲", "3", "۳", "4", "۴",
	"5", "۵", "6", "۶", "7", "۷", "8", "۸", "9", "۹")

func fa(n int) string { return digits.Replace(strconv.Itoa(n)) }

func faDecimal(s string) string {
	return digits.Replace(strings.Replace(s, ".", "٫", 1))
}
