/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package gitprovider

import (
	"errors"
	"time"
)

// Kind classifies a provider error (FP11-F-09).
type Kind string

// Error kinds.
const (
	KindNotFound     Kind = "not_found"
	KindUnauthorized Kind = "unauthorized"
	KindForbidden    Kind = "forbidden"
	KindConflict     Kind = "conflict"
	KindRateLimited  Kind = "rate_limited"
	KindUnreachable  Kind = "unreachable"
	KindInvalid      Kind = "invalid"
	KindUnsupported  Kind = "unsupported"
	KindOther        Kind = "other"
)

// Sentinels for errors.Is; every *Error matches the sentinel of its kind.
var (
	ErrNotFound     = &Error{Kind: KindNotFound, Message: "not found"}
	ErrUnauthorized = &Error{Kind: KindUnauthorized, Message: "unauthorized"}
	ErrForbidden    = &Error{Kind: KindForbidden, Message: "forbidden"}
	ErrConflict     = &Error{Kind: KindConflict, Message: "conflict"}
	ErrRateLimited  = &Error{Kind: KindRateLimited, Message: "rate limited"}
	ErrUnreachable  = &Error{Kind: KindUnreachable, Message: "unreachable"}
	ErrInvalid      = &Error{Kind: KindInvalid, Message: "invalid"}
	ErrUnsupported  = &Error{Kind: KindUnsupported, Message: "unsupported"}
)

// Error is a provider or registry error translated for people (NF-10). Message explains it with
// a hint; Detail keeps the provider's own message, which the SPA shows on demand. Neither ever
// holds a token.
type Error struct {
	Kind    Kind
	Message string
	// Permission names a missing permission, e.g. "Contents (write)" or "write:repository".
	Permission string
	// Status is the HTTP status of the provider, 0 for transport errors.
	Status int
	Detail string
	// RetryAfter is set for KindRateLimited when the provider says when to retry.
	RetryAfter time.Duration
}

func (e *Error) Error() string { return e.Message }

// Is matches the sentinel of the same kind.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && isSentinel(t) && t.Kind == e.Kind
}

func isSentinel(e *Error) bool {
	switch e {
	case ErrNotFound, ErrUnauthorized, ErrForbidden, ErrConflict, ErrRateLimited, ErrUnreachable,
		ErrInvalid, ErrUnsupported:
		return true
	}
	return false
}

// KindOf returns the kind of a provider error, KindOther for any other error.
func KindOf(err error) Kind {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Kind
	}
	return KindOther
}
