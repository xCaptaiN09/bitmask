package calcfix

import "testing"

func TestDouble(t *testing.T) {
	if got := Double(6); got != 12 {
		t.Fatalf("Double(6) = %d, want 12", got)
	}
}
