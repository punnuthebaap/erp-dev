package httpx

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// One response envelope for the whole API so the generated TypeScript client has
// exactly two shapes to model.

type Envelope struct {
	Data any    `json:"data,omitempty"`
	Meta *Meta  `json:"meta,omitempty"`
	Err  *Error `json:"error,omitempty"`
}

type Meta struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type Error struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
	TraceID string            `json:"trace_id,omitempty"`
}

// APIError is the error type services return; handlers never build HTTP codes.
type APIError struct {
	Status  int
	Code    string
	Message string
	Fields  map[string]string
	// Data carries a machine-readable payload for errors the client is expected
	// to act on rather than just display — the school list behind
	// school_code_required is the first. It lands in the envelope's usual `data`
	// slot, so no new response shape exists for a client to model.
	Data any
}

func (e *APIError) Error() string { return e.Message }

func NewError(status int, code, msg string) *APIError {
	return &APIError{Status: status, Code: code, Message: msg}
}

var (
	ErrUnauthorized = NewError(http.StatusUnauthorized, "unauthorized", "Authentication required")
	ErrForbidden    = NewError(http.StatusForbidden, "forbidden", "You do not have permission to perform this action")
	ErrNotFound     = NewError(http.StatusNotFound, "not_found", "Resource not found")
	ErrConflict     = NewError(http.StatusConflict, "conflict", "Resource already exists")
	ErrInternal     = NewError(http.StatusInternalServerError, "internal_error", "Something went wrong")
)

func Invalid(msg string, fields map[string]string) *APIError {
	return &APIError{Status: http.StatusUnprocessableEntity, Code: "validation_failed", Message: msg, Fields: fields}
}

func OK(c *gin.Context, data any)      { c.JSON(http.StatusOK, Envelope{Data: data}) }
func Created(c *gin.Context, data any) { c.JSON(http.StatusCreated, Envelope{Data: data}) }
func NoContent(c *gin.Context)         { c.Status(http.StatusNoContent) }

func Paginated(c *gin.Context, data any, m Meta) {
	c.JSON(http.StatusOK, Envelope{Data: data, Meta: &m})
}

// Fail normalises any error into the envelope. Unknown errors become a generic
// 500 so internal messages never reach a client.
func Fail(c *gin.Context, err error) {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		apiErr = ErrInternal
		_ = c.Error(err) // recorded by the logging middleware
	}

	c.AbortWithStatusJSON(apiErr.Status, Envelope{Data: apiErr.Data, Err: &Error{
		Code:    apiErr.Code,
		Message: apiErr.Message,
		Fields:  apiErr.Fields,
		TraceID: RequestID(c),
	}})
}
