package simorg

import "errors"

var (
	// ErrFill reports a Microsoft Graph call the Teams fill could not make.
	ErrFill = errors.New("simorg: teams fill")
	// ErrFillModel reports a company model the Teams fill cannot write as it is.
	ErrFillModel = errors.New("simorg: teams fill model")
	// ErrTenantNotEmpty reports a tenant that already holds a team, which the
	// Teams fill refuses so a second run never doubles the company.
	ErrTenantNotEmpty = errors.New("simorg: tenant already holds a team")
)
