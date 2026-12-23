package renamefix

import "testing"

func TestFormatGreeting(t *testing.T) {
	if got := FormatGreeting("bitmask"); got != "hello, bitmask" {
		t.Fatalf("FormatGreeting = %q", got)
	}
	if got := Welcome("bitmask"); got != "hello, bitmask!" {
		t.Fatalf("Welcome = %q", got)
	}
}
