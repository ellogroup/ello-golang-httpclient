package logging

import "log/slog"

// Option is a functional option for configuring a [roundTripLogger].
type Option func(*roundTripLogger)

// WithRequestLogging enables logging of outgoing HTTP requests before they are
// sent. This is disabled by default; only the completed log entry is emitted.
// Enabling this is useful for debugging, for example to identify requests that
// are hanging or never receiving a response.
func WithRequestLogging() Option {
	return func(r *roundTripLogger) {
		r.logRequests = true
	}
}

// WithLogLevel sets the log level for all log entries emitted by the round
// tripper. Defaults to [slog.LevelInfo].
func WithLogLevel(level slog.Level) Option {
	return func(r *roundTripLogger) {
		r.logLevel = level
	}
}

// WithStartedLogMessage sets the message used for the request started log
// entry. Defaults to "External HTTP request started".
func WithStartedLogMessage(msg string) Option {
	return func(r *roundTripLogger) {
		r.startedMsg = msg
	}
}

// WithCompletedLogMessage sets the message used for the request completed log
// entry. Defaults to "External HTTP request completed".
func WithCompletedLogMessage(msg string) Option {
	return func(r *roundTripLogger) {
		r.completedMsg = msg
	}
}

// WithRedactedQueryParams appends the provided query parameter keys to the
// default blocklist of sensitive parameters. Values for these keys will be
// replaced with "REDACTED" in log output. The default blocklist covers common
// sensitive parameter names such as "token", "api_key", and "password".
func WithRedactedQueryParams(params ...string) Option {
	return func(r *roundTripLogger) {
		for _, p := range params {
			r.redactedParams[p] = struct{}{}
		}
	}
}
