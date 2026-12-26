package main

import (
	"os"
	"strings"
	"testing"
)

// TestImageServesItsVolume checks that the image's default command reads the index in
// the volume the image declares, where docs/DEPLOY.md has the index run write it.
func TestImageServesItsVolume(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	var volume, command string
	for line := range strings.Lines(string(raw)) {
		if v, ok := strings.CutPrefix(line, "VOLUME "); ok {
			volume = strings.TrimSpace(v)
		}
		if c, ok := strings.CutPrefix(line, "CMD "); ok {
			command = c
		}
	}
	if volume == "" || !strings.Contains(command, `"--data-dir", "`+volume+`"`) {
		t.Errorf("default command %q does not read the volume %q", strings.TrimSpace(command), volume)
	}
}
