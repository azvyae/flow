package main

import "testing"

func TestParseVersion(t *testing.T) {
	config := []byte("version: '3'\n\ninfo:\n  productName: \"Swara\"\n  version: \"1.20.3\" # the app\n")
	got, err := parseVersion(config)
	if err != nil || got != "1.20.3" {
		t.Errorf("parseVersion = %q, %v; want 1.20.3", got, err)
	}
	// The Taskfile schema line at the top is not a version of the app.
	if _, err := parseVersion([]byte("version: '3'\n")); err == nil {
		t.Error("the schema version was taken for the app version")
	}
}

func TestCheckTag(t *testing.T) {
	if err := checkTag("v0.1.0", "0.1.0"); err != nil {
		t.Errorf("matching tag refused: %v", err)
	}
	for _, tag := range []string{"0.1.0", "v0.1.1", "v0.1.0-rc1", ""} {
		if err := checkTag(tag, "0.1.0"); err == nil {
			t.Errorf("tag %q accepted for version 0.1.0", tag)
		}
	}
}
