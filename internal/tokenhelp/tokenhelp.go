// Package tokenhelp holds the words that tell a person which token a source
// needs and how to make one. The connect wizard prints them and the Mac app
// shows them on each source's card, so the two never say different things.
package tokenhelp

import "strings"

// SlackScopes are the bot scopes the Slack source's calls need, thread replies
// included. Public channels are all they cover.
var SlackScopes = []string{ //nolint:gochecknoglobals // Not modified.
	"channels:read", "channels:history", "users:read", "users:read.email",
}

// Help says how to make the token one source needs.
type Help struct {
	// Source is the source's registry name, matching the index --source value.
	Source string `json:"source"`
	// Lead names the kind of token and who can make it.
	Lead string `json:"lead"`
	// Steps are the things to do, in order, one action each.
	Steps []Step `json:"steps"`
	// Note is a line to read after the steps, empty when there is none.
	Note string `json:"note,omitempty"`
	// Link is the page the token is made on, empty when it has no fixed address.
	Link string `json:"link,omitempty"`
	// LinkLabel says where Link goes, empty when there is no Link.
	LinkLabel string `json:"link_label,omitempty"`
	// Server is the help for a site the company runs itself, nil for a source
	// that has only one kind of site.
	Server *Help `json:"server,omitempty"`
}

// Step is one numbered step.
type Step struct {
	// Text is the whole step, with any scopes written out in it.
	Text string `json:"text"`
	// Scopes are the permissions the step adds, for a button that copies them.
	Scopes []string `json:"scopes,omitempty"`
}

// All returns the help for every source that takes a typed token, in setup
// order.
func All() []Help {
	return []Help{slack(), github(), jira(), confluence(), pagerduty()}
}

// For returns the help for source, and false for a source with no typed token.
func For(source string) (Help, bool) {
	for _, h := range All() {
		if h.Source == source {
			return h, true
		}
	}
	return Help{}, false
}

// steps returns a step for each text.
func steps(texts ...string) []Step {
	out := make([]Step, len(texts))
	for i, text := range texts {
		out[i] = Step{Text: text}
	}
	return out
}

// slack is the help for a Slack bot token.
func slack() Help {
	h := Help{
		Source: "slack",
		Lead: "WhoToAsk needs a bot token from a Slack app you make. " +
			"Your workspace may ask an admin to approve it.",
		Steps: steps(
			"Create an app from scratch and pick your workspace.",
			"Under OAuth & Permissions, add these bot scopes: "+strings.Join(SlackScopes, ", ")+".",
			"Install the app to your workspace.",
			"Copy the Bot User OAuth Token. It starts with xoxb-.",
			"In each public channel it should read, type /invite and pick your app.",
		),
		Link:      "https://api.slack.com/apps",
		LinkLabel: "Open Slack's app page",
	}
	h.Steps[1].Scopes = SlackScopes
	return h
}

// github is the help for a GitHub token.
func github() Help {
	return Help{
		Source: "github",
		Lead:   "A fine-grained token with read-only access is the safest choice.",
		Steps: steps(
			"Make a fine-grained token and choose the repositories WhoToAsk may read.",
			"Give it read-only access to Contents, Metadata, Pull requests and Issues.",
			"Copy the token.",
		),
		Note:      "A classic token works too, but its repo scope can also write.",
		Link:      "https://github.com/settings/tokens",
		LinkLabel: "Open GitHub's token page",
	}
}

// jira is the help for a Jira token.
func jira() Help { return atlassian("jira", "Jira") }

// confluence is the help for a Confluence token.
func confluence() Help { return atlassian("confluence", "Confluence") }

// atlassian is the help for source, called product: an Atlassian API token on
// Cloud, and a personal access token on a Server or Data Center site.
func atlassian(source, product string) Help {
	return Help{
		Source: source,
		Lead:   "One Atlassian API token works for both Jira and Confluence.",
		Steps: steps(
			"Sign in with the email you'll enter here.",
			"Choose Create API token, not the one with scopes, and copy it.",
		),
		Link:      "https://id.atlassian.com/manage-profile/security/api-tokens",
		LinkLabel: "Open Atlassian's token page",
		Server: &Help{
			Source: source,
			Lead:   "Server and Data Center use a personal access token from your own site.",
			Steps: steps(
				"In "+product+", open your profile picture, then Profile.",
				"Open Personal Access Tokens and create one.",
				"Copy the token.",
			),
			Note: "If you don't see Personal Access Tokens, ask your " + product + " admin.",
		},
	}
}

// pagerduty is the help for a PagerDuty key.
func pagerduty() Help {
	return Help{
		Source: "pagerduty",
		Lead:   "An account admin can make a read-only key.",
		Steps: steps(
			"In PagerDuty, open Integrations, then API Access Keys.",
			"Create a key and tick Read-only.",
			"Copy the key.",
		),
	}
}
