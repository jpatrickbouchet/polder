// The polder-server command is Polder's backend: the service that a coding assistant
// talks to. It has eight options:
//
//	-allowed-host-names HOST_NAME[,HOST_NAME...]
//	    The host names that polder-server answers at, beside localhost and any IP
//	    address. A request whose Host header holds another name gets 403. The default
//	    is no name.
//	-console-url CONSOLE_URL
//	    The URL at which a browser reaches the console, which ends with /console/. The
//	    default is http://127.0.0.1:8900/console/. The status of an app gives the URL of
//	    the page of a PublishRequest: the console's URL, followed by approvals/ and the
//	    ID of the PublishRequest.
//	-egress-proxy-image-name IMAGE_NAME
//	    The image of the egress proxy that each app gets. The image must already be in
//	    the cluster's node. The default is polder-egress-proxy:dev.
//	-gateway-url GATEWAY_URL
//	    The URL at which a browser reaches the cluster's gateway. The default is
//	    http://localhost:8901. The URL of a published app is the gateway's URL, with
//	    the app's name and a dot before the host name.
//	-kubernetes-context CONTEXT_NAME
//	    The kubeconfig context of the cluster that runs the apps. The default is the
//	    cluster of the pod that polder-server runs in.
//	-listen-address HOST:PORT
//	    The address that polder-server listens on. The default is 127.0.0.1:8900.
//	-metrics-listen-address HOST:PORT
//	    The address at which polder-server serves its metrics, at the path /metrics, in
//	    the format of Prometheus. The default is 127.0.0.1:8910.
//	-registry-push-address HOST[:PORT]
//	    The address at which Docker, on the computer of the person who publishes,
//	    reaches the registry. The default is localhost:8902. The guide gives it to the
//	    coding assistant, which pushes the app's image there.
//
// It writes its log lines on standard error, each one as a JSON object.
//
// It stops when it gets SIGTERM or Ctrl-C. A request that is being answered is finished
// first.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"

	"github.com/jpatrickbouchet/polder/internal/api"
	"github.com/jpatrickbouchet/polder/internal/deploy"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	// From here on, Go's log package writes JSON lines too.
	slog.SetDefault(logger)
	// So does klog, which the Kubernetes client writes with.
	klog.SetSlogLogger(logger)

	if err := run(logger); err != nil {
		logger.Error("polder-server stopped on an error", "error", err)
		os.Exit(1)
	}
}

// run reads the options, connects to the cluster and serves requests until polder-server is
// asked to stop. It returns the error that stopped polder-server, and nil after a stop that
// was asked for.
func run(logger *slog.Logger) error {
	allowedHostNamesText := flag.String("allowed-host-names", "",
		"the host names that polder-server answers at, beside localhost and any IP "+
			"address, with a comma between two names")
	consoleURLText := flag.String("console-url", "http://127.0.0.1:8900/console/",
		"the URL at which a browser reaches the console, which ends with /console/")
	egressProxyImageName := flag.String("egress-proxy-image-name", "polder-egress-proxy:dev",
		"the image of the egress proxy that each app gets, already in the cluster's node")
	gatewayURLText := flag.String("gateway-url", "http://localhost:8901",
		"the URL at which a browser reaches the cluster's gateway")
	kubernetesContextName := flag.String("kubernetes-context", "",
		"the kubeconfig context of the cluster that runs the apps "+
			"(default: the cluster of the pod that polder-server runs in)")
	// Security: the two default addresses are at the loopback address, 127.0.0.1, which no
	// other computer and no other pod can connect to. polder-server does not check yet who
	// sends a request or who reads its metrics.
	listenAddress := flag.String("listen-address", "127.0.0.1:8900",
		"the address that polder-server listens on, as host:port")
	metricsListenAddress := flag.String("metrics-listen-address", "127.0.0.1:8910",
		"the address at which polder-server serves its metrics, as host:port")
	registryPushAddress := flag.String("registry-push-address", "localhost:8902",
		"the address at which Docker, on the computer of the person who publishes, "+
			"reaches the registry, as host or host:port")
	flag.Parse()

	allowedHostNames, err := readAllowedHostNames(*allowedHostNamesText)
	if err != nil {
		return err
	}
	consoleURL, err := url.Parse(*consoleURLText)
	// The console answers under /console/ only, so a URL with another path leads to no
	// page.
	if err != nil || consoleURL.Hostname() == "" || consoleURL.Path != "/console/" {
		return fmt.Errorf("the option -console-url is not a URL with a host name and "+
			"the path /console/: %q", *consoleURLText)
	}
	gatewayURL, err := url.Parse(*gatewayURLText)
	if err != nil || gatewayURL.Hostname() == "" {
		return fmt.Errorf("the option -gateway-url is not a URL with a host name: %q",
			*gatewayURLText)
	}
	// A registry's address is a host name, with or without a port, and nothing else.
	registryPushURL, err := url.Parse("//" + *registryPushAddress)
	if err != nil || registryPushURL.Hostname() == "" || registryPushURL.Host != *registryPushAddress {
		return fmt.Errorf("the option -registry-push-address is not a host name, "+
			"with or without a port: %q", *registryPushAddress)
	}
	var clusterConfig *rest.Config
	if *kubernetesContextName == "" {
		clusterConfig, err = deploy.LoadInClusterConfig()
		if err != nil {
			return fmt.Errorf("no option -kubernetes-context is given, and %w", err)
		}
	} else {
		clusterConfig, err = deploy.LoadKubeconfigContext(*kubernetesContextName)
		if err != nil {
			return err
		}
	}
	deployer, err := deploy.NewKubernetesDeployer(clusterConfig, *egressProxyImageName, gatewayURL)
	if err != nil {
		return err
	}
	logger.Info("polder-server publishes apps to the cluster", "cluster_address", clusterConfig.Host)

	// ctx ends when the program is asked to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The registry holds the metrics of polder-server. Those of the Go runtime and of the
	// process are added here, and the handler of the API adds its own.
	metricsRegistry := prometheus.NewRegistry()
	metricsRegistry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	apiHandler := api.NewHandler(logger, metricsRegistry, deployer,
		gatewayURL, consoleURL, *registryPushAddress, allowedHostNames)
	metricsHandler := newMetricsHandler(logger, metricsRegistry)

	// The two servers run side by side. When one fails, serversCtx ends, and the other
	// one stops too.
	servers, serversCtx := errgroup.WithContext(ctx)
	servers.Go(func() error {
		return serveRequests(serversCtx, logger, apiServerName, *listenAddress, apiHandler)
	})
	servers.Go(func() error {
		return serveRequests(
			serversCtx, logger, metricsServerName, *metricsListenAddress, metricsHandler)
	})
	if err := servers.Wait(); err != nil {
		return err
	}
	logger.Info("polder-server stops, as it was asked to")
	return nil
}

