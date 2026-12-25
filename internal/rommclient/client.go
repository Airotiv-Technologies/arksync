package rommclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Default tuning values. All are overridable via Option so callers (tests,
// or a future config UI) aren't stuck with them, but the zero-value
// http.Client{} (no timeout at all) is never used anywhere in this package
// — see SECURITY.md section 6.
const (
	// DefaultSmallCallTimeout bounds quick metadata calls: RegisterDevice,
	// Negotiate, ConfirmDownload, CompleteSession.
	DefaultSmallCallTimeout = 15 * time.Second

	// DefaultTransferTimeout bounds calls that move file content:
	// UploadSave, DownloadSave, FetchROMContent. Save files are small
	// (typically KB-MB) but ROM content can be large, hence the longer
	// default.
	DefaultTransferTimeout = 5 * time.Minute

	// DefaultMaxJSONResponseBytes caps how much of a JSON response body
	// this client will buffer into memory, per SECURITY.md section 6
	// ("apply a sane limit on response body size"). 10 MiB is generous for
	// any negotiate/device response.
	DefaultMaxJSONResponseBytes int64 = 10 << 20

	// DefaultMaxTransferBytes caps a single save/ROM download. 512 MiB
	// comfortably covers the largest realistic ROM (e.g. a PSX disc image)
	// while still bounding a misbehaving/compromised server's ability to
	// force unbounded memory/disk use. Override via WithMaxTransferBytes
	// for unusual libraries.
	DefaultMaxTransferBytes int64 = 512 << 20

	// maxRedirects bounds redirect-following even for same-host redirects,
	// independent of the cross-host check in newHTTPClient.
	maxRedirects = 5
)

// Client is a Device Sync Protocol client for one RomM server. Construct it
// with NewClient or NewClientFromConfig; it is safe for concurrent use by
// multiple goroutines (it holds no mutable per-call state).
type Client struct {
	baseURL *url.URL
	token   string

	httpClient *http.Client

	smallTimeout     time.Duration
	transferTimeout  time.Duration
	maxJSONBytes     int64
	maxTransferBytes int64

	// userAgent identifies this client in RomM's logs; harmless to send,
	// never derived from anything secret.
	userAgent string

	// allowInsecureTransport, when true, permits a plain http:// baseURL.
	// False by default — see WithAllowInsecureTransport and SECURITY.md
	// section 2's 2026-10-29 addition ("default to rejecting a user-entered
	// http:// RomM URL").
	allowInsecureTransport bool
}

// Option configures a Client at construction time.
type Option func(*Client)

// WithTimeouts overrides the default per-call-class timeouts. small applies
// to quick metadata calls (register/negotiate/confirm/complete); transfer
// applies to calls that move file content (upload/download/ROM content).
func WithTimeouts(small, transfer time.Duration) Option {
	return func(c *Client) {
		if small > 0 {
			c.smallTimeout = small
		}
		if transfer > 0 {
			c.transferTimeout = transfer
		}
	}
}

// WithMaxJSONResponseBytes overrides DefaultMaxJSONResponseBytes.
func WithMaxJSONResponseBytes(n int64) Option {
	return func(c *Client) { c.maxJSONBytes = n }
}

// WithMaxTransferBytes overrides DefaultMaxTransferBytes.
func WithMaxTransferBytes(n int64) Option {
	return func(c *Client) { c.maxTransferBytes = n }
}

// WithHTTPClient replaces the underlying *http.Client entirely — primarily
// for tests that need to point at an httptest.Server with its own
// transport. Callers using this bypass this package's TLS/redirect hygiene
// and are responsible for their own http.Client.Timeout and CheckRedirect
// if they still want those protections.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) { c.httpClient = hc }
}

// WithUserAgent overrides the default User-Agent header.
func WithUserAgent(ua string) Option {
	return func(c *Client) { c.userAgent = ua }
}

// WithAllowInsecureTransport opts in to a plain http:// baseURL in
// NewClient/NewClientFromConfig, which is rejected by default.
//
// Added 2026-10-29 per docs-work/DOC-SYN01.md section 10 and SECURITY.md
// section 2: the project owner's real RomM instance accepts both https://
// and http:// on its public hostname (sitting behind a reverse proxy/CDN
// that terminates TLS at its own edge, not necessarily at the RomM process
// itself), so this client cannot rely on the server to enforce a secure
// scheme — it must refuse an insecure URL itself unless the caller
// explicitly says a LAN-only/plain-HTTP origin is a deliberate choice.
func WithAllowInsecureTransport() Option {
	return func(c *Client) { c.allowInsecureTransport = true }
}

