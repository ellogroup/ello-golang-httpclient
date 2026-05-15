package logging

import (
	"context"
	"fmt"
	"github.com/ellogroup/ello-golang-clock/clock"
	"github.com/google/uuid"
	"log/slog"
	"net/http"
	"net/url"
)

// defaultRedactedParams is the default set of query parameter keys whose values
// will be replaced with [redactedValue] in log output.
var defaultRedactedParams = []string{
	"token",
	"api_key",
	"apikey",
	"key",
	"secret",
	"password",
	"passwd",
	"auth",
	"access_token",
	"refresh_token",
}

const redactedValue = "REDACTED"

// contextKey is an unexported type for context keys in this package, preventing
// collisions with keys defined in other packages.
type contextKey struct{}

// SkipLogging returns a new context that instructs the round tripper to skip
// all log entries for any request made with that context. This is useful for
// requests that are either too frequent to be worth logging, or that contain
// sensitive information that should not appear in logs.
func SkipLogging(ctx context.Context) context.Context {
	return context.WithValue(ctx, contextKey{}, true)
}

// shouldSkip reports whether logging should be skipped for the given context.
func shouldSkip(ctx context.Context) bool {
	v, _ := ctx.Value(contextKey{}).(bool)
	return v
}

// roundTripLogger is an http.RoundTripper that logs outgoing HTTP requests and
// their responses.
type roundTripLogger struct {
	inner          http.RoundTripper
	logger         *slog.Logger
	clock          clock.Clock
	uuid           func() string
	logLevel       slog.Level
	startedMsg     string
	completedMsg   string
	logRequests    bool
	redactedParams map[string]struct{}
}

// NewRoundTripLogger returns a new http.RoundTripper that wraps inner and logs
// outgoing HTTP requests and their responses using logger. The behaviour of the
// logger can be customised using the provided Option functions.
func NewRoundTripLogger(inner http.RoundTripper, logger *slog.Logger, opts ...Option) http.RoundTripper {
	r := &roundTripLogger{
		inner:        inner,
		logger:       logger,
		clock:        clock.NewSystem(),
		uuid:         uuid.NewString,
		logLevel:     slog.LevelInfo,
		startedMsg:   "External HTTP request started",
		completedMsg: "External HTTP request completed",
		logRequests:  false,
	}

	r.redactedParams = make(map[string]struct{}, len(defaultRedactedParams))
	for _, p := range defaultRedactedParams {
		r.redactedParams[p] = struct{}{}
	}

	for _, opt := range opts {
		opt(r)
	}

	return r
}

// NewRoundTripLoggerWithClock is identical to [NewRoundTripLogger] but accepts
// an explicit [clock.Clock], allowing callers to control time in tests.
func NewRoundTripLoggerWithClock(inner http.RoundTripper, logger *slog.Logger, c clock.Clock, opts ...Option) http.RoundTripper {
	r := NewRoundTripLogger(inner, logger, opts...).(*roundTripLogger)
	r.clock = c
	return r
}

// RoundTrip executes the HTTP request, logging its details before sending
// (if request logging is enabled) and logging the result once a response is
// received. The log entries are skipped entirely if the request context was
// created with [SkipLogging].
func (r *roundTripLogger) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()

	if shouldSkip(ctx) {
		return r.inner.RoundTrip(req)
	}

	id := r.uuid()
	start := r.clock.Now()

	requestAttrs := slog.Group(
		"http.request",
		slog.String("id", id),
		slog.String("method", req.Method),
		slog.String("url.full", r.sanitiseURL(req.URL)),
		slog.String("url.path", req.URL.Path),
		slog.String("server.address", req.URL.Host),
	)

	if r.logRequests {
		r.logger.LogAttrs(ctx, r.logLevel, r.startedMsg, requestAttrs)
	}

	resp, err := r.inner.RoundTrip(req)

	responseAttrs := []any{
		slog.String("id", id),
		slog.Bool("client_err", err != nil),
		slog.Duration("duration", r.clock.Since(start)),
	}

	if resp != nil {
		responseAttrs = append(
			responseAttrs,
			slog.Int("status_code", resp.StatusCode),
			slog.String("status_code_group", fmt.Sprintf("%dxx", resp.StatusCode/100)),
		)
	}

	r.logger.LogAttrs(
		ctx,
		r.logLevel,
		r.completedMsg,
		requestAttrs,
		slog.Group("http.response", responseAttrs...),
	)

	return resp, err
}

// sanitiseURL returns the string representation of u with any sensitive query
// parameter values replaced with [redactedValue].
func (r *roundTripLogger) sanitiseURL(u *url.URL) string {
	if len(u.RawQuery) == 0 {
		return u.String()
	}

	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		// If we cannot parse the query string, omit it entirely rather than
		// risk leaking sensitive values.
		sanitised := *u
		sanitised.RawQuery = ""
		return sanitised.String()
	}

	for key := range params {
		if _, blocked := r.redactedParams[key]; blocked {
			params.Set(key, redactedValue)
		}
	}

	sanitised := *u
	sanitised.RawQuery = params.Encode()

	return sanitised.String()
}
