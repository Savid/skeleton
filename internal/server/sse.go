package server

import (
	"errors"
	"net/http"
	"time"
)

// sseWriteTimeout bounds each stream write and flush, so a stalled client
// cannot hold a connection open past shutdownTimeout. Keep it shorter.
const sseWriteTimeout = 5 * time.Second

// ogen flushes the headers and each SSE frame. Bound each write through
// its flush, leaving the connection free to idle between events.
func withStreamDeadlines(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&streamWriter{ResponseWriter: w, rc: http.NewResponseController(w)}, r)
	})
}

type streamWriter struct {
	http.ResponseWriter
	rc        *http.ResponseController
	streaming bool
}

func (w *streamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *streamWriter) WriteHeader(status int) {
	w.streaming = w.Header().Get("Content-Type") == "text/event-stream"
	if w.streaming {
		w.Header().Set("X-Accel-Buffering", "no")
	}

	w.ResponseWriter.WriteHeader(status)
}

func (w *streamWriter) deadline(at time.Time) error {
	err := w.rc.SetWriteDeadline(at)
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}

	return err
}

func (w *streamWriter) Write(p []byte) (int, error) {
	if w.streaming {
		if err := w.deadline(time.Now().Add(sseWriteTimeout)); err != nil {
			return 0, err
		}
	}

	return w.ResponseWriter.Write(p)
}

func (w *streamWriter) FlushError() error {
	if !w.streaming {
		return w.rc.Flush()
	}

	if err := w.deadline(time.Now().Add(sseWriteTimeout)); err != nil {
		return err
	}

	if err := w.rc.Flush(); err != nil {
		return err
	}

	return w.deadline(time.Time{})
}