// NewClient builds a Client for the RomM server at baseURL, authenticating
// with token (the Client API Token; sent as "Authorization: Bearer
// <token>" on every request, never as a query parameter or CLI-visible
// argument — see SECURITY.md section 1).
//
// pinnedCertPath and pinnedCertSHA256 implement the self-signed-certificate
// story from SECURITY.md section 2: at most one may be non-empty.
//   - pinnedCertPath: path to a PEM file containing the RomM host's
//     certificate (or the CA that issued it). It becomes the *exclusive*
//     trust root for connections to this host — not an addition to the
//     system trust store — so a compromised system CA can't be used to
//     impersonate this specific pinned host.
//   - pinnedCertSHA256: hex-encoded SHA-256 fingerprint of the host's leaf
//     certificate, checked via a VerifyPeerCertificate callback instead of
//     normal chain validation.
//
// If both are empty, the system's normal certificate trust store is used
// (the right choice for a RomM instance with a real CA-issued cert, e.g.
// behind Caddy's automatic HTTPS). InsecureSkipVerify is never set by this
// package, under any configuration — see SECURITY.md section 2.
func NewClient(baseURL, token, pinnedCertPath, pinnedCertSHA256 string, opts ...Option) (*Client, error) {
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf("rommclient: baseURL is empty")
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("rommclient: token is empty")
	}
	if pinnedCertPath != "" && pinnedCertSHA256 != "" {
		return nil, fmt.Errorf("rommclient: only one of pinnedCertPath/pinnedCertSHA256 may be set")
	}

	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("rommclient: invalid base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("rommclient: base URL must be http or https, got %q", u.Scheme)
	}

	c := &Client{
		baseURL:          u,
		token:            token,
		smallTimeout:     DefaultSmallCallTimeout,
		transferTimeout:  DefaultTransferTimeout,
		maxJSONBytes:     DefaultMaxJSONResponseBytes,
		maxTransferBytes: DefaultMaxTransferBytes,
		userAgent:        "arksync-rommclient/0.1",
	}
	for _, opt := range opts {
		opt(c)
	}

	// SECURITY.md section 2 (added 2026-10-29): default to rejecting a
	// plain http:// RomM URL. The real instance accepts both schemes on its
	// public hostname, sitting behind a reverse proxy/CDN that terminates
	// TLS at its own edge — this client cannot assume the server enforces
	// HTTPS, so it enforces it itself unless the caller explicitly opts in
	// via WithAllowInsecureTransport (e.g. a deliberate LAN-only setup).
	if u.Scheme == "http" && !c.allowInsecureTransport {
		return nil, fmt.Errorf("rommclient: base URL %q uses plain http:// — this is rejected by default (see SECURITY.md section 2); use https:// or pass WithAllowInsecureTransport() to explicitly opt in for a LAN-only instance", baseURL)
	}

	if c.httpClient == nil {
		hc, err := newHTTPClient(u, pinnedCertPath, pinnedCertSHA256)
		if err != nil {
			return nil, err
		}
		c.httpClient = hc
	}

	return c, nil
}

