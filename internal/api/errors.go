package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"git.rjm.ie/rjmurg/trackengine/internal/irishrail"
)

// httpError carries the HTTP status it should be reported with
type httpError struct {
	status  int
	message string
}

func (e *httpError) Error() string {
	return e.message
}

func notFound(message string) error {
	return &httpError{http.StatusNotFound, message}
}

func badRequest(message string) error {
	return &httpError{http.StatusBadRequest, message}
}

type errorBody struct {
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	// The client has gone, so there's nobody to answer
	if errors.Is(err, context.Canceled) {
		return
	}

	status, message := http.StatusInternalServerError, "Internal server error"

	var known *httpError
	var upstream *irishrail.UpstreamError
	switch {
	case errors.As(err, &known):
		status, message = known.status, known.message
	case errors.As(err, &upstream):
		status, message = upstream.Status, upstream.Message
	}

	if status >= http.StatusInternalServerError {
		slog.Error("request failed", "method", r.Method, "url", r.URL.String(), "status", status, "error", err)
	}
	writeJSON(w, status, errorBody{message, status})
}
