package connector

import (
	"strings"

	"golang.org/x/net/html"

	"github.com/dcadolph/whotoask/internal/graph"
)

// teamsDroppedTags are the elements whose contents never become text: a
// mention carries a coworker's name, which would turn into a search term on
// the author, and the rest carry markup, code, or card payloads.
var teamsDroppedTags = map[string]bool{ //nolint:gochecknoglobals // Not modified, a lookup table.
	"at": true, "attachment": true, "script": true, "style": true,
}

// teamsBreakTags are the elements whose end separates words.
var teamsBreakTags = map[string]bool{ //nolint:gochecknoglobals // Not modified, a lookup table.
	"br": true, "p": true, "div": true, "li": true, "tr": true, "td": true, "th": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "codeblock": true, "ul": true, "ol": true, "table": true,
}

// teamsText returns a message's plain text: the subject, when set, then the
// body with mentions, attachments, scripts, and styles dropped, block edges as
// spaces, and entities unescaped. A text body is used as is.
func teamsText(m graph.Message) string {
	body := m.Body.Content
	if strings.EqualFold(m.Body.ContentType, "html") {
		body = htmlText(body)
	}
	return strings.Join(strings.Fields(m.Subject+" "+body), " ")
}

// htmlText walks an HTML fragment and keeps its text nodes outside the dropped tags.
func htmlText(fragment string) string {
	z := html.NewTokenizer(strings.NewReader(fragment))
	var b strings.Builder
	depth := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			if depth == 0 {
				b.Write(z.Text())
			}
		case html.StartTagToken:
			name, _ := z.TagName()
			if teamsDroppedTags[string(name)] {
				depth++
			}
			if teamsBreakTags[string(name)] {
				b.WriteByte(' ')
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if teamsDroppedTags[string(name)] && depth > 0 {
				depth--
			}
			if teamsBreakTags[string(name)] {
				b.WriteByte(' ')
			}
		case html.SelfClosingTagToken:
			name, _ := z.TagName()
			if teamsBreakTags[string(name)] {
				b.WriteByte(' ')
			}
		}
	}
}