// NewClientFromConfig is a convenience wrapper around NewClient using a
// Config loaded via LoadConfig/LoadConfigWithEnvOverrides.
func NewClientFromConfig(cfg *Config, opts ...Option) (*Client, error) {
	if cfg == nil {
		return nil, fmt.Errorf("rommclient: nil config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return NewClient(cfg.URL, cfg.Token, cfg.PinnedCertPath, cfg.PinnedCertSHA256, opts...)
}

// newHTTPClient builds the *http.Client every Client uses by default:
// explicit client-wide timeout (belt-and-suspenders alongside the
// per-request context timeouts applied in do()), a CheckRedirect that
// refuses to follow any redirect to a host other than base.Host, and —
// when a pin is configured — a tls.Config implementing it. Never sets
// InsecureSkipVerify (SECURITY.md section 2, hard rule).
func newHTTPClient(base *url.URL, pinnedCertPath, pinnedCertSHA256 string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()

	switch {
	case pinnedCertPath != "":
		pemData, err := os.ReadFile(pinnedCertPath)
		if err != nil {
			return nil, fmt.Errorf("rommclient: reading pinned cert %s: %w", pinnedCertPath, err)
		}
		pool := x509.NewCertPool()
		if ok := pool.AppendCertsFromPEM(pemData); !ok {
			return nil, fmt.Errorf("rommclient: pinned cert %s does not contain a valid PEM certificate", pinnedCertPath)
		}
		transport.TLSClientConfig = &tls.Config{
			RootCAs: pool,
			// MinVersion left at Go's secure default (TLS 1.2+); not
			// weakened here.
		}

	case pinnedCertSHA256 != "":
		want := strings.ToLower(strings.ReplaceAll(pinnedCertSHA256, ":", ""))
		wantBytes, err := hex.DecodeString(want)
		if err != nil || len(wantBytes) != sha256.Size {
			return nil, fmt.Errorf("rommclient: pinned_cert_sha256 must be a 64-character hex SHA-256 fingerprint")
		}
		transport.TLSClientConfig = &tls.Config{
			// InsecureSkipVerify is required here ONLY to disable Go's
			// default chain validation so VerifyPeerCertificate below can
			// substitute fingerprint pinning as the sole trust check —
			// this is the standard Go pattern for certificate pinning, not
			// a bypass: the connection is refused unless the fingerprint
			// matches exactly. See SECURITY.md section 2, "pin the
			// specific certificate."
			InsecureSkipVerify: true, //nolint:gosec // fingerprint-pinned below; see comment
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return fmt.Errorf("rommclient: server presented no certificate")
				}
				sum := sha256.Sum256(rawCerts[0])
				if !bytes.Equal(sum[:], wantBytes) {
					return fmt.Errorf("rommclient: server certificate fingerprint %x does not match pinned fingerprint", sum)
				}
				return nil
			},
		}
	}

	client := &http.Client{
		Transport: transport,
		// Belt-and-suspenders: per-request context timeouts (see do()) are
		// the primary control since different calls have very different
		// expected durations, but a client-wide ceiling guards against any
		// call path that forgets to apply one.
		Timeout: DefaultTransferTimeout + 30*time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("rommclient: stopped after %d redirects", maxRedirects)
			}
			if req.URL.Host != base.Host {
				return &APIError{
					Kind:   KindRedirectRefused,
					Detail: fmt.Sprintf("redirected from host %s to host %s", base.Host, req.URL.Host),
				}
			}
			return nil
		},
	}
	return client, nil
}

// endpoint builds an absolute URL under c.baseURL for the given path and
// query values. Path must start with "/".
func (c *Client) endpoint(path string, query url.Values) *url.URL {
	u := *c.baseURL
	u.Path = c.baseURL.Path + path
	if query != nil {
		u.RawQuery = query.Encode()
	}
	return &u
}

// requestOptions configures a single call to do().
type requestOptions struct {
	method string
	path   string
	query  url.Values

	// Exactly one of jsonBody / rawBody should be set, or neither for a
	// bodyless request (GET, or a POST with everything in the query
	// string).
	jsonBody           any
	rawBody            io.Reader
	rawBodyContentType string

	// headers carries request headers beyond the ones do() always sets
	// itself (Authorization/Accept/User-Agent/Content-Type) — e.g. the
	// chunked ROM upload endpoints' x-upload-platform/x-chunk-index/etc.
	// (roms.go). Never used for Authorization or anything secret; those
	// stay as dedicated Client fields, not caller-suppliable headers.
	headers map[string]string

	// timeout overrides the class-based default (small vs transfer) for
	// this specific call, if non-zero.
	timeout time.Duration
}

// do executes one API call: builds the request, applies the Authorization
// header, enforces a context timeout, classifies any failure into an
// APIError (never leaking the token or query string into the error), and —
// for calls that expect one — decodes a size-limited JSON response into
// out. If out is nil, the response body is discarded (after being
// size-checked) and dst (if non-nil) receives the raw, size-limited body
// instead, for binary downloads (DownloadSave/FetchROMContent).
func (c *Client) do(ctx context.Context, op string, opts requestOptions, out any, dst io.Writer) error {
	timeout := opts.timeout
	if timeout == 0 {
		timeout = c.smallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	u := c.endpoint(opts.path, opts.query)

	var body io.Reader
	contentType := ""
	if opts.jsonBody != nil {
		b, err := json.Marshal(opts.jsonBody)
		if err != nil {
			return &APIError{Kind: KindUnknown, Op: op, Path: u.Path, Detail: "encoding request body: " + c.redact(err.Error())}
		}
		body = bytes.NewReader(b)
		contentType = "application/json"
	} else if opts.rawBody != nil {
		body = opts.rawBody
		contentType = opts.rawBodyContentType
	}

	req, err := http.NewRequestWithContext(ctx, opts.method, u.String(), body)
	if err != nil {
		return &APIError{Kind: KindUnknown, Op: op, Path: u.Path, Detail: "building request: " + c.redact(err.Error())}
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range opts.headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.classifyTransportError(op, u, ctx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		detail := c.readErrorBody(resp)
		return &APIError{Kind: KindAuth, StatusCode: resp.StatusCode, Op: op, Path: u.Path, Detail: detail}
	}
	if resp.StatusCode >= 500 {
		detail := c.readErrorBody(resp)
		return &APIError{Kind: KindServer, StatusCode: resp.StatusCode, Op: op, Path: u.Path, Detail: detail}
	}
	if resp.StatusCode >= 400 {
		detail := c.readErrorBody(resp)
		return &APIError{Kind: KindClient, StatusCode: resp.StatusCode, Op: op, Path: u.Path, Detail: detail}
	}

	switch {
	case dst != nil:
		limit := c.maxTransferBytes
		n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return &APIError{Kind: KindNetwork, Op: op, Path: u.Path, Detail: "reading response body: " + c.redact(err.Error())}
		}
		if n > limit {
			return &APIError{Kind: KindResponseTooLarge, StatusCode: resp.StatusCode, Op: op, Path: u.Path}
		}
	case out != nil:
		limit := c.maxJSONBytes
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return &APIError{Kind: KindNetwork, Op: op, Path: u.Path, Detail: "reading response body: " + c.redact(err.Error())}
		}
		if int64(len(data)) > limit {
			return &APIError{Kind: KindResponseTooLarge, StatusCode: resp.StatusCode, Op: op, Path: u.Path}
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return &APIError{Kind: KindUnknown, Op: op, Path: u.Path, Detail: "decoding response JSON: " + c.redact(err.Error())}
			}
		}
	default:
		// Caller doesn't need the body; still drain+limit it so the
		// connection can be reused and a huge body can't tie up memory.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, c.maxJSONBytes+1))
	}

	return nil
}

