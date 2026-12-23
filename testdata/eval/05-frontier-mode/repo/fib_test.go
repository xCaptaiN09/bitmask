package fibfix

import "testing"

func TestFib(t *testing.T) {
	if got := Fib(0); got != 0 {
		t.Fatalf("Fib(0) = %d, want 0", got)
	}
	if got := Fib(6); got != 8 {
		t.Fatalf("Fib(6) = %d, want 8", got)
	}
}
