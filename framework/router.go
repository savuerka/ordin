package framework

import (
	"log"
	"net/http"
	"net/url"
	"strings"
)

type route struct {
	method      string
	pattern     string
	parts       []string
	handler     HandlerFunc
	middlewares []Middleware
	chain       HandlerFunc
}

// paramCount reports how many segments are dynamic. Lower is more specific.
func (r route) paramCount() int {
	n := 0
	for _, part := range r.parts {
		if isParamPart(part) {
			n++
		}
	}
	return n
}

type routerConfig struct {
	renderer  Renderer
	storage   Storage
	queue     Queue
	cache     Cache
	sftp      FileTransport
	scheduler *Scheduler
	debug     bool
	services  map[string]any
}

type Router struct {
	prefix      string
	routes      *[]route
	middlewares []Middleware
	config      *routerConfig
}

func NewRouter() *Router {
	routes := make([]route, 0)
	return &Router{routes: &routes, config: &routerConfig{}}
}

func (r *Router) Use(middlewares ...Middleware) {
	r.middlewares = append(r.middlewares, middlewares...)
}

// Route returns a fluent route group. Routes added to it are registered on the same router.
func (r *Router) Route(prefix string, middlewares ...Middleware) *Router {
	return &Router{
		prefix:      joinPath(r.prefix, prefix),
		routes:      r.routes,
		middlewares: appendMiddlewares(r.middlewares, middlewares...),
		config:      r.config,
	}
}

// Group keeps the callback style API for backward compatibility.
func (r *Router) Group(prefix string, fn func(*Router), middlewares ...Middleware) {
	fn(r.Route(prefix, middlewares...))
}

func (r *Router) Get(path string, h HandlerFunc, middlewares ...Middleware) {
	r.add(http.MethodGet, path, h, middlewares...)
}

func (r *Router) Post(path string, h HandlerFunc, middlewares ...Middleware) {
	r.add(http.MethodPost, path, h, middlewares...)
}

func (r *Router) Put(path string, h HandlerFunc, middlewares ...Middleware) {
	r.add(http.MethodPut, path, h, middlewares...)
}

func (r *Router) Patch(path string, h HandlerFunc, middlewares ...Middleware) {
	r.add(http.MethodPatch, path, h, middlewares...)
}

func (r *Router) Delete(path string, h HandlerFunc, middlewares ...Middleware) {
	r.add(http.MethodDelete, path, h, middlewares...)
}

// Handle accepts a compact pattern such as "GET /users/{id}".
func (r *Router) Handle(pattern string, h HandlerFunc, middlewares ...Middleware) {
	method, path, ok := strings.Cut(strings.TrimSpace(pattern), " ")
	if !ok {
		r.add(http.MethodGet, pattern, h, middlewares...)
		return
	}
	r.add(strings.ToUpper(strings.TrimSpace(method)), strings.TrimSpace(path), h, middlewares...)
}

func (r *Router) add(method, path string, h HandlerFunc, middlewares ...Middleware) {
	full := joinPath(r.prefix, path)
	mw := appendMiddlewares(r.middlewares, middlewares...)
	*r.routes = append(*r.routes, route{
		method:      method,
		pattern:     full,
		parts:       splitPath(full),
		handler:     h,
		middlewares: mw,
		chain:       chain(h, mw...),
	})
}

func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	tracked := &statusResponseWriter{ResponseWriter: w}

	requestParts := splitRequestPath(req.URL)
	var allowed []string
	best := -1
	bestParams := map[string]string{}
	bestSpecificity := -1

	for i := range *r.routes {
		rt := &(*r.routes)[i]
		params, ok := match(rt.parts, requestParts)
		if !ok {
			continue
		}
		if rt.method != req.Method {
			allowed = appendUnique(allowed, rt.method)
			continue
		}

		// Prefer the most specific route: static segments beat {params}.
		// Registration order breaks ties, so earlier routes win.
		specificity := len(rt.parts) - rt.paramCount()
		if specificity > bestSpecificity {
			best = i
			bestParams = params
			bestSpecificity = specificity
		}
	}

	if best >= 0 {
		rt := &(*r.routes)[best]
		ctx := newContext(tracked, req, bestParams, r.config)
		if err := rt.chain(ctx); err != nil {
			r.handleError(ctx, tracked, err)
		}
		return
	}

	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		_ = writeError(tracked, http.StatusMethodNotAllowed, "method not allowed", r.config.debug, nil)
		return
	}

	http.NotFound(w, req)
}

// handleError writes an error response without leaking internals in production.
func (r *Router) handleError(ctx *Context, w *statusResponseWriter, err error) {
	if w.wroteHeader {
		// The handler already started the response; nothing safe to write.
		log.Printf("ordin: handler error after response started: %v", err)
		return
	}
	log.Printf("ordin: handler error: %s %s: %v", ctx.Request.Method, ctx.Request.URL.Path, err)
	_ = writeError(w, http.StatusInternalServerError, "internal server error", r.config.debug, err)
}

func writeError(w http.ResponseWriter, status int, public string, debug bool, err error) error {
	message := public
	if debug && err != nil {
		message = err.Error()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, writeErr := w.Write([]byte(`{"error":` + quoteJSON(message) + `}`))
	return writeErr
}

func quoteJSON(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func appendUnique(values []string, value string) []string {
	for _, v := range values {
		if v == value {
			return values
		}
	}
	return append(values, value)
}

func appendMiddlewares(base []Middleware, extra ...Middleware) []Middleware {
	middlewares := append([]Middleware{}, base...)
	middlewares = append(middlewares, extra...)
	return middlewares
}

func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return []string{}
	}
	return strings.Split(path, "/")
}

// splitRequestPath splits the escaped URL path and decodes each segment,
// so {id} parameters arrive URL-decoded.
func splitRequestPath(u *url.URL) []string {
	parts := splitPath(u.EscapedPath())
	for i, part := range parts {
		if decoded, err := url.PathUnescape(part); err == nil {
			parts[i] = decoded
		}
	}
	return parts
}

func isParamPart(part string) bool {
	return strings.HasPrefix(part, "{") && strings.HasSuffix(part, "}")
}

func match(patternParts, requestParts []string) (map[string]string, bool) {
	if len(patternParts) != len(requestParts) {
		return nil, false
	}

	params := map[string]string{}
	for i := range patternParts {
		pp, rp := patternParts[i], requestParts[i]
		if isParamPart(pp) {
			params[strings.TrimSuffix(strings.TrimPrefix(pp, "{"), "}")] = rp
			continue
		}
		if pp != rp {
			return nil, false
		}
	}

	return params, true
}

func joinPath(a, b string) string {
	joined := "/" + strings.Trim(strings.TrimRight(a, "/")+"/"+strings.TrimLeft(b, "/"), "/")
	if joined == "/" {
		return "/"
	}
	return strings.ReplaceAll(joined, "//", "/")
}
