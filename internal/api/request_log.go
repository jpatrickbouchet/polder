package api

import (
	"log/slog"
	"net/http"
	"time"
)

// answeredRequestLogMessage is the message of the log line of a request.
const answeredRequestLogMessage = "polder-server answered a request"

// newRequestLogMiddleware returns the middleware that writes one log line per request. It
// passes each request to next. When next has answered, it writes the line: the method
// and the path of the request, the status code of the answer, and the time that the
// answer took.
func newRequestLogMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startTime := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(recorder, r)

		// A status code from 500 up is a failure of polder-server or of the cluster.
		level := slog.LevelInfo
		if recorder.statusCode >= http.StatusInternalServerError {
			level = slog.LevelError
		}
		logger.Log(r.Context(), level, answeredRequestLogMessage,
			"http.request.method", r.Method,
			// Security: the line holds the path without the query string, where a
			// client may put a secret. The caller chooses the path, and the JSON form
			// of a line escapes it, so a path that holds a line break cannot forge a
			// log line (log injection).
			"url.path", r.URL.Path,
			"http.response.status_code", recorder.statusCode,
			"duration_seconds", time.Since(startTime).Seconds(),
		)
	})
}

// A statusRecorder is the http.ResponseWriter that the middleware of the request log
// gives to the next handler. It keeps the status code of the answer.
type statusRecorder struct {
	http.ResponseWriter
	// statusCode is the status code of the answer. It is 200 when the handler sets none.
	statusCode int
}

// WriteHeader keeps statusCode, and then sends it.
func (s *statusRecorder) WriteHeader(statusCode int) {
	s.statusCode = statusCode
	s.ResponseWriter.WriteHeader(statusCode)
}

// Unwrap returns the http.ResponseWriter that the recorder wraps. A handler reaches it
// through an http.ResponseController, to send a part of its answer at once.
func (s *statusRecorder) Unwrap() http.ResponseWriter {
	return s.ResponseWriter
}
