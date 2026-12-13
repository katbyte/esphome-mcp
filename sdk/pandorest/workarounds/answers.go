package workarounds

import "github.com/katbyte/pandorest/shapes"

// answerRules say what the dashboard's answers are where their shape alone does not.
var answerRules = shapes.Rules{
	// the pin modes of each chip that adds pins, by the chip's name, which reads like a field's
	Keyed: []string{"components/get_pin_registry_modes"},
}
