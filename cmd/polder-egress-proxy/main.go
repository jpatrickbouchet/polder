package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"

	"github.com/jpatrickbouchet/polder/internal/egressproxy"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	if err := run(logger); err != nil {
		logger.Error("polder-egress-proxy stopped on an error", "error", err)
		os.Exit(1)
	}

}

// run reads the options, loads the app's contract, and serves the app's calls
// and the page of metrics. It returns the error that stopped
// polder-egress-proxy.
func run(logger *slog.Logger) error {

	contractFilepath := flag.String("contract", "/etc/polder/contract.json", "path of the contract file")
	listenAddress := flag.String("listen-address", ":3128", "the address to listen on, as host:port")
	// Security: the default address of the metrics is the loopback address,
	// 127.0.0.1, so no other pod reads them, the app included.
	metricsListenAddress := flag.String(
		"metrics-listen-address",
		"127.0.0.1:3129",
		"the address at which polder-egress-proxy serves its metrics, as host:port",
	)

	flag.Parse()

	file, err := os.Open(*contractFilepath)

	if err != nil {
		return err
	}

	contract, err := egressproxy.LoadContract(file)

	file.Close()

	if err != nil {
		return err
	}

	// The registry holds the metrics of polder-egress-proxy. Those of the Go
	// runtime and of the process are added here, and the proxy adds its own.
	metricsRegistry := prometheus.NewRegistry()
	metricsRegistry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	proxy := egressproxy.NewProxy(logger, metricsRegistry, contract)
	metricsHandler := newMetricsHandler(logger, metricsRegistry)

	// The two servers run side by side. run returns the error of the first one
	// that stops, and polder-egress-proxy then exits.
	serverErrors := make(chan error, 2)
	go func() {
		serverErrors <- http.ListenAndServe(*listenAddress, proxy)
	}()
	go func() {
		serverErrors <- http.ListenAndServe(*metricsListenAddress, metricsHandler)
	}()

	return <-serverErrors
}

// newMetricsHandler returns the handler of the server of the metrics. It
// answers one request, GET /metrics, with the metrics of metricsRegistry in
// the format of Prometheus.
func newMetricsHandler(logger *slog.Logger, metricsRegistry *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{
		// A metric that cannot be read is a line of level ERROR.
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}))
	return mux
}
