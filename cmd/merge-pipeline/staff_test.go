package main

import (
	"io"
	"strings"
	"testing"
)

func TestStaffPasswordInput(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		fails       bool
	}{
		{input: "  test password  \r\n", want: "  test password  "},
		{input: "password without newline", want: "password without newline"},
		{input: strings.Repeat("x", 129), fails: true},
	} {
		got, err := readPassword(strings.NewReader(tc.input), io.Discard, true)
		if tc.fails != (err != nil) || !tc.fails && string(got) != tc.want {
			t.Fatal("unexpected password input result")
		}
	}
	if _, err := readPassword(strings.NewReader("disallowed"), io.Discard, false); err == nil {
		t.Fatal("non-terminal stdin must opt in")
	}
}
