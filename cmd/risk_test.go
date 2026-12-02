package cmd

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// keysIn returns every object key anywhere in a JSON document.
func keysIn(t *testing.T, raw []byte) map[string]bool {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	out := make(map[string]bool)
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				out[k] = true
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

// riskPerson is one listed person as risk --json writes them, decoded loosely
// so any extra key is seen.
type riskPerson map[string]any

// riskJSONView is the part of risk --json this test reads.
type riskJSONView struct {
	// Topics are the scored subjects.
	Topics []struct {
		Topic    string       `json:"topic"`
		Lead     string       `json:"lead"`
		People   []riskPerson `json:"people"`
		Declared []riskPerson `json:"declared"`
	} `json:"topics"`
	// Regions are the joined bodies of work.
	Regions []struct {
		Lead string `json:"lead"`
	} `json:"regions"`
	// Spans are the one-person connections.
	Spans []struct {
		Person string `json:"person"`
	} `json:"spans"`
}

// TestRiskSubjectFormOnDemo verifies the risk view on the sample company names
// people with no share beside them, in JSON and in text: a declared person is
// listed apart from the people with work, and no line that names a person
// holds a number.
func TestRiskSubjectFormOnDemo(t *testing.T) {
	t.Parallel()
	dir := savedDemo(t)
	raw, stderr, err := runCmd(t, "--data-dir", dir, "risk", "--json", "--limit", "0")
	if err != nil {
		t.Fatalf("risk --json: %v\n%s", err, stderr)
	}
	text, stderr, err := runCmd(t, "--data-dir", dir, "risk", "--human", "--limit", "0")
	if err != nil {
		t.Fatalf("risk --human: %v\n%s", err, stderr)
	}
	var view riskJSONView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("unmarshal risk --json: %v", err)
	}
	lines := strings.Split(string(text), "\n")
	ids := func(list []riskPerson) []string {
		var out []string
		for _, p := range list {
			id, _ := p["id"].(string)
			out = append(out, id)
		}
		return out
	}

	tests := []struct {
		Check func(t *testing.T)
	}{{ // Test 0: No share or experts key anywhere, and a listed person is an id, a name, and flags.
		Check: func(t *testing.T) {
			keys := keysIn(t, raw)
			for _, k := range []string{"share", "experts"} {
				if keys[k] {
					t.Errorf("risk --json carries the key %q", k)
				}
			}
			allowed := map[string]bool{"id": true, "name": true, "quiet": true, "deactivated": true}
			for _, tr := range view.Topics {
				for _, p := range slices.Concat(tr.People, tr.Declared) {
					for k := range p {
						if !allowed[k] {
							t.Errorf("%s: a listed person carries the key %q", tr.Topic, k)
						}
					}
				}
			}
		},
	}, { // Test 1: Billing lists its lead under people and the two declared people apart.
		Check: func(t *testing.T) {
			for _, tr := range view.Topics {
				if tr.Topic != "billing" {
					continue
				}
				people, declared := ids(tr.People), ids(tr.Declared)
				if !slices.Contains(people, "angela@example.com") {
					t.Errorf("billing people = %v, want angela@example.com", people)
				}
				for _, id := range []string{"oscar@example.com", "pam@example.com"} {
					if !slices.Contains(declared, id) {
						t.Errorf("billing declared = %v, want %s", declared, id)
					}
					if slices.Contains(people, id) {
						t.Errorf("billing people = %v, holds the declared %s", people, id)
					}
				}
				return
			}
			t.Error("billing is missing")
		},
	}, { // Test 2: The declared row names both people, and no line names them without the label.
		Check: func(t *testing.T) {
			const label = "declared by a source of record: "
			if !slices.Contains(lines, "      "+label+"Oscar Scott, Pam Vance") {
				t.Errorf("no declared row for billing in:\n%s", text)
			}
			for _, line := range lines {
				if (strings.Contains(line, "Oscar Scott") || strings.Contains(line, "Pam Vance")) &&
					!strings.Contains(line, label) {
					t.Errorf("a declared person is named without the label: %q", line)
				}
			}
		},
	}, { // Test 3: No line that names a person holds a percent or a digit.
		Check: func(t *testing.T) {
			names := map[string]bool{}
			for _, tr := range view.Topics {
				names[tr.Lead] = true
				for _, p := range slices.Concat(tr.People, tr.Declared) {
					name, _ := p["name"].(string)
					names[name] = true
				}
			}
			for _, r := range view.Regions {
				names[r.Lead] = true
			}
			for _, s := range view.Spans {
				names[s.Person] = true
			}
			delete(names, "")
			if len(names) == 0 {
				t.Fatal("no names were read from the JSON, so nothing was checked")
			}
			for _, line := range lines {
				for name := range names {
					if strings.Contains(line, name) && strings.ContainsAny(line, "%0123456789") {
						t.Errorf("a number sits beside %s: %q", name, line)
					}
				}
			}
		},
	}, { // Test 4: The lead's own row under billing is marked as the lead.
		Check: func(t *testing.T) {
			for i, line := range lines {
				if !strings.HasPrefix(strings.TrimSpace(line), "billing ") {
					continue
				}
				for _, row := range lines[i+1:] {
					if !strings.HasPrefix(row, "      ") {
						break
					}
					if strings.Contains(row, "Angela Malone") {
						if !strings.HasSuffix(row, "lead on record") {
							t.Errorf("Angela Malone's row under billing = %q, want it to end with the lead mark", row)
						}
						return
					}
				}
			}
			t.Errorf("no row names Angela Malone under billing in:\n%s", text)
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			test.Check(t)
		})
	}
}
