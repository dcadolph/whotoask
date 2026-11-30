package connector

import (
	"context"
	"strings"

	"github.com/dcadolph/whotoask/internal/util"
)

// SelfSource is implemented by sources whose credential names the person who
// holds it, so an index run can tell which record is the user's own. Only
// sources whose current-user call works with the credential the setup asks for
// implement it. Slack is never asked, and PagerDuty's current-user call refuses
// the account-level key its setup asks for.
type SelfSource interface {
	// Self returns the identifiers the credential's holder is known by, in the
	// form the source's records key people by. It returns none for an
	// anonymous connection.
	Self(ctx context.Context) ([]string, error)
}

// selfIDs returns the source-prefixed id and the normalized address of one
// holder, leaving out whichever is blank.
func selfIDs(source, id, email string) []string {
	var out []string
	if id != "" {
		out = append(out, source+":"+id)
	}
	if e := util.NormalizeEmail(email); e != "" {
		out = append(out, e)
	}
	return out
}

// Self returns the token holder's handle, as the GitHub records key people, and
// their public address when the account shows one.
func (g *GitHub) Self(ctx context.Context) ([]string, error) {
	a, err := g.client.Whoami(ctx)
	if err != nil {
		return nil, err
	}
	return selfIDs("github", strings.ToLower(a.Login), a.Email), nil
}

// Self returns the credential holder's site identity and their address when
// the site shows one.
func (j *Jira) Self(ctx context.Context) ([]string, error) {
	u, err := j.client.Whoami(ctx)
	if err != nil {
		return nil, err
	}
	return selfIDs("jira", u.Identity(), u.EmailAddress), nil
}

// Self returns the credential holder's site identity and their address when
// the site shows one.
func (c *Confluence) Self(ctx context.Context) ([]string, error) {
	u, err := c.client.Whoami(ctx)
	if err != nil {
		return nil, err
	}
	return selfIDs("confluence", u.Identity(), u.Email), nil
}
