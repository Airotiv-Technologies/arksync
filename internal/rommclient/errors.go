package rommclient

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrorKind classifies an APIError so callers (the CLI/GUI built later, per
// API01.3) can show the user something more useful than a raw Go error
// string: "check your token" is a different message than "RomM is
// unreachable" or "RomM returned a server error."
type ErrorKind int

const (
	// KindUnknown is the zero value: a failure that doesn't fit the other
	// categories (e.g. a response body that fails to decode as JSON).
	KindUnknown ErrorKind = iota

	// KindAuth means the server rejected the request as unauthenticated or
	// unauthorized (HTTP 401 or 403) — almost always a missing, wrong, or
	// expired Client API Token.
	KindAuth

	// KindNetwork means the request never got a response at all: DNS
	// failure, connection refused, TLS handshake failure, connection reset,
	// etc. Distinct from KindTimeout even though both are transport-level,
	// because a timeout is actionable differently ("the server might just
	// be slow/busy") than e.g. "connection refused" ("check the URL/that
	// RomM is running").
	KindNetwork

	// KindTimeout means the request's context deadline or the http.Client
	// timeout was exceeded before a response arrived.
	KindTimeout

	// KindServer means the server accepted and processed the request far
	// enough to respond, but with a 5xx status — a RomM-side problem, not
	// something the client did wrong.
	KindServer

	// KindClient means the server returned a 4xx status that isn't an auth
	// failure (e.g. 400 bad request, 404 unknown rom_id/save_id, 409
	// conflict on a non-negotiate endpoint). Usually indicates a bug in the
	// request arksync built, or a stale rom_id/save_id.
	KindClient

	// KindResponseTooLarge means the response body exceeded the configured
	// size limit (see SECURITY.md section 6) and reading was aborted before
	// the full body was buffered.
	KindResponseTooLarge

	// KindRedirectRefused means the server tried to redirect the request to
	// a different host than the configured RomM URL, and the client refused
	// to follow it (see SECURITY.md section 6).
	KindRedirectRefused

	// KindTLSVerification means the TLS handshake failed certificate
	// verification (unknown authority, hostname mismatch, pinned-cert
	// mismatch, expired cert, etc.). Deliberately NOT folded into
	// KindNetwork: per docs-work/DOC-SYN01.md section 7.2 ("a compromised
	// or malicious RomM server"), a cert/identity failure is exactly the
	// signal a DNS-poisoning or LAN MITM attack produces, and collapsing it
	// into a generic "network error" would hide that from the user at the
	// moment it matters most. The fix is never to disable verification —
	// it's to configure Config.PinnedCertPath/PinnedCertSHA256 for a
	// legitimate self-signed RomM instance.
	KindTLSVerification
)

func (k ErrorKind) String() string {
	switch k {
	case KindAuth:
		return "auth"
	case KindNetwork:
		return "network"
	case KindTimeout:
		return "timeout"
	case KindServer:
		return "server"
	case KindClient:
		return "client"
	case KindResponseTooLarge:
		return "response_too_large"
	case KindRedirectRefused:
		return "redirect_refused"
	case KindTLSVerification:
		return "tls_verification"
	default:
		return "unknown"
	}
}

// Sentinel errors for use with errors.Is. An APIError's Is method matches
// these based on its Kind, so callers can write
// `if errors.Is(err, rommclient.ErrAuthentication)` without needing to
// type-assert *APIError themselves.
var (
	ErrAuthentication   = errors.New("rommclient: authentication failed")
	ErrNetwork          = errors.New("rommclient: network error")
	ErrTimeout          = errors.New("rommclient: request timed out")
	ErrServer           = errors.New("rommclient: server error")
	ErrResponseTooLarge = errors.New("rommclient: response body exceeded size limit")
	ErrRedirectRefused  = errors.New("rommclient: refused cross-host redirect")
	ErrTLSVerification  = errors.New("rommclient: TLS certificate verification failed")
)

// APIError is the error type every exported Client method returns on
// failure. Path and Detail are pre-redacted (see redact below) — safe to
// log, print in --json output, or show directly to a user.
type APIError struct {
	Kind ErrorKind

	// StatusCode is the HTTP status code, or 0 for errors that never got a
	// response (KindNetwork, KindTimeout, KindResponseTooLarge before
	// headers, KindRedirectRefused).
	StatusCode int

	// Op names the Client method/operation that failed (e.g. "Negotiate"),
	// for context in logs without needing to parse the message.
	Op string

	// Path is the request's URL path only (scheme+host+path), never the
	// query string or any header — negotiate/upload/download endpoints
	// carry device_id/session_id as query params, which this type
	// deliberately omits from its string form per SECURITY.md section 1.
	Path string

	// Detail is a short, already-redacted human-readable detail (e.g. a
	// truncated server error body, or the underlying transport error's
	// message with the token/query strings stripped).
	Detail string

	// Cause is the underlying error, if any (e.g. the *url.Error from
	// http.Client.Do). It is NOT included verbatim in Error() — only
	// Detail is, since Cause may not have been redacted. Use errors.Unwrap
	// if you need it for inspection, but never format it into user-facing
	// text without redacting it first.
	Cause error
}

func (e *APIError) Error() string {
	switch e.Kind {
	case KindAuth:
		return fmt.Sprintf("rommclient: %s: authentication failed (HTTP %d) - check your RomM Client API Token", e.Op, e.StatusCode)
	case KindTimeout:
		return fmt.Sprintf("rommclient: %s: request timed out - RomM may be slow, unreachable, or the network is down", e.Op)
	case KindNetwork:
		return fmt.Sprintf("rommclient: %s: network error - could not reach RomM at %s: %s", e.Op, e.Path, e.Detail)
	case KindServer:
		return fmt.Sprintf("rommclient: %s: RomM server error (HTTP %d): %s", e.Op, e.StatusCode, e.Detail)
	case KindClient:
		return fmt.Sprintf("rommclient: %s: request rejected (HTTP %d): %s", e.Op, e.StatusCode, e.Detail)
	case KindResponseTooLarge:
		return fmt.Sprintf("rommclient: %s: response body exceeded the configured size limit", e.Op)
	case KindRedirectRefused:
		return fmt.Sprintf("rommclient: %s: refused to follow redirect to a different host (%s)", e.Op, e.Detail)
	case KindTLSVerification:
		return fmt.Sprintf("rommclient: %s: TLS certificate verification failed (%s) - this usually means the server's certificate isn't trusted (e.g. self-signed) or the connection was intercepted; configure a pinned cert/fingerprint for a trusted self-signed instance instead of disabling verification", e.Op, e.Detail)
	default:
		return fmt.Sprintf("rommclient: %s: %s", e.Op, e.Detail)
	}
}

func (e *APIError) Unwrap() error { return e.Cause }

// Is lets errors.Is(err, rommclient.ErrAuthentication) (and friends) work
// without a type assertion.
func (e *APIError) Is(target error) bool {
	switch e.Kind {
	case KindAuth:
		return target == ErrAuthentication
	case KindNetwork:
		return target == ErrNetwork
	case KindTimeout:
		return target == ErrTimeout
	case KindServer:
		return target == ErrServer
	case KindResponseTooLarge:
		return target == ErrResponseTooLarge
	case KindRedirectRefused:
		return target == ErrRedirectRefused
	case KindTLSVerification:
		return target == ErrTLSVerification
	}
	return false
}

// redactQueryString is used to strip query strings (which may carry
// device_id/session_id — lower sensitivity than the token, but still not
// meant for logs per SECURITY.md section 1) out of any URL-shaped text that
// ends up in an error message.
var redactQueryString = regexp.MustCompile(`\?\S*`)

// redact scrubs a string before it is allowed into an APIError's Detail (or
// anywhere else that might be logged, printed as --json, or shown to a
// user). It is the single helper every error-formatting path in this
// package must go through, per SECURITY.md section 1 ("a helper like
// redactToken(s string) string used by every error-formatting path is the
// concrete fix, not a per-call reminder to 'be careful'").
//
// Concretely it strips:
//   - the literal bearer token value, if known
//   - any "Authorization: ..." or "Bearer ..." substring
//   - query strings off any URL-shaped substring
func (c *Client) redact(s string) string {
	return redactToken(s, c.token)
}

// redactToken is the token-redaction half of redact, factored out so it can
// be unit-tested without constructing a Client.
//
// Order matters: the header/bearer patterns run first and consume the
// "Bearer <token>" shape as one match (so it's replaced once, as
// "Authorization: [REDACTED_TOKEN]" / "Bearer [REDACTED_TOKEN]"); only
// afterwards does the literal-token pass catch any remaining bare
// occurrence of the token elsewhere in the string (e.g. if it leaked into
// a query string). Running the literal-token replace first would leave the
// header patterns matching "Authorization: [REDACTED_TOKEN]" too and
// double-redacting it.
func redactToken(s, token string) string {
	s = authHeaderPattern.ReplaceAllString(s, "Authorization: [REDACTED_TOKEN]")
	s = bearerPattern.ReplaceAllString(s, "Bearer [REDACTED_TOKEN]")
	if token != "" {
		s = strings.ReplaceAll(s, token, "[REDACTED_TOKEN]")
	}
	s = redactQueryString.ReplaceAllString(s, "?[REDACTED_QUERY]")
	return s
}

var (
	// authHeaderPattern matches "Authorization: <scheme> <value>" (e.g.
	// "Authorization: Bearer rmm_xxx") as a single unit, up to two
	// whitespace-separated tokens after the colon, so the common
	// "Authorization: Bearer <token>" shape is redacted in one replacement
	// instead of being left partially matched for bearerPattern to also
	// match (which would double-redact it).
	authHeaderPattern = regexp.MustCompile(`(?i)Authorization:\s*\S+(?:\s+\S+)?`)
	// bearerPattern catches a standalone "Bearer <token>" that didn't
	// appear after an "Authorization:" prefix (e.g. embedded in some other
	// diagnostic string).
	bearerPattern = regexp.MustCompile(`(?i)Bearer\s+\S+`)
)

// truncate caps s at n bytes for inclusion in an error Detail, so a huge or
// malformed server error body can't itself become a DoS vector via error
// messages/logs.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "...(truncated)"
}
