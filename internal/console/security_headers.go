package console

import "net/http"

// The values of the security headers of the console.
const (
	contentSecurityPolicy = "default-src 'none'; style-src 'self'; font-src 'self'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	referrerPolicy = "no-referrer"
)

// NewSecurityHeadersMiddleware returns the middleware that adds the security headers of
// the console to each answer of next.
func NewSecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		// Security: the browser loads the stylesheet and the fonts from polder-server, and
		// nothing else. It runs no script. A text that reached a page, such as the reason
		// that Kubernetes gives for a pod, could otherwise load a script, which reads what
		// the console shows and sends it to another site (cross-site scripting, XSS). A
		// form sends to polder-server only, so that such a text cannot add a form that
		// sends what a person types to another site. The policy also forbids a change of
		// the page's base address and a frame.
		headers.Set("Content-Security-Policy", contentSecurityPolicy)
		// Security: the browser takes a file for the type that polder-server gives, and
		// never guesses another one, such as a script.
		headers.Set("X-Content-Type-Options", "nosniff")
		// Security: no site shows the console in a frame, where a click on its page
		// could be taken for a click on the console (clickjacking).
		headers.Set("X-Frame-Options", "DENY")
		// Security: the browser does not send the console's address to the app that a
		// link opens.
		headers.Set("Referrer-Policy", referrerPolicy)
		next.ServeHTTP(w, r)
	})
}
