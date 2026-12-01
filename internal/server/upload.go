package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// uploadReadDeadline is how long an upload (build context, image import)
// may take. The server's ReadTimeout (30 s) would cut it off otherwise.
const uploadReadDeadline = time.Hour

// extendReadDeadline moves the request's read deadline d from now. Call it
// only inside a handler, i.e. after the session and CSRF checks passed, so
// unauthenticated clients never get the longer deadline.
func extendReadDeadline(w http.ResponseWriter, d time.Duration) error {
	return http.NewResponseController(w).SetReadDeadline(time.Now().Add(d))
}

// uploadBody prepares r.Body for a large streamed upload: the read deadline
// is extended to uploadReadDeadline and the body is capped at the
// upload_limit_mb setting. Reading past the cap fails with an error for
// which isTooLarge is true; answer it with writeTooLarge (413).
func (s *server) uploadBody(w http.ResponseWriter, r *http.Request) io.ReadCloser {
	if err := extendReadDeadline(w, uploadReadDeadline); err != nil {
		s.Logger.Warn("extend upload read deadline", "err", err)
	}
	return http.MaxBytesReader(w, r.Body, s.settings().UploadLimitBytes())
}

// isTooLarge reports whether err comes from a body cap (http.MaxBytesReader).
func isTooLarge(err error) bool {
	var e *http.MaxBytesError
	return errors.As(err, &e)
}

// writeTooLarge writes 413 {"error":"upload larger than N MB"} with the
// current upload limit.
func (s *server) writeTooLarge(w http.ResponseWriter) {
	writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("upload larger than %d MB", s.settings().UploadLimitMB))
}
