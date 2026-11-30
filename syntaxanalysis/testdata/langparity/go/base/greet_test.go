package greet

import "testing"

func TestGreet(t *testing.T) {
	if got := Greet("Ada"); got != "Hello, Ada" {
		t.Fatalf("Greet() = %q", got)
	}
}
