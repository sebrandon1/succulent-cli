package lib

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/sebrandon1/go-toolbox/httpx"
	"github.com/sebrandon1/go-toolbox/retry"
	"golang.org/x/time/rate"
)

const (
	DefaultSucculentURL = "https://succulent.eng.redhat.com"
	defaultCLIVersion   = "dev"

	// Size limits for response body reads to prevent memory exhaustion
	MaxResponseSize = 10 * 1024 * 1024 // 10MB for kubeconfig, HTML, and log data

	// Error message hints for common troubleshooting
	errHintCheckSettings = "check --url and --verify-ssl settings"
	errHintServerLogs    = "check server logs for details"
	errHintTruncated     = "(truncated at %s; response may be incomplete)"
)

func friendlyHTTPError(statusCode int) string {
	switch statusCode {
	case 400:
		return "bad request: the server rejected the input; check flag values"
	case 401, 403:
		return "access denied: check credentials and permissions"
	case 404:
		return "not found: verify --env name exists (try: succulent-cli list)"
	case 405:
		return "method not allowed: CLI may be out of date (try: make install)"
	case 409:
		return "conflict: environment may already be provisioned or in use"
	case 422:
		return "invalid parameters: check flag values and required fields"
	case 429:
		return "rate limited: the server is busy; retry in a moment"
	case 500:
		return "internal server error (" + errHintServerLogs + ")"
	case 502, 503:
		return "server unavailable: try again in a few minutes"
	case 504:
		return "server timeout: operation may still be running; check status with 'get info'"
	default:
		return fmt.Sprintf("HTTP %d (%s)", statusCode, errHintCheckSettings)
	}
}

// HTTPStatusError reports an unexpected HTTP status from the service. Its
// message is the same friendly description the CLI has always printed.
type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return friendlyHTTPError(e.StatusCode)
}

// RateLimitError reports that the server kept refusing requests with HTTP 429
// after the retries were used up. It is separate from HTTPStatusError because
// the cause is server load, not a bad request.
type RateLimitError struct {
	// RetryAfter is the delay the server asked for, zero when it gave none.
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("server is rate limiting requests: wait %s and try again", e.RetryAfter)
	}

	return "server is rate limiting requests: wait a moment and try again"
}

// IsHTTPStatus reports whether err wraps an HTTPStatusError with the given code.
func IsHTTPStatus(err error, code int) bool {
	var statusErr *HTTPStatusError

	return errors.As(err, &statusErr) && statusErr.StatusCode == code
}

const (
	// DefaultTimeout bounds a whole request, including the response body read.
	DefaultTimeout = 60 * time.Second
	// DefaultDialTimeout bounds establishing the TCP connection.
	DefaultDialTimeout = 10 * time.Second
	// DefaultTLSHandshakeTimeout bounds the TLS handshake.
	DefaultTLSHandshakeTimeout = 10 * time.Second
	// DefaultRateBurst is the number of requests that may be issued back to
	// back before the rate limiter starts pacing them.
	DefaultRateBurst = 3
)

type Client struct {
	BaseURL             string
	HTTPClient          *http.Client
	userAgentVersion    string
	MaxRetries          int
	RetryBaseDelay      time.Duration
	Timeout             time.Duration
	DialTimeout         time.Duration
	TLSHandshakeTimeout time.Duration
	// RateLimiter paces outbound requests. Nil means no pacing.
	RateLimiter *rate.Limiter
	Logger      *slog.Logger
}

// ClientOptions configures the timeouts and request pacing of a Client. A zero
// field takes the package default, so callers can set only the values they
// care about.
type ClientOptions struct {
	Timeout             time.Duration
	DialTimeout         time.Duration
	TLSHandshakeTimeout time.Duration
	// RateLimit is the sustained request rate in requests per second. Zero
	// disables pacing, which is the default for library callers: the CLI
	// supplies its own conservative limit.
	RateLimit float64
	// RateBurst is how many requests may be issued back to back before pacing
	// applies. Zero takes DefaultRateBurst.
	RateBurst int
}

// rateLimitedTransport waits for a token before every round trip, so requests
// are paced no matter which Client helper issues them, including retries.
type rateLimitedTransport struct {
	base    http.RoundTripper
	limiter *rate.Limiter
}

