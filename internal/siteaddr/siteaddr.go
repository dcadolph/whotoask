// Package siteaddr tidies the site address a person pastes for Jira or
// Confluence. The connect wizard and the Mac app both use it, so an address one
// of them accepts is saved the same way by the other.
package siteaddr

import (
	"net/url"
	"strings"
)

// cloudSuffix ends the host of every site on Atlassian's own cloud.
const cloudSuffix = ".atlassian.net"

// Address is a site address as it is saved.
type Address struct {
	// URL is the tidied address.
	URL string `json:"url"`
	// Cloud reports whether the site is on Atlassian's own cloud.
	Cloud bool `json:"cloud"`
}

// Clean tidies raw: it adds https:// to an address with no scheme and drops
// spaces around it, a query, a fragment, and trailing slashes. A cloud address
// is cut back to its site, since the clients add the path themselves. Any other
// address keeps its path, which can be part of where the company serves the
// site. Text that is no address comes back trimmed, for the first read to
// refuse.
func Clean(raw string) Address {
	text := strings.TrimSpace(raw)
	if text == "" {
		return Address{}
	}
	full := text
	if !strings.Contains(full, "://") {
		full = "https://" + full
	}
	u, err := url.Parse(full)
	if err != nil || u.Host == "" {
		return Address{URL: text}
	}
	u.RawQuery, u.ForceQuery = "", false
	u.Fragment, u.RawFragment = "", ""
	cloud := strings.HasSuffix(strings.ToLower(u.Hostname()), cloudSuffix)
	if cloud {
		u.Path, u.RawPath = "", ""
	}
	return Address{URL: strings.TrimRight(u.String(), "/"), Cloud: cloud}
}
