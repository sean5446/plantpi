package logging

import "testing"

func TestBufferKeepsNewestLines(t *testing.T) {
	b := NewBuffer(3)
	if _, err := b.Write([]byte("a\nb\nc\nd\n")); err != nil {
		t.Fatal(err)
	}
	if got := b.Lines(10); len(got) != 3 || got[0] != "b" || got[2] != "d" {
		t.Errorf("Lines(10) = %q, want [b c d]", got)
	}
	if got := b.Lines(2); len(got) != 2 || got[0] != "c" || got[1] != "d" {
		t.Errorf("Lines(2) = %q, want [c d]", got)
	}
	if got := b.Lines(0); len(got) != 3 {
		t.Errorf("Lines(0) = %q, want all 3 lines", got)
	}
}

func TestBufferIgnoresBlankLines(t *testing.T) {
	b := NewBuffer(10)
	if _, err := b.Write([]byte("\n\na\n\nb\n")); err != nil {
		t.Fatal(err)
	}
	if got := b.Lines(10); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("Lines(10) = %q, want [a b]", got)
	}
}
