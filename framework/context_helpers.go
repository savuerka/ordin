package framework

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
)

// Ctx returns the request context.
func (c *Context) Ctx() context.Context {
	return c.Request.Context()
}

// ParamInt reads a route parameter and converts it to int.
func (c *Context) ParamInt(name string) (int, error) {
	return strconv.Atoi(c.Param(name))
}

func (c *Context) OK(data any) error {
	return c.JSON(http.StatusOK, data)
}

func (c *Context) Created(data any) error {
	return c.JSON(http.StatusCreated, data)
}

func (c *Context) NoContent() error {
	c.Writer.WriteHeader(http.StatusNoContent)
	return nil
}

// Error responds with a normalized error envelope. Rules:
//   - *HTTPError is used as given (public message + code + details)
//   - *ValidationError becomes 422 with a fields map
//   - any other error is internal: the client gets a generic
//     "internal server error", the cause goes to the log
func (c *Context) Error(err error) error {
	if err == nil {
		return nil
	}
	return c.respondError(normalizeError(err))
}

// respondError writes the error envelope and logs internal causes.
func (c *Context) respondError(httpErr *HTTPError) error {
	if httpErr.Err != nil {
		attrs := []any{
			"error", httpErr.Err.Error(),
			"code", string(httpErr.Code),
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
		}
		if id := RequestIDFrom(c); id != "" {
			attrs = append(attrs, "request_id", id)
		}
		if len(httpErr.stack) > 0 {
			attrs = append(attrs, "stack", string(httpErr.stack))
		}
		slog.Error("request failed", attrs...)
	}

	if tracked, ok := c.Writer.(*statusResponseWriter); ok && tracked.wroteHeader {
		return nil // response already started; nothing safe to write
	}

	payload := errorPayload(httpErr, RequestIDFrom(c))
	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.Writer.WriteHeader(httpErr.Status)
	return json.NewEncoder(c.Writer).Encode(payload)
}

// respondTyped implements the short helpers: strings are always public
// errors with the given code; errors are normalized by type.
func (c *Context) respondTyped(value any, code ErrorCode) error {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		return c.respondError(Public(v, code))
	case error:
		return c.Error(v)
	default:
		return c.respondError(Public(fmt.Sprint(v), code))
	}
}

// BadRequest responds 400 bad_request. Accepts a public message string or an
// error (normalized: *HTTPError as-is, validation → 422, other → internal).
func (c *Context) BadRequest(value any) error {
	return c.respondTyped(value, CodeBadRequest)
}

// Unauthorized responds 401 unauthorized.
func (c *Context) Unauthorized(value any) error {
	return c.respondTyped(value, CodeUnauthorized)
}

// Forbidden responds 403 forbidden.
func (c *Context) Forbidden(value any) error {
	return c.respondTyped(value, CodeForbidden)
}

// NotFound responds 404 not_found.
func (c *Context) NotFound(value any) error {
	return c.respondTyped(value, CodeNotFound)
}

// Conflict responds 409 conflict.
func (c *Context) Conflict(value any) error {
	return c.respondTyped(value, CodeConflict)
}

// UnprocessableEntity responds 422 unprocessable_entity.
func (c *Context) UnprocessableEntity(value any) error {
	return c.respondTyped(value, CodeUnprocessableEntity)
}

// TooManyRequests responds 429 too_many_requests.
func (c *Context) TooManyRequests(value any) error {
	return c.respondTyped(value, CodeTooManyRequests)
}

// Storage returns the configured object storage service.
func (c *Context) Storage() Storage {
	return c.storage
}

// MustStorage returns the configured object storage service or panics.
func (c *Context) MustStorage() Storage {
	if c.storage == nil {
		panic(storageNotConfiguredError())
	}
	return c.storage
}

// Queue returns the configured queue service.
func (c *Context) Queue() Queue {
	return c.queue
}

// MustQueue returns the configured queue service or panics.
func (c *Context) MustQueue() Queue {
	if c.queue == nil {
		panic("queue is not configured")
	}
	return c.queue
}

// Cache returns the configured cache service.
func (c *Context) Cache() Cache {
	return c.cache
}

// MustCache returns the configured cache service or panics.
func (c *Context) MustCache() Cache {
	if c.cache == nil {
		panic("cache is not configured")
	}
	return c.cache
}

// Redis returns the configured Redis-backed cache service when available.
func (c *Context) Redis() *RedisCache {
	cache, _ := c.cache.(*RedisCache)
	return cache
}

// MustRedis returns the configured Redis-backed cache service or panics.
func (c *Context) MustRedis() *RedisCache {
	cache := c.Redis()
	if cache == nil {
		panic("redis cache is not configured")
	}
	return cache
}

// SFTP returns the configured file transport service.
func (c *Context) SFTP() FileTransport {
	return c.sftp
}

// MustSFTP returns the configured file transport service or panics.
func (c *Context) MustSFTP() FileTransport {
	if c.sftp == nil {
		panic("sftp transport is not configured")
	}
	return c.sftp
}

// Scheduler returns the configured in-process scheduler.
func (c *Context) Scheduler() *Scheduler {
	return c.scheduler
}

// MustScheduler returns the configured scheduler or panics.
func (c *Context) MustScheduler() *Scheduler {
	if c.scheduler == nil {
		panic("scheduler is not configured")
	}
	return c.scheduler
}

// Service returns a named service registered via WithService, or nil.
func (c *Context) Service(key string) any {
	if c == nil || c.services == nil {
		return nil
	}
	return c.services[key]
}

// View renders a configured HTML view with HTTP 200.
func (c *Context) View(name string, data any) error {
	return c.ViewStatus(http.StatusOK, name, data)
}

// ViewStatus renders a configured HTML view with a custom HTTP status.
func (c *Context) ViewStatus(code int, name string, data any) error {
	if c.renderer == nil {
		return c.Error(Internal(errors.New("view renderer is not configured")))
	}
	return c.renderer.Render(c.Writer, code, name, data)
}

// Bind decodes JSON body into T and returns the value.
func Bind[T any](c *Context) (T, error) {
	var value T
	err := c.BindJSON(&value)
	return value, err
}
