// Package secure provides HTTP security hardening middleware for ORDIN.
package secure

import "github.com/savuerka/ordin/framework"

// HeaderOptions tunes the security headers middleware.
type HeaderOptions struct {
	// ContentTypeNosniff sets X-Content-Type-Options: nosniff. Default true.
	ContentTypeNosniff bool
	// FrameOptions sets X-Frame-Options. Default "DENY". Empty disables.
	FrameOptions string
	// ReferrerPolicy sets Referrer-Policy. Default "strict-origin-when-cross-origin".
	ReferrerPolicy string
	// CSP sets Content-Security-Policy. Default "default-src 'self'".
	// Empty disables the header (useful when serving inline assets).
	CSP string
	// HSTS sets Strict-Transport-Security, e.g. "max-age=31536000; includeSubDomains".
	// Empty (the default) disables it — enable only when serving HTTPS.
	HSTS string
}

// HeaderOption updates HeaderOptions.
type HeaderOption func(*HeaderOptions)

// WithCSP overrides the Content-Security-Policy value.
func WithCSP(policy string) HeaderOption {
	return func(o *HeaderOptions) { o.CSP = policy }
}

// WithHSTS enables Strict-Transport-Security with the given value.
func WithHSTS(value string) HeaderOption {
	return func(o *HeaderOptions) { o.HSTS = value }
}

// WithFrameOptions overrides X-Frame-Options ("DENY", "SAMEORIGIN", ...).
func WithFrameOptions(value string) HeaderOption {
	return func(o *HeaderOptions) { o.FrameOptions = value }
}

// Headers returns a middleware that sets safe HTTP response headers:
// X-Content-Type-Options: nosniff, X-Frame-Options: DENY, a restrictive
// Referrer-Policy and a basic Content-Security-Policy.
func Headers(options ...HeaderOption) framework.Middleware {
	cfg := HeaderOptions{
		ContentTypeNosniff: true,
		FrameOptions:       "DENY",
		ReferrerPolicy:     "strict-origin-when-cross-origin",
		CSP:                "default-src 'self'",
	}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}

	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			header := c.Writer.Header()
			if cfg.ContentTypeNosniff {
				header.Set("X-Content-Type-Options", "nosniff")
			}
			if cfg.FrameOptions != "" {
				header.Set("X-Frame-Options", cfg.FrameOptions)
			}
			if cfg.ReferrerPolicy != "" {
				header.Set("Referrer-Policy", cfg.ReferrerPolicy)
			}
			if cfg.CSP != "" {
				header.Set("Content-Security-Policy", cfg.CSP)
			}
			if cfg.HSTS != "" {
				header.Set("Strict-Transport-Security", cfg.HSTS)
			}
			return next(c)
		}
	}
}