func (t *rateLimitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.limiter.Wait(req.Context()); err != nil {
		return nil, err
	}

	return t.base.RoundTrip(req)
}

// withRateLimit wraps the client's transport and returns the limiter it uses.
func withRateLimit(httpClient *http.Client, opts ClientOptions) *rate.Limiter {
	if opts.RateLimit <= 0 {
		return nil
	}

	burst := opts.RateBurst
	if burst <= 0 {
		burst = DefaultRateBurst
	}

	limiter := rate.NewLimiter(rate.Limit(opts.RateLimit), burst)

	base := httpClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}

	httpClient.Transport = &rateLimitedTransport{base: base, limiter: limiter}

	return limiter
}

func NewClient(baseURL string, insecureSkipVerify bool, caCertPath string) (*Client, error) {
	return NewClientWithTimeout(baseURL, insecureSkipVerify, caCertPath, DefaultTimeout)
}

func NewClientWithTimeout(baseURL string, insecureSkipVerify bool, caCertPath string, timeout time.Duration) (*Client, error) {
	return NewClientWithOptions(baseURL, insecureSkipVerify, caCertPath, ClientOptions{Timeout: timeout})
}

// NewClientWithOptions builds a Client with the given timeouts, filling in the
// package defaults for any zero field. httpx substitutes its own defaults for
// non-positive values, so normalizing here keeps the CLI's numbers visible.
func NewClientWithOptions(baseURL string, insecureSkipVerify bool, caCertPath string, opts ClientOptions) (*Client, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}

	if opts.DialTimeout <= 0 {
		opts.DialTimeout = DefaultDialTimeout
	}

	if opts.TLSHandshakeTimeout <= 0 {
		opts.TLSHandshakeTimeout = DefaultTLSHandshakeTimeout
	}

	tlsConfig := &tls.Config{
		InsecureSkipVerify: insecureSkipVerify, // #nosec G402 -- lab self-signed certs; --verify-ssl enables verification
	}

	if caCertPath != "" {
		caCert, err := os.ReadFile(caCertPath) // #nosec G304 -- CA path is an explicit user-supplied flag

		if err != nil {
			return nil, fmt.Errorf("reading CA certificate: %w", err)
		}

		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}

		if !pool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to parse CA certificate from %s", caCertPath)
		}

		tlsConfig.RootCAs = pool
	}

	httpOpts := httpx.Options{
		Timeout:             opts.Timeout,
		DialTimeout:         opts.DialTimeout,
		TLSHandshakeTimeout: opts.TLSHandshakeTimeout,
		TLSConfig:           tlsConfig,
	}

	httpClient := httpx.NewHTTPClient(httpOpts)
	limiter := withRateLimit(httpClient, opts)

	return &Client{
		BaseURL:             baseURL,
		userAgentVersion:    defaultCLIVersion,
		HTTPClient:          httpClient,
		MaxRetries:          3,
		RetryBaseDelay:      1 * time.Second,
		Timeout:             opts.Timeout,
		DialTimeout:         opts.DialTimeout,
		TLSHandshakeTimeout: opts.TLSHandshakeTimeout,
		RateLimiter:         limiter,
	}, nil
}

// WithTimeout returns a shallow copy of the client with a different timeout
func (c *Client) WithTimeout(timeout time.Duration) *Client {
	// Create new HTTP client with different timeout
	newHTTPClient := &http.Client{
		Transport: c.HTTPClient.Transport,
		Timeout:   timeout,
	}

	return &Client{
		BaseURL:             c.BaseURL,
		HTTPClient:          newHTTPClient,
		userAgentVersion:    c.userAgentVersion,
		MaxRetries:          c.MaxRetries,
		RetryBaseDelay:      c.RetryBaseDelay,
		Timeout:             timeout,
		DialTimeout:         c.DialTimeout,
		TLSHandshakeTimeout: c.TLSHandshakeTimeout,
		// The transport (and therefore the limiter it waits on) is shared
		// with the original client, so both draw from the same bucket.
		RateLimiter: c.RateLimiter,
		Logger:      c.Logger,
	}
}

// SetUserAgentVersion sets the version sent in the HTTP User-Agent header.
func (c *Client) SetUserAgentVersion(version string) {
	if version != "" {
		c.userAgentVersion = version
	}
}

