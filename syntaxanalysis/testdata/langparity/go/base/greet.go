package greet

import "example.com/greet/text"

const prefix = "Hello, "

// Greet returns a greeting for name.
func Greet(name string) string {
	return prefix + text.Clean(name)
}

// Farewell returns a parting line for name.
func Farewell(name string) string {
	return "Goodbye, " + text.Clean(name)
}
