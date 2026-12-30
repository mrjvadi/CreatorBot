package features

import "github.com/mrjvadi/products/kit/lang"

// OwnButtonsKey is the switch of the buttons an owner adds on the texts page.
const OwnButtonsKey = "own_buttons"

// OwnButtons is that switch, the same in every bot, on by default. group is the
// product's own section of the features page.
func OwnButtons(group string) Feature {
	words := lang.Kit().Printer(lang.Default)
	return Feature{Key: OwnButtonsKey, Group: group, Default: true,
		Fa: words.T("feature.own_buttons"), HelpFa: words.T("feature.own_buttons.help")}
}

// OwnButtonsIn is OwnButtons in a catalogue whose sections are message keys.
func OwnButtonsIn(groupMsg string) Feature {
	f := OwnButtons("")
	f.GroupMsg = groupMsg
	return f
}
