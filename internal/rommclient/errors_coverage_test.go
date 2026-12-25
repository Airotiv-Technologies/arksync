package rommclient

import (
	"errors"
	"testing"
)

// ---- ErrorKind.String (errors.go:72, previously 0%) ----

func TestErrorKind_String(t *testing.T) {
	cases := []struct {
		kind ErrorKind
		want string
	}{
		{KindUnknown, "unknown"},
		{KindAuth, "auth"},
		{KindNetwork, "network"},
		{KindTimeout, "timeout"},
		{KindServer, "server"},
		{KindClient, "client"},
		{KindResponseTooLarge, "response_too_large"},
		{KindRedirectRefused, "redirect_refused"},
		{KindTLSVerification, "tls_verification"},
		{ErrorKind(999), "unknown"}, // unrecognized value falls back to the default case
	}
	for _, tc := range cases {
		if got := tc.kind.String(); got != tc.want {
			t.Errorf("ErrorKind(%d).String() = %q, want %q", tc.kind, got, tc.want)
		}
	}
}

// ---- APIError.Error (errors.go:143, previously 20%) ----

func TestAPIError_Error_EveryKind(t *testing.T) {
	cases := []struct {
		name string
		err  *APIError
		want string
	}{
		{
			"auth",
			&APIError{Kind: KindAuth, Op: "Op1", StatusCode: 401},
			"rommclient: Op1: authentication failed (HTTP 401) - check your RomM Client API Token",
		},
		{
			"timeout",
			&APIError{Kind: KindTimeout, Op: "Op2"},
			"rommclient: Op2: request timed out - RomM may be slow, unreachable, or the network is down",
		},
		{
			"network",
			&APIError{Kind: KindNetwork, Op: "Op3", Path: "/x", Detail: "boom"},
			"rommclient: Op3: network error - could not reach RomM at /x: boom",
		},
		{
			"server",
			&APIError{Kind: KindServer, Op: "Op4", StatusCode: 503, Detail: "unavailable"},
			"rommclient: Op4: RomM server error (HTTP 503): unavailable",
		},
		{
			"client",
			&APIError{Kind: KindClient, Op: "Op5", StatusCode: 404, Detail: "not found"},
			"rommclient: Op5: request rejected (HTTP 404): not found",
		},
		{
			"response too large",
			&APIError{Kind: KindResponseTooLarge, Op: "Op6"},
			"rommclient: Op6: response body exceeded the configured size limit",
		},
		{
			"redirect refused",
			&APIError{Kind: KindRedirectRefused, Op: "Op7", Detail: "host x to host y"},
			"rommclient: Op7: refused to follow redirect to a different host (host x to host y)",
		},
		{
			"tls verification",
			&APIError{Kind: KindTLSVerification, Op: "Op8", Detail: "boom"},
			"rommclient: Op8: TLS certificate verification failed (boom) - this usually means the server's certificate isn't trusted (e.g. self-signed) or the connection was intercepted; configure a pinned cert/fingerprint for a trusted self-signed instance instead of disabling verification",
		},
		{
			"unknown/default",
			&APIError{Kind: KindUnknown, Op: "Op9", Detail: "mystery"},
			"rommclient: Op9: mystery",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

// ---- APIError.Unwrap (errors.go:166, previously 0%) ----

func TestAPIError_Unwrap(t *testing.T) {
	cause := errors.New("underlying")
	e := &APIError{Cause: cause}
	if got := e.Unwrap(); got != cause {
		t.Errorf("Unwrap() = %v, want %v", got, cause)
	}
	e2 := &APIError{}
	if got := e2.Unwrap(); got != nil {
		t.Errorf("Unwrap() = %v, want nil", got)
	}
}

// ---- APIError.Is (errors.go:170, previously 55.6%) ----

func TestAPIError_Is_EveryKind(t *testing.T) {
	cases := []struct {
		kind   ErrorKind
		target error
	}{
		{KindAuth, ErrAuthentication},
		{KindNetwork, ErrNetwork},
		{KindTimeout, ErrTimeout},
		{KindServer, ErrServer},
		{KindResponseTooLarge, ErrResponseTooLarge},
		{KindRedirectRefused, ErrRedirectRefused},
		{KindTLSVerification, ErrTLSVerification},
	}
	for _, tc := range cases {
		e := &APIError{Kind: tc.kind}
		if !e.Is(tc.target) {
			t.Errorf("APIError{Kind: %v}.Is(%v) = false, want true", tc.kind, tc.target)
		}
		if e.Is(errors.New("something else")) {
			t.Errorf("APIError{Kind: %v}.Is(unrelated) = true, want false", tc.kind)
		}
	}
}

func TestAPIError_Is_UnmatchedKindReturnsFalse(t *testing.T) {
	// KindClient and KindUnknown have no sentinel in the switch at all, so
	// Is() must fall through to the trailing "return false" regardless of
	// target.
	e := &APIError{Kind: KindClient}
	if e.Is(ErrAuthentication) {
		t.Error("KindClient.Is(ErrAuthentication) = true, want false")
	}
	u := &APIError{Kind: KindUnknown}
	if u.Is(errors.New("x")) {
		t.Error("KindUnknown.Is(x) = true, want false")
	}
}

// ---- truncate (errors.go:249, previously 66.7%) ----

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Errorf("truncate(short string, 10) = %q, want unchanged", got)
	}
	long := "0123456789abcdef"
	if got := truncate(long, 5); got != "01234...(truncated)" {
		t.Errorf("truncate(long, 5) = %q, want %q", got, "01234...(truncated)")
	}
}
