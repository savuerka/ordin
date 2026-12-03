package auth

import (
	"crypto/subtle"
	"net/http"

	"github.com/savuerka/ordin/framework"
)

const (
	csrfCookieName = "ordin_csrf"
	csrfHeaderName = "X-CSRF-Token"
	csrfTokenBytes = 32
)

// CSRFOptions tunes the CSRF middleware.
type CSRFOptions struct {
	// SecureCookie marks the CSRF cookie Secure (use behind HTTPS).
	SecureCookie bool
	// HeaderName overrides the request header carrying the token.
	HeaderName string
}

// CSRFOption updates CSRFOptions.
type CSRFOption func(*CSRFOptions)

// WithSecureCSRFCookie marks the CSRF cookie Secure.
func WithSecureCSRFCookie() CSRFOption {
	return func(o *CSRFOptions) { o.SecureCookie = true }
}

// WithCSRFHeader overrides the header name (default X-CSRF-Token).
func WithCSRFHeader(name string) CSRFOption {
	return func(o *CSRFOptions) { o.HeaderName = name }
}

// CSRF is a double-submit-cookie CSRF middleware for cookie-session apps.
//
// Safe methods (GET/HEAD/OPTIONS) ensure a random CSRF cookie exists and echo
// the token in the response X-CSRF-Token header. Mutating requests must send
// the same token back in the X-CSRF-Token header; a mismatch yields 403.
//
// The session cookie is SameSite=Lax, so cross-site POSTs are already blocked
// by modern browsers; this middleware is the defense-in-depth layer on top.
func CSRF(options ...CSRFOption) framework.Middleware {
	cfg := CSRFOptions{HeaderName: csrfHeaderName}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}

	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			cookie, cookieErr := c.Request.Cookie(csrfCookieName)

			switch c.Request.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				token := ""
				if cookieErr == nil && cookie.Value != "" {
					token = cookie.Value
				} else {
					var err error
					token, err = newToken()
					if err != nil {
						return err
					}
					setCSRFCookie(c, token, cfg)
				}
				c.Writer.Header().Set(cfg.HeaderName, token)
				return next(c)
			default:
				header := c.Header(cfg.HeaderName)
				if cookieErr != nil || cookie.Value == "" || header == "" ||
					subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(header)) != 1 {
					return c.Error(http.StatusForbidden, "invalid CSRF token")
				}
				return next(c)
			}
		}
	}
}

func setCSRFCookie(c *framework.Context, token string, cfg CSRFOptions) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:  csrfCookieName,
		Value: token,
		Path:  "/",
		// Not HttpOnly: SPA clients read it to fill the X-CSRF-Token header.
		HttpOnly: false,
		Secure:   cfg.SecureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}
