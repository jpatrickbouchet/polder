package egressproxy

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// An answeredCall holds what the log line of a call says.
type answeredCall struct {
	// statusCode is the status code of the proxy's answer.
	statusCode int
	// host is the host that the app asked for, in lower case. It is empty when
	// the proxy answers before it has checked the host.
	host string
	// bytesFromApp is the number of bytes that the tunnel passed from the app
	// to the host. It is 0 for a call that gets no tunnel.
	bytesFromApp int64
	// bytesFromHost is the number of bytes that the tunnel passed from the
	// host to the app. It is 0 for a call that gets no tunnel.
	bytesFromHost int64
}

// A Proxy is an HTTP handler that applies a contract.
// It lets a call pass only if the contract allows its host.
type Proxy struct {
	logger   *slog.Logger
	contract Contract

	// dial opens the connection to the host.
	// It is a field so that a test can replace it.
	dial func(ctx context.Context, network, address string) (net.Conn, error)

	// metrics holds the metrics that the proxy counts in.
	metrics proxyMetrics
}

// NewProxy returns a Proxy that applies contract.
// It writes its log lines with logger, and adds its metrics to
// metricsRegisterer.
func NewProxy(logger *slog.Logger, metricsRegisterer prometheus.Registerer, contract Contract) Proxy {
	dialer := &net.Dialer{}
	return Proxy{
		logger:   logger,
		dial:     dialer.DialContext,
		contract: contract,
		metrics:  newProxyMetrics(metricsRegisterer),
	}
}

// ServeHTTP answers a call of the app. When the call is over, it writes one
// log line with the status code of the answer, the host that the app asked
// for, the time that the call took, and the bytes that its tunnel passed in
// each direction. For a call that gets a tunnel, the time ends when the
// tunnel is over. It then counts the call by its status code and, for a call
// that got a tunnel, records the duration and the bytes in the metrics.
func (p Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()
	call := p.answerCall(w, r)
	duration := time.Since(startTime).Seconds()
	p.logger.Info(
		"the egress proxy answered a call",
		"http.response.status_code", call.statusCode,
		"server.address", call.host,
		"duration_seconds", duration,
		"bytes_from_app", call.bytesFromApp,
		"bytes_from_host", call.bytesFromHost,
	)
	p.metrics.calls.WithLabelValues(strconv.Itoa(call.statusCode)).Inc()

	if call.statusCode == http.StatusOK {
		p.metrics.tunnelDuration.Observe(duration)
		p.metrics.tunnelBytes.WithLabelValues(fromAppDirection).Add(float64(call.bytesFromApp))
		p.metrics.tunnelBytes.WithLabelValues(fromHostDirection).Add(float64(call.bytesFromHost))
	}
}

// answerCall answers a CONNECT request, which is how a client asks a proxy
// for an HTTPS call. The target of the request is host:port.
// It returns the status code of its answer and the host of the target.
// After a 200, it returns when the tunnel is over, with the number of bytes
// that the tunnel passed in each direction.
//
// It answers 200 if the contract allows the host, the port is 443 and the
// host accepts the connection.
// It answers 403 if the host is not allowed or the port is another one.
// It answers 502 if the host is allowed and the connection fails.
// It answers 400 if the target is not host:port, or if its host is not a
// host name. It answers 405 to any other method.
func (p Proxy) answerCall(w http.ResponseWriter, r *http.Request) answeredCall {
	if r.Method != http.MethodConnect {
		http.Error(w, "only CONNECT is accepted", http.StatusMethodNotAllowed)
		return answeredCall{statusCode: http.StatusMethodNotAllowed}
	}

	host, port, err := net.SplitHostPort(r.Host)

	if err != nil {
		http.Error(w, "target is not host:port", http.StatusBadRequest)
		return answeredCall{statusCode: http.StatusBadRequest}
	}

	host = strings.ToLower(host)
	// Security: the proxy refuses a host that is not a host name, so the log
	// line holds a checked host only. The app chooses the host. Without this
	// check, an app could write very large lines, which fill the node's disk
	// and hide the lines that matter.
	if !isValidHostName(host) {
		http.Error(w, "the host of the target is not a host name", http.StatusBadRequest)
		return answeredCall{statusCode: http.StatusBadRequest}
	}

	// Security: the proxy opens a tunnel to port 443 only. An app could
	// otherwise use another service of a host that its contract names, such
	// as a mail server on port 25.
	if port != "443" {
		http.Error(w, "only port 443 is allowed, got "+port, http.StatusForbidden)
		return answeredCall{statusCode: http.StatusForbidden, host: host}
	}

	// Security: the proxy opens a tunnel only to a host that the app's
	// contract names. An app could otherwise send the data that it reads to
	// any host.
	if !p.contract.Allows(host) {
		http.Error(w, host+" is not allowed by the contract", http.StatusForbidden)
		return answeredCall{statusCode: http.StatusForbidden, host: host}
	}

	address := net.JoinHostPort(host, port)
	upstream, err := p.dial(r.Context(), "tcp", address)

	if err != nil {
		http.Error(w, "unable to connect to "+address, http.StatusBadGateway)
		return answeredCall{statusCode: http.StatusBadGateway, host: host}
	}

	defer upstream.Close()

	client, clientReadWriter, err := http.NewResponseController(w).Hijack()

	if err != nil {
		http.Error(w, "the connection cannot be taken over", http.StatusInternalServerError)
		return answeredCall{statusCode: http.StatusInternalServerError, host: host}
	}

	defer client.Close()

	_, err = io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")

	if err != nil {
		return answeredCall{statusCode: http.StatusOK, host: host}
	}

	// The tunnel is open from here until answerCall returns.
	p.metrics.openTunnels.Inc()
	defer p.metrics.openTunnels.Dec()

	// Each goroutine copies one direction of the tunnel. It sends its number of
	// bytes on its channel when its direction is over.
	bytesFromApp := make(chan int64, 1)
	bytesFromHost := make(chan int64, 1)

	go func() {
		// The buffer holds what the app sent just after its request. Those bytes go to the host first.
		bytesInBuffer, err := clientReadWriter.Peek(clientReadWriter.Reader.Buffered())
		if err != nil {
			bytesFromApp <- 0
			return
		}

		writtenBytes, err := upstream.Write(bytesInBuffer)
		if err != nil {
			bytesFromApp <- int64(writtenBytes)
			return
		}

		// The copy reads from the connection and not from the buffer, so that the kernel moves the bytes.
		// The error is dropped. Whatever ends the copy, the tunnel is over and both connections close.
		copiedBytes, _ := io.Copy(upstream, client)

		bytesFromApp <- int64(writtenBytes) + copiedBytes
	}()

	go func() {
		// The host's bytes go back to the app. The error is dropped, as in the copy above.
		writtenBytes, _ := io.Copy(client, upstream)
		bytesFromHost <- writtenBytes
	}()

	call := answeredCall{statusCode: http.StatusOK, host: host}

	// The tunnel is over when one direction is over. Closing both connections
	// then ends the other direction, and its goroutine sends its number.
	select {
	case call.bytesFromApp = <-bytesFromApp:
		upstream.Close()
		client.Close()
		call.bytesFromHost = <-bytesFromHost
	case call.bytesFromHost = <-bytesFromHost:
		client.Close()
		upstream.Close()
		call.bytesFromApp = <-bytesFromApp
	}

	return call
}