func (c *Client) newRequest(ctx context.Context, method, requestURL string, body io.Reader) (*http.Request, error) {
	req, err := httpx.NewRequest(ctx, method, requestURL)
	if err != nil {
		return nil, err
	}

	if body != nil {
		req.Body = io.NopCloser(body)

		if sized, ok := body.(interface{ Len() int }); ok {
			req.ContentLength = int64(sized.Len())
		}
	}

	version := c.userAgentVersion
	if version == "" {
		version = defaultCLIVersion
	}
	req.Header.Set("User-Agent", "succulent-cli/"+version)

	return req, nil
}

func (c *Client) logger() *slog.Logger {
	if c.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}

	return c.Logger
}

func (c *Client) logHTTP(method, requestURL string, status int, err error, d time.Duration) {
	attrs := []any{"method", method, "url", requestURL, "duration", d}
	if status != 0 {
		attrs = append(attrs, "status", status)
	}

	if err != nil {
		c.logger().Warn("http request failed", append(attrs, "err", err)...)

		return
	}

	c.logger().Debug("http request", attrs...)
}

func (c *Client) endpointURL(pathFmt string, args ...any) string {
	path := pathFmt
	if len(args) > 0 {
		path = fmt.Sprintf(pathFmt, args...)
	}

	joined := httpx.JoinPath(c.BaseURL, path)
	if joined == c.BaseURL && path != "" && !strings.HasSuffix(joined, path) {
		return strings.TrimRight(c.BaseURL, "/") + "/" + strings.TrimLeft(path, "/")
	}

	return joined
}

func (c *Client) doRequest(ctx context.Context, newReq func() (*http.Request, error)) (*http.Response, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	req, err := newReq()
	if err != nil {
		return nil, err
	}

	return c.HTTPClient.Do(req)
}

// IsTimeoutError reports whether err came from an exhausted client timeout or
// deadline. An HTTP client timeout is a net.Error rather than a wrapped
// context.DeadlineExceeded, so errors.Is alone is not enough.
func IsTimeoutError(err error) bool {
	if err == nil {
		return false
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}

	var netErr net.Error

	return errors.As(err, &netErr) && netErr.Timeout()
}

func (c *Client) doWithRetry(ctx context.Context, newReq func() (*http.Request, error)) (*http.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	req, err := newReq()
	if err != nil {
		return nil, err
	}

	resp, err := retry.Do(ctx, c.HTTPClient, req,
		retry.WithMaxAttempts(c.MaxRetries),
		retry.WithBaseDelay(c.RetryBaseDelay),
		retry.WithHTTPMaxDelay(retry.DefaultHTTPMaxDelay),
		retry.WithRetryMethods(http.MethodGet),
		retry.WithRetryStatus(func(status int) bool {
			// 429 means the server is loaded: back off for as long as it asks
			// instead of adding more traffic.
			return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
		}),
		retry.WithJitter(c.retryJitter),
	)
	if err != nil {
		var rateErr *httpx.RateLimitError
		if errors.As(err, &rateErr) {
			return nil, &RateLimitError{RetryAfter: rateErr.RetryAfter}
		}

		var httpErr *httpx.HTTPError
		if errors.As(err, &httpErr) {
			return nil, fmt.Errorf("server error: status code %d (%s)", httpErr.StatusCode, errHintServerLogs)
		}

		return nil, err
	}

	return resp, nil
}

// retryJitter keeps the CLI's historical backoff shape: a delay of
// delay + [0, delay/2). Each attempt's base delay doubles, as before.
func (c *Client) retryJitter(delay time.Duration) time.Duration {
	half := delay / 2
	if half <= 0 {
		return delay
	}

	n, err := rand.Int(rand.Reader, big.NewInt(int64(half)))
	if err != nil {
		return delay
	}

	return delay + time.Duration(n.Int64())
}

func (c *Client) getRaw(ctx context.Context, requestURL string) (*http.Response, error) {
	start := time.Now()
	resp, err := c.doWithRetry(ctx, func() (*http.Request, error) {
		return c.newRequest(ctx, http.MethodGet, requestURL, nil)
	})
	if err != nil {
		// A rate-limited server is reachable, so the connectivity hint would
		// only mislead.
		var rateErr *RateLimitError
		if !errors.As(err, &rateErr) {
			err = fmt.Errorf("%w (check --url and --verify-ssl settings)", err)
		}

		c.logHTTP(http.MethodGet, requestURL, 0, err, time.Since(start))

		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		err = &HTTPStatusError{StatusCode: resp.StatusCode}
		c.logHTTP(http.MethodGet, requestURL, resp.StatusCode, err, time.Since(start))

		return nil, err
	}

	c.logHTTP(http.MethodGet, requestURL, resp.StatusCode, nil, time.Since(start))

	return resp, nil
}

