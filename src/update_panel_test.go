package main

import (
	"bufio"
	"strings"
	"testing"
)

func TestUpdatePrompt(t *testing.T) {
	for answer, want := range map[string]bool{"": false, "n": false, "u": false, "Y": true, "yes": true} {
		m := menuReader{input: bufio.NewScanner(strings.NewReader(answer + "\n"))}
		got, err := m.confirmUpdate()
		if err != nil || got != want {
			t.Fatalf("%q %v %v", answer, got, err)
		}
	}
}