// readAllowedHostNames returns the host names that allowedHostNamesText holds, which is
// the value of the option -allowed-host-names. An empty text holds no name. It returns an
// error if a name is empty or is not a host name, such as one with a port.
func readAllowedHostNames(allowedHostNamesText string) ([]string, error) {
	if allowedHostNamesText == "" {
		return nil, nil
	}
	allowedHostNames := strings.Split(allowedHostNamesText, ",")
	for _, allowedHostName := range allowedHostNames {
		hostNameURL, err := url.Parse("//" + allowedHostName)
		if err != nil || allowedHostName == "" || hostNameURL.Hostname() != allowedHostName {
			return nil, fmt.Errorf("the option -allowed-host-names holds a text that is "+
				"not a host name: %q", allowedHostName)
		}
	}
	return allowedHostNames, nil
}

// The names of the two servers of polder-server, as a log line gives them.
const (
	apiServerName     = "api"
	metricsServerName = "metrics"
)

// newMetricsHandler returns the handler of the server of the metrics. It answers one
// request, GET /metrics, with the metrics of metricsRegistry in the format of Prometheus.
func newMetricsHandler(logger *slog.Logger, metricsRegistry *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{
		// A metric that cannot be read is a line of level ERROR.
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}))
	return mux
}

// The limits of the two HTTP servers of polder-server.
const (
	// readHeaderTimeout is the longest time that a client may take to send the request
	// line and the headers of a request.
	readHeaderTimeout = 10 * time.Second
	// maxHeaderBytes is the largest size that the request line and the headers of a
	// request may have together. It is 16 KiB.
	maxHeaderBytes = 16 << 10
	// shutdownTimeout is the longest time that the requests in progress get to finish
	// when a server stops.
	shutdownTimeout = 10 * time.Second
)

// newHTTPServer returns the HTTP server that answers requests with handler. It writes
// its own errors with logger.
func newHTTPServer(logger *slog.Logger, handler http.Handler) *http.Server {
	return &http.Server{
		Handler: handler,
		// Security: a client that has not sent its request line and its headers after
		// readHeaderTimeout is dropped. Without it, a client that connects and sends
		// nothing keeps its connection open for as long as it wants. Many such clients
		// use up the file descriptors of polder-server, which then accepts no new
		// connection (Slowloris).
		ReadHeaderTimeout: readHeaderTimeout,
		// Security: a request whose request line and headers pass maxHeaderBytes gets
		// the status code 431 from the server itself, and no log line. The log line of
		// a request holds its method and its path, and the caller chooses both. A
		// caller could otherwise write lines of 1 MiB, which fill the node's disk and
		// hide the lines that matter.
		MaxHeaderBytes: maxHeaderBytes,
		// An error of the server itself, such as a handler that panics, is a line of
		// level ERROR.
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}

// serveRequests serves requests on listenAddress until ctx ends. handler answers them.
// serverName says in the log line which server listens.
func serveRequests(
	ctx context.Context,
	logger *slog.Logger,
	serverName string,
	listenAddress string,
	handler http.Handler,
) error {
	// The address is taken first, so that an address already in use is an error here
	// and not after the line that says polder-server listens.
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return err
	}
	logger.Info("polder-server listens",
		"server", serverName, "listen_address", listener.Addr().String())

	httpServer := newHTTPServer(logger, handler)

	// serveResult receives what Serve returns: ErrServerClosed after a stop that was
	// asked for, and another error after a failure.
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- httpServer.Serve(listener)
	}()

	select {
	case err := <-serveResult:
		// The server stopped by itself. That is a failure.
		return err
	case <-ctx.Done():
		// The program was asked to stop, or the other server failed.
	}

	shutdownLimit, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownLimit); err != nil {
		return err
	}
	if err := <-serveResult; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
