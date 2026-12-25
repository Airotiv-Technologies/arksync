package rommclient

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mustParseURL is a small test helper so the many direct, white-box tests in
// this file don't each repeat url.Parse's own error handling.
func mustParseURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", s, err)
	}
	return u
}

// nilUnwrapper is an error whose Unwrap() returns nil — used to exercise the
// "chain ends with a nil Unwrap" branch of asAPIError/underlyingNotExist,
// distinct from an error that doesn't implement Unwrap at all.
type nilUnwrapper struct{}

func (nilUnwrapper) Error() string { return "nil-unwrapper" }
func (nilUnwrapper) Unwrap() error { return nil }

// generateSelfSignedCertPEM builds a throwaway self-signed certificate (PEM
// encoded) for TestNewHTTPClient_PinnedCertPath_Valid — a real certificate
// is required there since AppendCertsFromPEM actually parses it.
func generateSelfSignedCertPEM(t *testing.T) []byte {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "rommclient-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// ---- Option funcs (client.go:97, 102, 116 — all previously 0%) ----

func TestOption_WithMaxJSONResponseBytes(t *testing.T) {
	c := &Client{}
	WithMaxJSONResponseBytes(12345)(c)
	if c.maxJSONBytes != 12345 {
		t.Fatalf("maxJSONBytes = %d, want 12345", c.maxJSONBytes)
	}
}

func TestOption_WithMaxTransferBytes(t *testing.T) {
	c := &Client{}
	WithMaxTransferBytes(98765)(c)
	if c.maxTransferBytes != 98765 {
		t.Fatalf("maxTransferBytes = %d, want 98765", c.maxTransferBytes)
	}
}

func TestOption_WithUserAgent(t *testing.T) {
	c := &Client{}
	WithUserAgent("my-agent/1.0")(c)
	if c.userAgent != "my-agent/1.0" {
		t.Fatalf("userAgent = %q, want %q", c.userAgent, "my-agent/1.0")
	}
}

func TestOption_WithUserAgent_SentOnRequest(t *testing.T) {
	var gotUA string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		writeJSON(w, http.StatusOK, registerDeviceResponse{DeviceID: "d1"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewClient(srv.URL, "tok", "", "", WithHTTPClient(srv.Client()), WithAllowInsecureTransport(), WithUserAgent("custom-ua/9"))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.RegisterDevice(context.Background(), "m"); err != nil {
		t.Fatalf("RegisterDevice: %v", err)
	}
	if gotUA != "custom-ua/9" {
		t.Fatalf("User-Agent header = %q, want %q", gotUA, "custom-ua/9")
	}
}

// ---- NewClient edge cases (client.go:154, currently 72.7%) ----

func TestNewClient_RejectsEmptyBaseURL(t *testing.T) {
	_, err := NewClient("   ", "tok", "", "")
	if err == nil || !strings.Contains(err.Error(), "baseURL is empty") {
		t.Fatalf("err = %v, want a baseURL-is-empty error", err)
	}
}

func TestNewClient_RejectsEmptyToken(t *testing.T) {
	_, err := NewClient("https://romm.example", "   ", "", "")
	if err == nil || !strings.Contains(err.Error(), "token is empty") {
		t.Fatalf("err = %v, want a token-is-empty error", err)
	}
}

func TestNewClient_RejectsBothPinnedCertFields(t *testing.T) {
	_, err := NewClient("https://romm.example", "tok", "/some/path.pem", "deadbeef")
	if err == nil || !strings.Contains(err.Error(), "only one of pinnedCertPath/pinnedCertSHA256 may be set") {
		t.Fatalf("err = %v, want a mutual-exclusion error", err)
	}
}

func TestNewClient_RejectsInvalidURL(t *testing.T) {
	_, err := NewClient("https://example.com/%zz", "tok", "", "")
	if err == nil || !strings.Contains(err.Error(), "invalid base URL") {
		t.Fatalf("err = %v, want an invalid-base-URL error", err)
	}
}

func TestNewClient_RejectsUnsupportedScheme(t *testing.T) {
	_, err := NewClient("ftp://romm.example", "tok", "", "")
	if err == nil || !strings.Contains(err.Error(), "must be http or https") {
		t.Fatalf("err = %v, want a scheme error", err)
	}
}

func TestNewClient_PropagatesNewHTTPClientError(t *testing.T) {
	_, err := NewClient("https://romm.example", "tok", "/nonexistent/cert.pem", "")
	if err == nil || !strings.Contains(err.Error(), "reading pinned cert") {
		t.Fatalf("err = %v, want newHTTPClient's pinned-cert error to propagate", err)
	}
}

// ---- NewClientFromConfig (client.go:209, previously 0%) ----

func TestNewClientFromConfig_NilConfig(t *testing.T) {
	_, err := NewClientFromConfig(nil)
	if err == nil || !strings.Contains(err.Error(), "nil config") {
		t.Fatalf("err = %v, want a nil-config error", err)
	}
}

func TestNewClientFromConfig_InvalidConfig(t *testing.T) {
	_, err := NewClientFromConfig(&Config{})
	if err == nil {
		t.Fatal("expected an error for a config missing url/token")
	}
}

func TestNewClientFromConfig_BuildsClientFromConfig(t *testing.T) {
	cfg := &Config{URL: "https://romm.example.lan", Token: "rmm_abc"}
	c, err := NewClientFromConfig(cfg)
	if err != nil {
		t.Fatalf("NewClientFromConfig: %v", err)
	}
	if c.token != "rmm_abc" {
		t.Fatalf("token = %q, want rmm_abc", c.token)
	}
	if c.baseURL.Host != "romm.example.lan" {
		t.Fatalf("baseURL host = %q, want romm.example.lan", c.baseURL.Host)
	}
}

// ---- newHTTPClient (client.go:225, previously 14.8%) ----

func TestNewHTTPClient_PinnedCertPath_FileNotFound(t *testing.T) {
	base := mustParseURL(t, "https://romm.example.lan")
	_, err := newHTTPClient(base, "/nonexistent/file.pem", "")
	if err == nil || !strings.Contains(err.Error(), "reading pinned cert") {
		t.Fatalf("err = %v, want a reading-pinned-cert error", err)
	}
}

func TestNewHTTPClient_PinnedCertPath_InvalidPEM(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(path, []byte("this is not a certificate"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	base := mustParseURL(t, "https://romm.example.lan")
	_, err := newHTTPClient(base, path, "")
	if err == nil || !strings.Contains(err.Error(), "does not contain a valid PEM certificate") {
		t.Fatalf("err = %v, want an invalid-PEM error", err)
	}
}

func TestNewHTTPClient_PinnedCertPath_Valid(t *testing.T) {
	certPEM := generateSelfSignedCertPEM(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "good.pem")
	if err := os.WriteFile(path, certPEM, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	base := mustParseURL(t, "https://romm.example.lan")
	hc, err := newHTTPClient(base, path, "")
	if err != nil {
		t.Fatalf("newHTTPClient: %v", err)
	}
	tr, ok := hc.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil {
		t.Fatalf("expected a configured RootCAs pool, got %+v", tr.TLSClientConfig)
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Error("the pinned-cert-path case must never set InsecureSkipVerify")
	}
}

func TestNewHTTPClient_PinnedCertSHA256_InvalidHex(t *testing.T) {
	base := mustParseURL(t, "https://romm.example.lan")
	_, err := newHTTPClient(base, "", "not-hex-zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz")
	if err == nil || !strings.Contains(err.Error(), "must be a 64-character hex SHA-256 fingerprint") {
		t.Fatalf("err = %v, want a fingerprint-format error", err)
	}
}

func TestNewHTTPClient_PinnedCertSHA256_WrongLength(t *testing.T) {
	base := mustParseURL(t, "https://romm.example.lan")
	_, err := newHTTPClient(base, "", "deadbeef") // valid hex, but far short of 32 bytes
	if err == nil || !strings.Contains(err.Error(), "must be a 64-character hex SHA-256 fingerprint") {
		t.Fatalf("err = %v, want a fingerprint-length error", err)
	}
}

func TestNewHTTPClient_PinnedCertSHA256_Valid_VerifyPeerCertificate(t *testing.T) {
	leaf := []byte("fake-leaf-certificate-der-bytes")
	sum := sha256.Sum256(leaf)
	fingerprint := hex.EncodeToString(sum[:])
	// Exercise the ":"-stripping/lower-casing normalization too.
	spacedUpper := strings.ToUpper(fingerprint[:2] + ":" + fingerprint[2:])

	base := mustParseURL(t, "https://romm.example.lan")
	hc, err := newHTTPClient(base, "", spacedUpper)
	if err != nil {
		t.Fatalf("newHTTPClient: %v", err)
	}
	tr, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport is not *http.Transport: %T", hc.Transport)
	}
	if !tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected InsecureSkipVerify = true for the fingerprint-pinning path (chain validation is replaced by VerifyPeerCertificate)")
	}
	verify := tr.TLSClientConfig.VerifyPeerCertificate
	if verify == nil {
		t.Fatal("expected a VerifyPeerCertificate callback")
	}

	if err := verify(nil, nil); err == nil || !strings.Contains(err.Error(), "no certificate") {
		t.Fatalf("verify(no certs) = %v, want a 'no certificate' error", err)
	}

	if err := verify([][]byte{[]byte("a totally different certificate")}, nil); err == nil || !strings.Contains(err.Error(), "does not match pinned fingerprint") {
		t.Fatalf("verify(mismatched cert) = %v, want a fingerprint-mismatch error", err)
	}

	if err := verify([][]byte{leaf}, nil); err != nil {
		t.Fatalf("verify(matching cert) = %v, want nil", err)
	}
}

func TestNewHTTPClient_NoPin_LeavesTLSConfigUnset(t *testing.T) {
	base := mustParseURL(t, "https://romm.example.lan")
	hc, err := newHTTPClient(base, "", "")
	if err != nil {
		t.Fatalf("newHTTPClient: %v", err)
	}
	tr, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport is not *http.Transport: %T", hc.Transport)
	}
	// newHTTPClient must not have touched RootCAs/VerifyPeerCertificate/
	// InsecureSkipVerify when no pin is configured — whatever TLSClientConfig
	// http.DefaultTransport.Clone() itself produces (e.g. ALPN NextProtos)
	// is not this package's concern.
	if tr.TLSClientConfig != nil {
		if tr.TLSClientConfig.RootCAs != nil {
			t.Errorf("RootCAs = %+v, want nil when no pin is configured", tr.TLSClientConfig.RootCAs)
		}
		if tr.TLSClientConfig.VerifyPeerCertificate != nil {
			t.Error("VerifyPeerCertificate should be nil when no pin is configured")
		}
		if tr.TLSClientConfig.InsecureSkipVerify {
			t.Error("InsecureSkipVerify should be false when no pin is configured")
		}
	}
}

func TestNewHTTPClient_CheckRedirect(t *testing.T) {
	base := mustParseURL(t, "https://romm.example.lan")
	hc, err := newHTTPClient(base, "", "")
	if err != nil {
		t.Fatalf("newHTTPClient: %v", err)
	}

	sameHostReq := &http.Request{URL: &url.URL{Host: "romm.example.lan"}}
	if err := hc.CheckRedirect(sameHostReq, nil); err != nil {
		t.Fatalf("CheckRedirect(same host, no history) = %v, want nil", err)
	}

	crossHostReq := &http.Request{URL: &url.URL{Host: "evil.example"}}
	err = hc.CheckRedirect(crossHostReq, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindRedirectRefused {
		t.Fatalf("CheckRedirect(cross host) = %v, want *APIError{Kind: KindRedirectRefused}", err)
	}

	var via []*http.Request
	for i := 0; i < maxRedirects; i++ {
		via = append(via, &http.Request{})
	}
	err = hc.CheckRedirect(sameHostReq, via)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("stopped after %d redirects", maxRedirects)) {
		t.Fatalf("CheckRedirect(too many redirects) = %v, want a stopped-after-N-redirects error", err)
	}
}

// ---- Real end-to-end redirect handling (exercises do()/classifyTransportError
// via newHTTPClient's own CheckRedirect, not WithHTTPClient) ----

func TestEndToEnd_CrossHostRedirectIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.example.invalid/next", http.StatusFound)
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "tok", "", "", WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.RegisterDevice(context.Background(), "m")
	if !errors.Is(err, ErrRedirectRefused) {
		t.Fatalf("errors.Is(err, ErrRedirectRefused) = false; err = %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindRedirectRefused || apiErr.Op != "RegisterDevice" {
		t.Fatalf("err = %v, want *APIError{Kind: KindRedirectRefused, Op: RegisterDevice}", err)
	}
}

func TestEndToEnd_TooManyRedirects(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "tok", "", "", WithAllowInsecureTransport())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.RegisterDevice(context.Background(), "m")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindNetwork {
		t.Fatalf("err = %v, want *APIError{Kind: KindNetwork} (too many same-host redirects)", err)
	}
	if !strings.Contains(apiErr.Detail, "stopped after") {
		t.Errorf("Detail = %q, want it to mention 'stopped after N redirects'", apiErr.Detail)
	}
}

func TestEndToEnd_TLSVerificationFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, registerDeviceResponse{DeviceID: "d1"})
	}))
	defer srv.Close()

	// Deliberately no WithHTTPClient(srv.Client()) and no pin: this exercises
	// newHTTPClient's default (system trust store) path, which must reject a
	// self-signed cert it was never told to trust.
	c, err := NewClient(srv.URL, "tok", "", "")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.RegisterDevice(context.Background(), "m")
	if !errors.Is(err, ErrTLSVerification) {
		t.Fatalf("errors.Is(err, ErrTLSVerification) = false; err = %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindTLSVerification {
		t.Fatalf("err = %v, want *APIError{Kind: KindTLSVerification}", err)
	}
}

