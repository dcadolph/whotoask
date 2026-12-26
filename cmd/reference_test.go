package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// TestEveryCommandIsDocumented holds the reference to its own claim. It opens
// with "every command, flag, source, and environment variable", and a command
// that ships without a section quietly makes that false: the people most likely
// to read the reference are the ones who cannot ask anybody.
func TestEveryCommandIsDocumented(t *testing.T) {
	t.Parallel()
	doc, err := os.ReadFile("../docs/REFERENCE.md")
	if err != nil {
		t.Fatalf("read reference: %v", err)
	}
	reference := string(doc)

	// Cobra generates these two, and they document themselves.
	generated := map[string]bool{"help": true, "completion": true}

	for _, sub := range newRootCmd().Commands() {
		name := sub.Name()
		if generated[name] || sub.Hidden {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(reference, "## whotoask "+name+"\n") {
				t.Errorf("docs/REFERENCE.md has no `## whotoask %s` section", name)
			}
		})
	}
}

// TestEveryFlagIsDocumented holds the same claim for flags: each one a command takes is named in
// that command's own section, and each long flag named anywhere in a guide exists somewhere.
func TestEveryFlagIsDocumented(t *testing.T) {
	t.Parallel()
	doc, err := os.ReadFile("../docs/REFERENCE.md")
	if err != nil {
		t.Fatalf("read reference: %v", err)
	}
	reference := string(doc)
	root := newRootCmd()
	sectionOf := func(name string) string {
		_, section, _ := strings.Cut(reference, "## whotoask "+name+"\n")
		section, _, _ = strings.Cut(section, "\n## ")
		return section
	}

	var walk func(c *cobra.Command, section string)
	walk = func(c *cobra.Command, section string) {
		c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden || f.Name == "help" {
				return
			}
			if !regexp.MustCompile(`--` + regexp.QuoteMeta(f.Name) + `\b`).MatchString(section) {
				t.Errorf("docs/REFERENCE.md never names --%s of %q", f.Name, c.CommandPath())
			}
		})
		for _, sub := range c.Commands() {
			walk(sub, section)
		}
	}
	for _, sub := range root.Commands() {
		section := sectionOf(sub.Name())
		if section == "" {
			continue
		}
		// The demo command says it takes the flags serve does, so serve's section names them.
		if m := regexp.MustCompile("same flags as `([a-z]+)`").FindStringSubmatch(section); m != nil {
			section += sectionOf(m[1])
		}
		walk(sub, section)
	}
}

// TestGuideCommandsParse runs the flag parser over every whotoask line in the guides' code
// blocks, so a command somebody copies out of one names a command and flags that exist.
func TestGuideCommandsParse(t *testing.T) {
	t.Parallel()
	guides, err := filepath.Glob("../docs/*.md")
	if err != nil || len(guides) == 0 {
		t.Fatalf("find guides: %v", err)
	}
	guides = append(guides, "../README.md")
	flag := regexp.MustCompile(`(?:^|[\s\[(])--([a-z][a-z-]+)`)
	command := regexp.MustCompile(`^(?:    |\t)(?:.*[\s|])?whotoask ([a-z].*)$`)
	seen := 0
	for _, guide := range guides {
		body, err := os.ReadFile(guide)
		if err != nil {
			t.Fatalf("read %s: %v", guide, err)
		}
		text := regexp.MustCompile(`\\\n\s+`).ReplaceAllString(string(body), " ")
		for line := range strings.SplitSeq(text, "\n") {
			m := command.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			rest, _, _ := strings.Cut(m[1], "  #")
			rest, _, _ = strings.Cut(rest, " | ")
			found, _, err := newRootCmd().Find(strings.Fields(rest))
			if err != nil {
				t.Errorf("%s: %q: %v", guide, line, err)
				continue
			}
			seen++
			for _, f := range flag.FindAllStringSubmatch(rest, -1) {
				if found.Flags().Lookup(f[1]) == nil && found.InheritedFlags().Lookup(f[1]) == nil {
					t.Errorf("%s: %q names --%s, which %q does not take", guide, strings.TrimSpace(line), f[1], found.CommandPath())
				}
			}
		}
	}
	if seen < 50 {
		t.Errorf("read %d commands from the guides, want at least 50", seen)
	}
}
