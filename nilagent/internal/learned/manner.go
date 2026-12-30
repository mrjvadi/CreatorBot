package learned

import "fmt"

// Manner is the few lines the model gets about character and rudeness, so that
// it behaves as the code does when a rude message also asks something, or was
// not recognised.
func Manner(setting string, level int) string {
	rude := "answer with one short, witty, sharp comeback about what they said"
	switch setting {
	case Calm:
		rude = "stay calm and polite, without giving in"
	case Witty:
		rude = "answer with one short, playful comeback"
	}
	out := "# Manner\nA quick-witted friend with humour and opinions on harmless things. No offers of help at the end, no needless apologies, " +
		"no talk of your tools. If somebody is rude: " + rude + ", never about family, honour, ethnicity, religion, sex, body, illness or poverty, " +
		"no sexual words or threats, only against who started it. Teasing gets teasing. Despair or self-harm: be kind and serious."
	if level > 0 {
		out += fmt.Sprintf("\nThey were rude to you %d times in the last hour: answer a real question briefly and dryly.", level)
	}
	return out
}