// ---- do() (client.go:338, previously 84.5%) ----

func TestDo_EncodingRequestBodyError(t *testing.T) {
	c := &Client{baseURL: mustParseURL(t, "http://example.invalid"), httpClient: http.DefaultClient, smallTimeout: time.Minute}
	err := c.do(context.Background(), "TestOp", requestOptions{
		method:   http.MethodPost,
		path:     "/x",
		jsonBody: make(chan int),
	}, nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !strings.Contains(apiErr.Detail, "encoding request body") {
		t.Fatalf("err = %v, want an encoding-request-body APIError", err)
	}
}

func TestDo_BuildingRequestError(t *testing.T) {
	c := &Client{baseURL: mustParseURL(t, "http://example.invalid"), httpClient: http.DefaultClient, smallTimeout: time.Minute}
	err := c.do(context.Background(), "TestOp", requestOptions{
		method: "BAD METHOD", // contains a space: not a valid HTTP method token
		path:   "/x",
	}, nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !strings.Contains(apiErr.Detail, "building request") {
		t.Fatalf("err = %v, want a building-request APIError", err)
	}
}

func TestDo_4xxReturnsKindClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad request"))
	}))
	defer srv.Close()

	c := newTestClient(t, srv, "rmm_test_token")
	_, err := c.RegisterDevice(context.Background(), "test-machine")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindClient {
		t.Fatalf("err = %v, want *APIError{Kind: KindClient}", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest {
		t.Errorf("StatusCode = %d, want 400", apiErr.StatusCode)
	}
}

func TestDo_DstReadError_TruncatedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("short"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	var buf strings.Builder
	err := c.FetchROMContent(context.Background(), 1, "game.zip", &buf)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindNetwork || !strings.Contains(apiErr.Detail, "reading response body") {
		t.Fatalf("err = %v, want a reading-response-body KindNetwork APIError", err)
	}
}

func TestDo_DstTooLarge(t *testing.T) {
	content := strings.Repeat("x", 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, "tok", "", "", WithHTTPClient(srv.Client()), WithAllowInsecureTransport(), WithMaxTransferBytes(10))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	var buf strings.Builder
	err = c.FetchROMContent(context.Background(), 1, "game.zip", &buf)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindResponseTooLarge {
		t.Fatalf("err = %v, want *APIError{Kind: KindResponseTooLarge}", err)
	}
}

func TestDo_OutReadError_TruncatedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	_, err := c.ListPlatforms(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindNetwork || !strings.Contains(apiErr.Detail, "reading response body") {
		t.Fatalf("err = %v, want a reading-response-body KindNetwork APIError", err)
	}
}

func TestDo_OutTooLarge(t *testing.T) {
	f := newFakeRomM("tok")
	for i := 0; i < 1000; i++ {
		f.platforms = append(f.platforms, platformWire{ID: int64(i), Slug: fmt.Sprintf("slug-%d", i)})
	}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c, err := NewClient(srv.URL, "tok", "", "", WithHTTPClient(srv.Client()), WithAllowInsecureTransport(), WithMaxJSONResponseBytes(10))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.ListPlatforms(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindResponseTooLarge {
		t.Fatalf("err = %v, want *APIError{Kind: KindResponseTooLarge}", err)
	}
}

func TestDo_OutJSONDecodeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")
	_, err := c.ListPlatforms(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !strings.Contains(apiErr.Detail, "decoding response JSON") {
		t.Fatalf("err = %v, want a decoding-response-JSON APIError", err)
	}
}

// ---- classifyTransportError (client.go:446, previously 66.7%) ----

func TestClassifyTransportError_WrappedAPIError(t *testing.T) {
	c := &Client{}
	u := mustParseURL(t, "http://example.invalid/path")
	wrapped := &url.Error{Op: "Get", URL: u.String(), Err: &APIError{Kind: KindRedirectRefused, Detail: "x"}}
	err := c.classifyTransportError("MyOp", u, context.Background(), wrapped)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindRedirectRefused || apiErr.Op != "MyOp" {
		t.Fatalf("err = %v, want *APIError{Kind: KindRedirectRefused, Op: MyOp}", err)
	}
}

func TestClassifyTransportError_TLSVerification(t *testing.T) {
	c := &Client{}
	u := mustParseURL(t, "http://example.invalid/path")
	tlsErr := x509.HostnameError{Certificate: &x509.Certificate{}, Host: "x"}
	err := c.classifyTransportError("MyOp", u, context.Background(), tlsErr)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindTLSVerification {
		t.Fatalf("err = %v, want *APIError{Kind: KindTLSVerification}", err)
	}
}

func TestClassifyTransportError_Timeout(t *testing.T) {
	c := &Client{}
	u := mustParseURL(t, "http://example.invalid/path")
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond) // ensure the deadline has definitely passed
	err := c.classifyTransportError("MyOp", u, ctx, errors.New("some transport failure"))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindTimeout {
		t.Fatalf("err = %v, want *APIError{Kind: KindTimeout}", err)
	}
}

func TestClassifyTransportError_GenericNetwork(t *testing.T) {
	c := &Client{}
	u := mustParseURL(t, "http://example.invalid/path")
	err := c.classifyTransportError("MyOp", u, context.Background(), errors.New("connection refused"))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindNetwork {
		t.Fatalf("err = %v, want *APIError{Kind: KindNetwork}", err)
	}
}

// ---- isTLSVerificationError (client.go:483, previously 69.2%) ----

func TestIsTLSVerificationError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"CertificateVerificationError", &tls.CertificateVerificationError{Err: errors.New("x")}, true},
		{"UnknownAuthorityError", x509.UnknownAuthorityError{}, true},
		{"HostnameError", x509.HostnameError{Certificate: &x509.Certificate{}, Host: "x"}, true},
		{"CertificateInvalidError", x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired}, true},
		{"generic network error", errors.New("connection refused"), false},
		{"wrapped HostnameError", fmt.Errorf("dial: %w", x509.HostnameError{Certificate: &x509.Certificate{}, Host: "x"}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTLSVerificationError(tc.err); got != tc.want {
				t.Errorf("isTLSVerificationError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// ---- asAPIError (client.go:506, previously 66.7%) ----

func TestAsAPIError(t *testing.T) {
	var target *APIError
	if asAPIError(nil, &target) {
		t.Fatal("asAPIError(nil) = true, want false")
	}

	target = nil
	direct := &APIError{Kind: KindServer}
	if !asAPIError(direct, &target) || target != direct {
		t.Fatalf("asAPIError(direct *APIError) failed: target=%v", target)
	}

	target = nil
	wrapped := &url.Error{Op: "Get", URL: "http://x", Err: &APIError{Kind: KindRedirectRefused}}
	if !asAPIError(wrapped, &target) || target.Kind != KindRedirectRefused {
		t.Fatalf("asAPIError(wrapped *url.Error) failed: target=%v", target)
	}

	target = nil
	if asAPIError(errors.New("plain, no Unwrap"), &target) {
		t.Fatal("asAPIError(plain error without Unwrap) = true, want false")
	}

	target = nil
	if asAPIError(nilUnwrapper{}, &target) {
		t.Fatal("asAPIError(error whose Unwrap() returns nil) = true, want false")
	}
}