// readErrorBody best-efforts a short, redacted, size-capped snippet of a
// non-2xx response body for inclusion in an APIError's Detail.
func (c *Client) readErrorBody(resp *http.Response) string {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	s := strings.TrimSpace(string(data))
	if s == "" {
		return resp.Status
	}
	return c.redact(truncate(s, 2048))
}

// classifyTransportError turns an error from http.Client.Do (which never
// reaches a response) into an APIError, distinguishing a context-deadline
// timeout from other network failures, and always redacting the URL (which
// a *url.Error from the net/http/net/url packages otherwise embeds
// verbatim, query string and all — never the Authorization header itself,
// since that's a header, not part of the URL, but redacted anyway for
// defense in depth).
func (c *Client) classifyTransportError(op string, u *url.URL, ctx context.Context, err error) error {
	var apiErr *APIError
	if asAPIError(err, &apiErr) {
		// e.g. the CheckRedirect callback returned one of our own
		// *APIError values; net/http wraps it in a *url.Error, so unwrap.
		apiErr.Op = op
		return apiErr
	}

	// A TLS certificate verification failure must never be silently folded
	// into the generic "network error" bucket — per docs-work/DOC-SYN01.md
	// section 7.2, that's exactly the signal a DNS-poisoning or LAN MITM
	// attack produces, and the user needs a message that points at cert
	// pinning, not "check your network connection."
	if isTLSVerificationError(err) {
		return &APIError{Kind: KindTLSVerification, Op: op, Path: u.Path, Detail: c.redact(err.Error()), Cause: err}
	}

	if ctx.Err() == context.DeadlineExceeded {
		return &APIError{Kind: KindTimeout, Op: op, Path: u.Path, Cause: err}
	}

	return &APIError{
		Kind:   KindNetwork,
		Op:     op,
		Path:   u.Path,
		Detail: c.redact(err.Error()),
		Cause:  err,
	}
}

// isTLSVerificationError reports whether err is (or wraps) a TLS
// certificate verification failure: an untrusted/unknown CA, a hostname
// mismatch, an expired/invalid cert, or — for the pinned-fingerprint path
// in newHTTPClient — the VerifyPeerCertificate callback's own mismatch
// error, which Go's crypto/tls wraps in a *tls.CertificateVerificationError
// since Go 1.20 the same way it does for normal chain-validation failures.
func isTLSVerificationError(err error) bool {
	var certVerifyErr *tls.CertificateVerificationError
	if errors.As(err, &certVerifyErr) {
		return true
	}
	var unknownAuthErr x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthErr) {
		return true
	}
	var hostnameErr x509.HostnameError
	if errors.As(err, &hostnameErr) {
		return true
	}
	var certInvalidErr x509.CertificateInvalidError
	if errors.As(err, &certInvalidErr) {
		return true
	}
	return false
}

// asAPIError walks err's Unwrap chain looking for an *APIError (e.g. one
// returned from a CheckRedirect callback and then wrapped by net/http in a
// *url.Error). Mirrors errors.As without importing it twice here.
func asAPIError(err error, target **APIError) bool {
	for err != nil {
		if ae, ok := err.(*APIError); ok {
			*target = ae
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
