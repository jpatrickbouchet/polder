// Package api is the part of Polder's backend that receives requests.
//
// The backend is one service in the cluster. A coding assistant asks it how to write
// an app, and later asks it to publish one.
package api

import (
	"log/slog"
	"net/http"
	"net/url"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jpatrickbouchet/polder/internal/console"
)

// NewHandler returns the handler of the backend. It answers two requests:
//
//	PUT /apps/APP_NAME    publishes the app called APP_NAME.
//	GET /apps/APP_NAME    returns the status of the app called APP_NAME.
//
// It also answers a coding assistant over MCP, at /mcp. It serves the console, for a
// person with a browser, under /console/. It redirects / to the console, so that a
// person who types the address of polder-server gets a page.
//
// Any other path gets 404, and any other method on these paths gets 405. The two
// requests on /apps/APP_NAME go through deployer. gatewayURL is the URL at which a browser
// reaches the cluster's gateway. The status of an app gives the app's URL, which comes
// from it. The status also gives the URL of the page of a PublishRequest that names the
// app. That URL comes from consoleURL, the URL at which a browser reaches the console.
// registryPushAddress is the address at which Docker, on the computer of the person who
// publishes, reaches the registry. The guide gives it to the coding assistant.
//
// A cross-origin PUT or POST request gets 403. In other words, a request from a web page
// of another origin, open in the maker's browser, is refused. A request whose Host header
// holds a name gets 403 too, unless the name is localhost or one of allowedHostNames.
//
// The handler writes its log lines with logger: one for each request that it answers, and
// one for each publish and each failure. It adds its metrics to metricsRegisterer.
func NewHandler(
	logger *slog.Logger,
	metricsRegisterer prometheus.Registerer,
	deployer Deployer,
	gatewayURL *url.URL,
	consoleURL *url.URL,
	registryPushAddress string,
	allowedHostNames []string,
) http.Handler {
	// The HTTP requests, the MCP tools and the console share one appService.
	sharedAppService := appService{
		logger:           logger,
		publishesCounter: newPublishesCounter(metricsRegisterer),
		deployer:         deployer,
		gatewayURL:       gatewayURL,
		consoleURL:       consoleURL,
	}
	mux := http.NewServeMux()
	handlers := appHandlers{appService: sharedAppService}
	mux.HandleFunc("PUT /apps/{appName}", handlers.servePublishApp)
	mux.HandleFunc("GET /apps/{appName}", handlers.serveAppStatus)
	tools := mcpTools{appService: sharedAppService, guide: buildGuide(registryPushAddress)}
	mux.Handle("/mcp", newMCPHandler(tools))
	// The console goes through one middleware more, which sets its security headers.
	consoleHandler := console.NewHandler(logger, deployer, sharedAppService, gatewayURL)
	consoleHandler = console.NewSecurityHeadersMiddleware(consoleHandler)
	mux.Handle("/console/", consoleHandler)
	mux.Handle("GET /{$}", http.RedirectHandler("/console/", http.StatusFound))
	// The mux is wrapped in one middleware per line.
	handler := http.Handler(mux)
	// Security: cross-origin protection. It refuses a PUT or a POST from a web page of
	// another origin, so that such a page cannot publish an app by cross-site request
	// forgery (CSRF).
	handler = http.NewCrossOriginProtection().Handler(handler)
	handler = newHostCheckMiddleware(allowedHostNames, handler)
	// The two middlewares below come after the two protections, so that a request that
	// a protection refuses is measured and has its log line too.
	handler = newRequestDurationMiddleware(metricsRegisterer, handler)
	handler = newRequestLogMiddleware(logger, handler)
	return handler
}
