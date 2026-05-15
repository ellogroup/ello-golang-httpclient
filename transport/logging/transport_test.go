package logging

import (
	"context"
	"errors"
	"fmt"
	"github.com/ellogroup/ello-golang-clock/clock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"log/slog"
	"net/http"
	"net/url"
	"testing"
	"time"
)

type mockSlogHandler struct {
	mock.Mock
}

func (m *mockSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return m.Called(ctx, level).Bool(0)
}

func (m *mockSlogHandler) Handle(ctx context.Context, r slog.Record) error {
	return m.Called(ctx, r).Error(0)
}

func (m *mockSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return m.Called(attrs).Get(0).(slog.Handler)
}

func (m *mockSlogHandler) WithGroup(name string) slog.Handler {
	return m.Called(name).Get(0).(slog.Handler)
}

type mockRoundTripper struct {
	mock.Mock
}

func (m *mockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	args := m.Called(req)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*http.Response), args.Error(1)
}

const testID = "test-request-id"

func newTestLogger(inner http.RoundTripper, logger *slog.Logger, c clock.Clock, opts ...Option) *roundTripLogger {
	r := NewRoundTripLogger(inner, logger, opts...).(*roundTripLogger)
	r.clock = c
	r.uuid = func() string { return testID }
	return r
}

func matchRecord(msg string, level slog.Level, attrs []slog.Attr) func(slog.Record) bool {
	return func(r slog.Record) bool {
		if r.Message != msg || r.Level != level {
			return false
		}
		var got []slog.Attr
		r.Attrs(func(a slog.Attr) bool {
			got = append(got, a)
			return true
		})
		return assert.ObjectsAreEqual(got, attrs)
	}
}

func requestGroup(method, urlFull, urlPath, host string) slog.Attr {
	return slog.Group("http.request",
		slog.String("id", testID),
		slog.String("method", method),
		slog.String("url.full", urlFull),
		slog.String("url.path", urlPath),
		slog.String("server.address", host),
	)
}

func responseGroup(clientErr bool, duration time.Duration, statusCode int, hasStatus bool) slog.Attr {
	attrs := []any{
		slog.String("id", testID),
		slog.Bool("client_err", clientErr),
		slog.Duration("duration", duration),
	}
	if hasStatus {
		attrs = append(attrs,
			slog.Int("status_code", statusCode),
			slog.String("status_code_group", fmt.Sprintf("%dxx", statusCode/100)),
		)
	}
	return slog.Group("http.response", attrs...)
}

func Test_shouldSkip(t *testing.T) {
	type args struct {
		ctx context.Context
	}
	type testCase struct {
		name string
		args args
		want bool
	}
	tests := []testCase{
		{
			name: "context without skip signal, returns false",
			args: args{ctx: context.Background()},
			want: false,
		},
		{
			name: "context with skip signal set by SkipLogging, returns true",
			args: args{ctx: SkipLogging(context.Background())},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, shouldSkip(tt.args.ctx), "shouldSkip(%v)", tt.args.ctx)
		})
	}
}

func TestSkipLogging(t *testing.T) {
	ctx := context.Background()
	got := SkipLogging(ctx)
	assert.True(t, shouldSkip(got), "shouldSkip(SkipLogging(ctx)) should return true")
	assert.False(t, shouldSkip(ctx), "SkipLogging should not mutate the original context")
}

func Test_roundTripLogger_sanitiseURL(t *testing.T) {
	makeLogger := func(extra ...string) *roundTripLogger {
		r := &roundTripLogger{redactedParams: make(map[string]struct{})}
		for _, p := range append(defaultRedactedParams, extra...) {
			r.redactedParams[p] = struct{}{}
		}
		return r
	}

	type args struct {
		u *url.URL
	}
	type testCase struct {
		name string
		sut  *roundTripLogger
		args args
		want string
	}
	tests := []testCase{
		{
			name: "url has no query string, returns url unchanged",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path"}},
			want: "https://example.com/path",
		},
		{
			name: "url has query string with no sensitive params, returns url with query intact",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "baz=qux&foo=bar"}},
			want: "https://example.com/path?baz=qux&foo=bar",
		},
		{
			name: "url has default redacted param token, returns url with value replaced",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "token=abc123"}},
			want: "https://example.com/path?token=REDACTED",
		},
		{
			name: "url has default redacted param api_key, returns url with value replaced",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "api_key=secret"}},
			want: "https://example.com/path?api_key=REDACTED",
		},
		{
			name: "url has default redacted param password, returns url with value replaced",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "password=hunter2"}},
			want: "https://example.com/path?password=REDACTED",
		},
		{
			name: "url has mix of redacted and clean params, only sensitive values replaced",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "foo=bar&token=abc"}},
			want: "https://example.com/path?foo=bar&token=REDACTED",
		},
		{
			name: "url has custom redacted param, returns url with custom value replaced",
			sut:  makeLogger("my_secret"),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "my_secret=value"}},
			want: "https://example.com/path?my_secret=REDACTED",
		},
		{
			name: "url has unparseable query string, returns url without query string",
			sut:  makeLogger(),
			args: args{u: &url.URL{Scheme: "https", Host: "example.com", Path: "/path", RawQuery: "%zzz"}},
			want: "https://example.com/path",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(t, tt.want, tt.sut.sanitiseURL(tt.args.u), "sanitiseURL(%v)", tt.args.u)
		})
	}
}

