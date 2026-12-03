package framework

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
)

type Context struct {
	Writer    http.ResponseWriter
	Request   *http.Request
	params    map[string]string
	values    map[string]any
	renderer  Renderer
	storage   Storage
	queue     Queue
	cache     Cache
	sftp      FileTransport
	scheduler *Scheduler
	services  map[string]any
}

func newContext(w http.ResponseWriter, r *http.Request, params map[string]string, config *routerConfig) *Context {
	if params == nil {
		params = map[string]string{}
	}
	return &Context{
		Writer:    w,
		Request:   r,
		params:    params,
		renderer:  config.renderer,
		storage:   config.storage,
		queue:     config.queue,
		cache:     config.cache,
		sftp:      config.sftp,
		scheduler: config.scheduler,
		services:  config.services,
	}
}

func (c *Context) Param(name string) string {
	return c.params[name]
}

// Set stores a request-scoped value. It is the way middleware passes data
// (authenticated user, request id, ...) to handlers.
func (c *Context) Set(key string, value any) {
	if c.values == nil {
		c.values = map[string]any{}
	}
	c.values[key] = value
}

// Get returns a request-scoped value stored via Set.
func (c *Context) Get(key string) (any, bool) {
	if c == nil || c.values == nil {
		return nil, false
	}
	value, ok := c.values[key]
	return value, ok
}

// Value returns a request-scoped value stored via Set or nil.
func (c *Context) Value(key string) any {
	value, _ := c.Get(key)
	return value
}

func (c *Context) Query(name string) string {
	return c.Request.URL.Query().Get(name)
}

func (c *Context) Header(name string) string {
	return c.Request.Header.Get(name)
}

func (c *Context) Status(code int) *Context {
	c.Writer.WriteHeader(code)
	return c
}

// JSON sends a JSON response.
//
// Usage:
//
//	return c.JSON(200, account)
//	return c.JSON(200, account, []string{"password", "token"})
//
// Excluded fields are matched by json tag name first, then by Go struct field name.
func (c *Context) JSON(code int, data any, exclude ...[]string) error {
	payload := data
	if len(exclude) > 0 && len(exclude[0]) > 0 {
		payload = excludeJSONFields(data, exclude[0])
	}

	c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.Writer.WriteHeader(code)
	return json.NewEncoder(c.Writer).Encode(payload)
}

func (c *Context) Text(code int, text string) error {
	c.Writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.Writer.WriteHeader(code)
	_, err := c.Writer.Write([]byte(text))
	return err
}

// DefaultJSONBodyLimit is the maximum request body accepted by BindJSON.
const DefaultJSONBodyLimit int64 = 1 << 20 // 1 MiB

// BindJSON decodes exactly one JSON value with a 1 MiB body limit. Use
// BindJSONLimit for endpoints that intentionally accept a different size.
func (c *Context) BindJSON(dst any) error {
	return c.BindJSONLimit(dst, DefaultJSONBodyLimit)
}

// BindJSONLimit decodes exactly one JSON value and rejects oversized bodies or
// trailing JSON values. maxBytes must be positive.
func (c *Context) BindJSONLimit(dst any, maxBytes int64) error {
	if c.Request.Body == nil {
		return errors.New("request body is empty")
	}
	if dst == nil {
		return errors.New("JSON destination is nil")
	}
	if maxBytes <= 0 {
		return errors.New("JSON body limit must be positive")
	}

	body := http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	defer body.Close()
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain a single JSON value")
		}
		return fmt.Errorf("decode trailing JSON data: %w", err)
	}
	return nil
}

func excludeJSONFields(data any, fields []string) any {
	excluded := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		excluded[field] = struct{}{}
	}
	return filterValue(reflect.ValueOf(data), excluded)
}

func filterValue(value reflect.Value, excluded map[string]struct{}) any {
	if !value.IsValid() {
		return nil
	}

	for value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}

	switch value.Kind() {
	case reflect.Struct:
		return filterStruct(value, excluded)
	case reflect.Slice, reflect.Array:
		items := make([]any, 0, value.Len())
		for i := 0; i < value.Len(); i++ {
			items = append(items, filterValue(value.Index(i), excluded))
		}
		return items
	case reflect.Map:
		return filterMap(value, excluded)
	default:
		return value.Interface()
	}
}

func filterStruct(value reflect.Value, excluded map[string]struct{}) map[string]any {
	result := make(map[string]any)
	valueType := value.Type()

	for i := 0; i < value.NumField(); i++ {
		field := valueType.Field(i)
		fieldValue := value.Field(i)

		// Skip unexported fields.
		if field.PkgPath != "" {
			continue
		}

		jsonName := jsonFieldName(field)
		if jsonName == "-" {
			continue
		}
		if jsonName == "" {
			jsonName = field.Name
		}

		if _, exists := excluded[jsonName]; exists {
			continue
		}
		if _, exists := excluded[field.Name]; exists {
			continue
		}

		result[jsonName] = filterValue(fieldValue, excluded)
	}

	return result
}

func filterMap(value reflect.Value, excluded map[string]struct{}) any {
	if value.Type().Key().Kind() != reflect.String {
		return value.Interface()
	}

	result := make(map[string]any, value.Len())
	iter := value.MapRange()
	for iter.Next() {
		key := iter.Key().String()
		if _, exists := excluded[key]; exists {
			continue
		}
		result[key] = filterValue(iter.Value(), excluded)
	}
	return result
}

func jsonFieldName(field reflect.StructField) string {
	tag := field.Tag.Get("json")
	if tag == "" {
		return ""
	}
	parts := strings.Split(tag, ",")
	return parts[0]
}
