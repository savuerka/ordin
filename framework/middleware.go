package framework

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// RequestIDKey is the context key under which the request id is stored.
const RequestIDKey = "request_id"

// RequestID assigns a request id to every request: it reuses an incoming
// X-Request-ID header or generates a random one, stores it in the context
// (Context.Value(RequestIDKey)) and echoes it in the response header.
func RequestID() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			id := strings.TrimSpace(c.Header("X-Request-ID"))
			if id == "" || len(id) > 128 {
				id = newRequestID()
			}
			c.Set(RequestIDKey, id)
			c.Writer.Header().Set("X-Request-ID", id)
			return next(c)
		}
	}
}

func newRequestID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "req-unknown"
	}
	return hex.EncodeToString(buf)
}

// RequestIDFrom returns the request id stored by the RequestID middleware.
func RequestIDFrom(c *Context) string {
	id, _ := c.Value(RequestIDKey).(string)
	return id
}

type HandlerFunc func(*Context) error

type Middleware func(HandlerFunc) HandlerFunc

func chain(h HandlerFunc, middlewares ...Middleware) HandlerFunc {
	for i := len(middlewares) - 1; i >= 0; i-- {
		h = middlewares[i](h)
	}
	return h
}

// Logger logs every request through log/slog with method, path, status,
// duration and request id (when the RequestID middleware ran before it).
func Logger() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			started := time.Now()
			writer := &statusResponseWriter{ResponseWriter: c.Writer}
			c.Writer = writer
			err := next(c)
			statusCode := writer.statusCode()
			if err != nil && !writer.wroteHeader {
				statusCode = http.StatusInternalServerError
			}

			attrs := []any{
				"method", c.Request.Method,
				"path", c.Request.URL.Path,
				"status", statusCode,
				"duration", time.Since(started).String(),
				"remote", c.Request.RemoteAddr,
			}
			if id := RequestIDFrom(c); id != "" {
				attrs = append(attrs, "request_id", id)
			}
			if err != nil {
				attrs = append(attrs, "error", err.Error())
				slog.Error("request", attrs...)
			} else {
				slog.Info("request", attrs...)
			}
			return err
		}
	}
}

type statusResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusResponseWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Flush implements http.Flusher so streaming responses (SSE) keep working
// through the tracking writer.
func (w *statusResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *statusResponseWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// Recover converts panics into a 500 internal_error envelope and logs the
// panic value with a stack trace and the request id. It is enabled by
// default in New(); disable with WithoutRecover().
func Recover() Middleware {
	return func(next HandlerFunc) HandlerFunc {
		return func(c *Context) (err error) {
			defer func() {
				if r := recover(); r != nil {
					if r == http.ErrAbortHandler {
						panic(r)
					}
					attrs := []any{
						"panic", fmt.Sprint(r),
						"method", c.Request.Method,
						"path", c.Request.URL.Path,
						"stack", string(debug.Stack()),
					}
					if id := RequestIDFrom(c); id != "" {
						attrs = append(attrs, "request_id", id)
					}
					slog.Error("panic recovered", attrs...)
					err = c.respondError(Public("internal server error", CodeInternal))
				}
			}()
			return next(c)
		}
	}
}
