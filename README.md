# ello-golang-httpclient

Common packages for outgoing HTTP client concerns.

## transport

Provides a logging `http.RoundTripper` that wraps an existing transport and
emits structured `slog` log entries for outgoing HTTP requests and their
responses.

### Usage

```go
httpClient := &http.Client{
    Transport: transport.NewRoundTripLogger(
        http.DefaultTransport,
        logger,
    ),
}
```

By default, a single log entry is emitted once the response is received,
containing the request method, URL, host, path, response status code, status
code group, duration, and whether a client error occurred.

### Options

#### `WithRequestLogging()`

Enables an additional log entry emitted before the request is sent. Useful for
debugging hanging or unresponsive requests. Disabled by default.

```go
transport.NewRoundTripLogger(inner, logger, transport.WithRequestLogging())
```

#### `WithLogLevel(level slog.Level)`

Sets the log level for all log entries. Defaults to `slog.LevelInfo`.

```go
transport.NewRoundTripLogger(inner, logger, transport.WithLogLevel(slog.LevelDebug))
```

#### `WithStartedLogMessage(msg string)`

Overrides the message used for the request started log entry.
Defaults to `"External HTTP request started"`.

```go
transport.NewRoundTripLogger(inner, logger, transport.WithStartedLogMessage("Sending request"))
```

#### `WithCompletedLogMessage(msg string)`

Overrides the message used for the request completed log entry.
Defaults to `"External HTTP request completed"`.

```go
transport.NewRoundTripLogger(inner, logger, transport.WithCompletedLogMessage("Request complete"))
```

#### `WithRedactedQueryParams(params ...string)`

Appends additional query parameter keys to the default blocklist. Values for
blocked keys are replaced with `REDACTED` in log output.

The following keys are redacted by default:
`token`, `api_key`, `apikey`, `key`, `secret`, `password`, `passwd`, `auth`,
`access_token`, `refresh_token`.

```go
transport.NewRoundTripLogger(inner, logger, transport.WithRedactedQueryParams("my_custom_secret"))
```

### Skipping logging per request

To suppress all log entries for a specific request, add the skip signal to its
context using `SkipLogging`. This is useful for particularly frequent requests,
or requests containing sensitive information that should not appear in logs
under any circumstances.

```go
ctx := transport.SkipLogging(r.Context())
req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
httpClient.Do(req)
```

### Log attributes

Log entries use OTel-aligned attribute names for consistency with tracing.

**`http.request` group** (present in both log entries):

| Key              | Description                                    |
|------------------|------------------------------------------------|
| `id`             | A unique ID correlating the started and completed entries for a single request |
| `method`         | HTTP method (e.g. `GET`)                       |
| `url.full`       | Full URL with sensitive query params redacted  |
| `url.path`       | URL path only                                  |
| `server.address` | Host and port                                  |

**`http.response` group** (present in the completed entry only):

| Key                 | Description                                          |
|---------------------|------------------------------------------------------|
| `id`                | Matches the `id` from the `http.request` group       |
| `status_code`       | HTTP status code (e.g. `200`)                        |
| `status_code_group` | Status code group (e.g. `2xx`)                       |
| `duration`          | Time taken from request dispatch to response receipt |
| `client_err`        | `true` if the transport returned an error            |