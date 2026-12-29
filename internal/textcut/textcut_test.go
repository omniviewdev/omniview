package textcut

import "testing"

func TestBytesCutsAtARuneBoundary(t *testing.T) {
	// "a" is one byte, the snow sign three, the face four.
	const text = "a\u96ea\U0001F600"
	for n, want := range map[int]string{0: "", 1: "a", 2: "a", 3: "a", 4: "a\u96ea", 7: "a\u96ea", 8: text, 9: text} {
		if got := Bytes(text, n); got != want {
			t.Errorf("Bytes(%q, %d) = %q, want %q", text, n, got, want)
		}
	}
}
