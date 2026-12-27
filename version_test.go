package main

import (
	"os"
	"strings"
	"testing"
)

func TestReadmeShowsTheVersion(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	if v := strings.TrimSpace(versionFile); v == "" || !strings.Contains(string(readme), "**Version "+v+"**") {
		t.Errorf("README.md should say **Version %s**, as version.txt does", v)
	}
}
