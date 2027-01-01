package main

import (
	"slices"
	"testing"
)

func TestSplitList(t *testing.T) {
	if got := splitList(" a, b ,,c "); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("got %q", got)
	}
	if got := splitList(""); got != nil {
		t.Errorf("unset must allow all, got %q", got)
	}
}
