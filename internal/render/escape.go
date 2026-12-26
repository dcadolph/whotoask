package render

import "github.com/dcadolph/whotoask/internal/text"

// EscapeControls returns s with every terminal control character replaced by its
// visible escape. See text.EscapeControls.
func EscapeControls(s string) string { return text.EscapeControls(s) }

// EscapeControlsList escapes every element of items, for the slices renderers
// join into one line.
func EscapeControlsList(items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = EscapeControls(s)
	}
	return out
}