func (c *Client) postForm(ctx context.Context, endpoint string, data url.Values) error {
	start := time.Now()
	encoded := data.Encode()

	resp, err := c.doRequest(ctx, func() (*http.Request, error) {
		req, err := c.newRequest(ctx, http.MethodPost, endpoint, strings.NewReader(encoded))
		if err != nil {
			return nil, err
		}

		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		return req, nil
	})
	if err != nil {
		err = fmt.Errorf("failed to submit form: %w (check --url and --verify-ssl settings)", err)
		c.logHTTP(http.MethodPost, endpoint, 0, err, time.Since(start))

		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated &&
		resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		err = &HTTPStatusError{StatusCode: resp.StatusCode}
		c.logHTTP(http.MethodPost, endpoint, resp.StatusCode, err, time.Since(start))

		return err
	}

	c.logHTTP(http.MethodPost, endpoint, resp.StatusCode, nil, time.Since(start))

	return nil
}

// postFormRaw submits a form and returns the raw response body.
// Used for endpoints that return binary data (e.g., kubeconfig files).
func (c *Client) postFormRaw(ctx context.Context, endpoint string, data url.Values) ([]byte, error) {
	start := time.Now()
	encoded := data.Encode()

	resp, err := c.doRequest(ctx, func() (*http.Request, error) {
		req, err := c.newRequest(ctx, http.MethodPost, endpoint, strings.NewReader(encoded))
		if err != nil {
			return nil, err
		}

		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		return req, nil
	})
	if err != nil {
		err = fmt.Errorf("failed to submit form: %w (check --url and --verify-ssl settings)", err)
		c.logHTTP(http.MethodPost, endpoint, 0, err, time.Since(start))

		return nil, err
	}
	defer resp.Body.Close()

	body, err := readLimited(resp.Body, MaxResponseSize)
	if err != nil {
		err = fmt.Errorf("failed to read response body: %w", err)
		c.logHTTP(http.MethodPost, endpoint, resp.StatusCode, err, time.Since(start))

		return nil, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err = &HTTPStatusError{StatusCode: resp.StatusCode}
		c.logHTTP(http.MethodPost, endpoint, resp.StatusCode, err, time.Since(start))

		return nil, err
	}

	c.logHTTP(http.MethodPost, endpoint, resp.StatusCode, nil, time.Since(start))

	return body, nil
}

// trackingReader remembers the first non-EOF read error so callers can tell a
// transport failure apart from the response size cap.
type trackingReader struct {
	r   io.Reader
	err error
}

func (t *trackingReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		t.err = err
	}

	return n, err
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	tracked := &trackingReader{r: r}

	data, err := httpx.ReadLimited(tracked, limit)
	if err != nil {
		if tracked.err != nil {
			return nil, tracked.err
		}

		return nil, errResponseTooLarge(limit)
	}

	return data, nil
}

// copyLimited streams at most limit bytes to dst and reports an error when src
// has more. The overflow byte is never written.
func copyLimited(dst io.Writer, src io.Reader, limit int64) error {
	written, err := io.Copy(dst, io.LimitReader(src, limit))
	if err != nil {
		return err
	}

	if written < limit {
		return nil
	}

	var extra [1]byte

	n, err := src.Read(extra[:])
	if n > 0 {
		return errResponseTooLarge(limit)
	}

	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}

	return nil
}

func errResponseTooLarge(limit int64) error {
	return fmt.Errorf("response exceeded %s limit %s",
		humanizeBytes(limit),
		fmt.Sprintf(errHintTruncated, humanizeBytes(limit)))
}

func humanizeBytes(b int64) string {
	switch {
	case b >= 1024*1024:
		return fmt.Sprintf("%dMB", b/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%dKB", b/1024)
	default:
		return fmt.Sprintf("%d bytes", b)
	}
}
