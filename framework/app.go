package framework

import (
	"context"
	"errors"
	"html/template"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Option configures an App during creation.
type Option func(*App)

type App struct {
	*Router
	closers         []io.Closer
	shutdownTimeout time.Duration
	noRecover       bool
}

// New creates an App. Panic recovery is enabled by default; disable it with
// WithoutRecover().
func New(options ...Option) *App {
	app := &App{Router: NewRouter(), shutdownTimeout: 10 * time.Second}
	for _, option := range options {
		if option != nil {
			option(app)
		}
	}
	if !app.noRecover {
		// Outermost middleware so it catches panics from everything below.
		app.Router.middlewares = append([]Middleware{Recover()}, app.Router.middlewares...)
	}
	return app
}

// WithoutRecover disables the default panic recovery middleware.
func WithoutRecover() Option {
	return func(app *App) {
		app.noRecover = true
	}
}

// Listen starts the HTTP server with safe timeouts and blocks.
// For graceful shutdown on SIGINT/SIGTERM use Run.
func (a *App) Listen(addr string) error {
	return a.server(addr).ListenAndServe()
}

// Run starts the HTTP server and blocks until SIGINT/SIGTERM or a server
// error. On signal it drains in-flight requests within the shutdown timeout,
// then closes registered services in reverse registration order.
// If addr is omitted, :8080 is used.
func (a *App) Run(addrs ...string) error {
	addr := ":8080"
	if len(addrs) > 0 && addrs[0] != "" {
		addr = addrs[0]
	}

	srv := a.server(addr)

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		_ = a.closeServices()
		return err
	case <-sigCh:
	}

	ctx, cancel := context.WithTimeout(context.Background(), a.shutdownTimeout)
	defer cancel()
	shutdownErr := srv.Shutdown(ctx)
	closeErr := a.closeServices()

	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if shutdownErr != nil {
		return shutdownErr
	}
	return closeErr
}

// Shutdown gracefully stops the server and closes registered services.
// It is useful when the caller manages the http.Server lifecycle itself.
func (a *App) Shutdown(ctx context.Context, srv *http.Server) error {
	var err error
	if srv != nil {
		err = srv.Shutdown(ctx)
	}
	if closeErr := a.closeServices(); err == nil {
		err = closeErr
	}
	return err
}

func (a *App) server(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           a.Router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// closeServices closes registered services in reverse registration order.
func (a *App) closeServices() error {
	var firstErr error
	for i := len(a.closers) - 1; i >= 0; i-- {
		if err := a.closers[i].Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	a.closers = nil
	return firstErr
}

// addCloser registers a service for closing on shutdown, when it can be closed.
func (a *App) addCloser(value any) {
	if closer, ok := value.(io.Closer); ok {
		a.closers = append(a.closers, closer)
	}
}

// WithCloser registers an arbitrary resource (db, queue, ...) for closing on
// graceful shutdown. Resources are closed in reverse registration order.
func WithCloser(closer io.Closer) Option {
	return func(app *App) {
		if closer != nil {
			app.closers = append(app.closers, closer)
		}
	}
}

// WithShutdownTimeout sets the graceful shutdown deadline (default 10s).
func WithShutdownTimeout(timeout time.Duration) Option {
	return func(app *App) {
		if timeout > 0 {
			app.shutdownTimeout = timeout
		}
	}
}

// WithMiddleware registers global middleware during app creation.
func WithMiddleware(middlewares ...Middleware) Option {
	return func(app *App) {
		app.Use(middlewares...)
	}
}

// Dev enables a small development preset: request ids, request logging and
// verbose error responses (internal error text is returned to the client).
// Panic recovery is on by default in New().
func Dev() Option {
	return func(app *App) {
		app.Router.config.debug = true
		app.Use(RequestID(), Logger())
	}
}

// WithRenderer sets a custom HTML view renderer.
func WithRenderer(renderer Renderer) Option {
	return func(app *App) {
		app.Router.config.renderer = renderer
	}
}

// WithViews configures the default ORDIN Blade-like view engine.
func WithViews(dir string, funcs ...template.FuncMap) Option {
	return func(app *App) {
		app.Router.config.renderer = MustViewEngine(dir, funcs...)
	}
}

// WithStorage sets the default storage service available through Context.Storage().
func WithStorage(storage Storage) Option {
	return func(app *App) {
		app.Router.config.storage = storage
		app.addCloser(storage)
	}
}

// WithQueue sets the default queue service available through Context.Queue().
func WithQueue(queue Queue) Option {
	return func(app *App) {
		app.Router.config.queue = queue
		app.addCloser(queue)
	}
}

// WithCache sets the default cache service available through Context.Cache().
func WithCache(cache Cache) Option {
	return func(app *App) {
		app.Router.config.cache = cache
		app.addCloser(cache)
	}
}

// WithRedis is an alias for WithCache for Redis-backed applications.
func WithRedis(cache Cache) Option {
	return WithCache(cache)
}

// WithSFTP sets the default SFTP transport available through Context.SFTP().
func WithSFTP(transport FileTransport) Option {
	return func(app *App) {
		app.Router.config.sftp = transport
		app.addCloser(transport)
	}
}

// WithService registers an arbitrary named service (auth manager, mailer, ...)
// available through Context.Service(key). It is the extension point used by
// optional packages such as auth.
func WithService(key string, service any) Option {
	return func(app *App) {
		if app.Router.config.services == nil {
			app.Router.config.services = map[string]any{}
		}
		app.Router.config.services[key] = service
		app.addCloser(service)
	}
}

// WithScheduler sets the default scheduler available through Context.Scheduler().
func WithScheduler(scheduler *Scheduler) Option {
	return func(app *App) {
		app.Router.config.scheduler = scheduler
	}
}
