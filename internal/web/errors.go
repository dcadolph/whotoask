package web

import "errors"

// ErrBadRequest marks an error caused by the request itself, such as an
// unknown mode, so the API answers 400 instead of a server error.
var ErrBadRequest = errors.New("web: bad request")

// ErrNoIdentity marks a recall with no record tied to the user to answer for, so the API
// answers 403 with how to tie one instead of a server error.
var ErrNoIdentity = errors.New("recall answers only for your own record")
