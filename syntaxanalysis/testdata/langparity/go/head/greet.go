package greet

import (
	"strings"

	"example.com/greet/text"
)

const prefix = "Hello, "

// Greet returns a greeting for name, with an exclamation mark when excited.
func Greet(name string, excited bool) string {
	if excited {
		return prefix + text.Clean(name) + "!"
	}
	return prefix + text.Clean(name)
}

// Shout returns name in capitals.
func Shout(name string) string {
	return strings.ToUpper(text.Clean(name))
}