func Test_roundTripLogger_RoundTrip(t *testing.T) {
	now := time.Date(2025, 1, 2, 3, 4, 5, 6, time.UTC)
	errTransport := errors.New("transport error")

	defaultReq := func() *http.Request {
		return &http.Request{
			Method: http.MethodGet,
			URL:    &url.URL{Scheme: "https", Host: "example.com", Path: "/test"},
		}
	}

	type args struct {
		req *http.Request
	}
	type mockOpts struct {
		inner   func(m *mockRoundTripper)
		handler func(m *mockSlogHandler)
	}
	type testCase struct {
		name     string
		opts     []Option
		args     args
		mockOpts mockOpts
		want     *http.Response
		wantErr  assert.ErrorAssertionFunc
	}
	tests := []testCase{
		{
			name: "no request logging, only emits completed log entry",
			args: args{req: defaultReq()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
							responseGroup(false, 0, 200, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
		{
			name: "request logging enabled, emits started and completed log entries",
			opts: []Option{WithRequestLogging()},
			args: args{req: defaultReq()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 201}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request started",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
						},
					))).Return(nil)
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
							responseGroup(false, 0, 201, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 201},
			wantErr: assert.NoError,
		},
		{
			name: "skip logging context, emits no log entries and still executes request",
			args: args{req: func() *http.Request {
				req, _ := http.NewRequestWithContext(
					SkipLogging(context.Background()),
					http.MethodGet,
					"https://example.com/test",
					nil,
				)
				return req
			}()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
		{
			name: "inner transport returns error, completed entry has client_err true and no status_code",
			args: args{req: defaultReq()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return((*http.Response)(nil), errTransport)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
							responseGroup(true, 0, 0, false),
						},
					))).Return(nil)
				},
			},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "custom log level, log entries use that level",
			opts: []Option{WithLogLevel(slog.LevelDebug)},
			args: args{req: defaultReq()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelDebug,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
							responseGroup(false, 0, 200, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
		{
			name: "custom started message, started entry uses custom message",
			opts: []Option{WithRequestLogging(), WithStartedLogMessage("req started")},
			args: args{req: defaultReq()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"req started",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
						},
					))).Return(nil)
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
							responseGroup(false, 0, 200, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
		{
			name: "custom completed message, completed entry uses custom message",
			opts: []Option{WithCompletedLogMessage("req done")},
			args: args{req: defaultReq()},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"req done",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test", "/test", "example.com"),
							responseGroup(false, 0, 200, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
		{
			name: "url has default redacted param token, completed entry url has value redacted",
			args: args{req: &http.Request{
				Method: http.MethodGet,
				URL:    &url.URL{Scheme: "https", Host: "example.com", Path: "/test", RawQuery: "token=mysecret"},
			}},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test?token=REDACTED", "/test", "example.com"),
							responseGroup(false, 0, 200, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
		{
			name: "url has custom redacted param, completed entry url has value redacted",
			opts: []Option{WithRedactedQueryParams("my_param")},
			args: args{req: &http.Request{
				Method: http.MethodGet,
				URL:    &url.URL{Scheme: "https", Host: "example.com", Path: "/test", RawQuery: "my_param=secret"},
			}},
			mockOpts: mockOpts{
				inner: func(m *mockRoundTripper) {
					m.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)
				},
				handler: func(m *mockSlogHandler) {
					m.On("Handle", mock.Anything, mock.MatchedBy(matchRecord(
						"External HTTP request completed",
						slog.LevelInfo,
						[]slog.Attr{
							requestGroup("GET", "https://example.com/test?my_param=REDACTED", "/test", "example.com"),
							responseGroup(false, 0, 200, true),
						},
					))).Return(nil)
				},
			},
			want:    &http.Response{StatusCode: 200},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mInner := new(mockRoundTripper)
			if tt.mockOpts.inner != nil {
				tt.mockOpts.inner(mInner)
			}

			mHandler := new(mockSlogHandler)
			mHandler.On("Enabled", mock.Anything, mock.Anything).Return(true).Maybe()
			if tt.mockOpts.handler != nil {
				tt.mockOpts.handler(mHandler)
			}

			sut := newTestLogger(mInner, slog.New(mHandler), clock.NewFixed(now), tt.opts...)
			got, err := sut.RoundTrip(tt.args.req)

			if !tt.wantErr(t, err, "RoundTrip(%v)", tt.args.req) {
				return
			}
			assert.Equalf(t, tt.want, got, "RoundTrip(%v)", tt.args.req)

			mHandler.AssertExpectations(t)
			mInner.AssertExpectations(t)
		})
	}
}

func TestNewRoundTripLogger_defaultsNotMutatedByOptions(t *testing.T) {
	now := time.Date(2025, 1, 2, 3, 4, 5, 6, time.UTC)

	// Create a logger with a custom option to attempt mutation of any shared state.
	_ = NewRoundTripLogger(new(mockRoundTripper), slog.New(new(mockSlogHandler)),
		WithStartedLogMessage("custom started msg"))

	mInner := new(mockRoundTripper)
	mInner.On("RoundTrip", mock.Anything).Return(&http.Response{StatusCode: 200}, nil)

	mHandler := new(mockSlogHandler)
	mHandler.On("Enabled", mock.Anything, mock.Anything).Return(true).Maybe()
	mHandler.On("Handle", mock.Anything, mock.MatchedBy(func(r slog.Record) bool {
		return r.Message == "External HTTP request completed" && r.Level == slog.LevelInfo
	})).Return(nil)

	sut := newTestLogger(mInner, slog.New(mHandler), clock.NewFixed(now))
	req, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	_, _ = sut.RoundTrip(req)

	mHandler.AssertExpectations(t)
}
