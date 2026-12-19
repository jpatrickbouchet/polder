package egressproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// A logLine holds the fields that the tests read in the log line of a call.
// DurationSeconds is nil when the line holds no duration.
type logLine struct {
	StatusCode      int      `json:"http.response.status_code"`
	Host            string   `json:"server.address"`
	DurationSeconds *float64 `json:"duration_seconds"`
	BytesFromApp    int64    `json:"bytes_from_app"`
	BytesFromHost   int64    `json:"bytes_from_host"`
}

// readMetricsPage returns the page of metrics of metricsRegistry, as
// Prometheus reads it.
func readMetricsPage(t *testing.T, metricsRegistry *prometheus.Registry) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	handler := promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{})
	handler.ServeHTTP(recorder, request)
	return recorder.Body.String()
}

// TestProxyServeHTTP checks the status code that the proxy answers to a call
// that gets no tunnel, and the host that it connects to. It also checks that
// the proxy writes exactly one log line for the call, with that status code,
// the host that the app asked for, and a duration, and that the metrics count
// one call with that status code.
func TestProxyServeHTTP(t *testing.T) {

	cases := []struct {
		name           string
		method         string
		target         string
		dialErr        error
		wantCode       int
		wantDialed     string
		wantLoggedHost string
	}{
		{
			name:           "unable to connect to valid target",
			method:         http.MethodConnect,
			target:         "api.github.com:443",
			dialErr:        errors.New("connection refused"),
			wantCode:       http.StatusBadGateway,
			wantDialed:     "api.github.com:443",
			wantLoggedHost: "api.github.com",
		},
		// Security: checks that a host that the contract does not name gets
		// 403. An app could otherwise send the data that it reads to any
		// host. The case fails if the proxy connects to such a host.
		{
			name:           "host not in allowed list",
			method:         http.MethodConnect,
			target:         "example.com:443",
			wantCode:       http.StatusForbidden,
			wantLoggedHost: "example.com",
		},
		{
			name:     "no port in target",
			method:   http.MethodConnect,
			target:   "api.github.com",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "not a CONNECT method",
			method:   http.MethodGet,
			target:   "http://api.github.com/",
			wantCode: http.StatusMethodNotAllowed,
		},
		// Security: checks that a port other than 443 gets 403. An app could
		// otherwise use another service of a host that its contract names.
		// The case fails if the proxy connects to such a port.
		{
			name:           "port other than 443",
			method:         http.MethodConnect,
			target:         "api.github.com:22",
			wantCode:       http.StatusForbidden,
			wantLoggedHost: "api.github.com",
		},
		// Security: the two cases below check that a host that is not a host
		// name gets 400, and that the log line does not hold it. With such a
		// host in the line, an app could write very large lines, which fill
		// the node's disk and hide the lines that matter. The cases fail if
		// the proxy lets such a host pass, or writes it in the line.
		{
			name:     "host that is not a host name",
			method:   http.MethodConnect,
			target:   "bad_host.example.com:443",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "host longer than a host name",
			method:   http.MethodConnect,
			target:   strings.Repeat("a", 254) + ":443",
			wantCode: http.StatusBadRequest,
		},
		{
			name:           "host in upper case",
			method:         http.MethodConnect,
			target:         "EXAMPLE.com:443",
			wantCode:       http.StatusForbidden,
			wantLoggedHost: "example.com",
		},
	}

	for _, c := range cases {

		t.Run(c.name, func(t *testing.T) {

			var logOutput bytes.Buffer
			testLogger := slog.New(slog.NewJSONHandler(&logOutput, nil))

			contract, err := NewContract([]string{"api.github.com"})

			if err != nil {
				t.Fatal(err)
			}

			metricsRegistry := prometheus.NewRegistry()
			proxy := NewProxy(testLogger, metricsRegistry, contract)

			dialed := ""

			proxy.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
				dialed = address

				if c.dialErr != nil {
					return nil, c.dialErr
				}

				conn, _ := net.Pipe()
				return conn, nil
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(c.method, c.target, nil)

			proxy.ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}

			if dialed != c.wantDialed {
				t.Errorf("dialed %q, want %q", dialed, c.wantDialed)
			}

			// The log must hold exactly one line, with the status code, the host
			// and a duration.
			var callLogLine logLine
			err = json.Unmarshal(logOutput.Bytes(), &callLogLine)
			if err != nil {
				t.Fatalf("the log does not hold exactly one JSON line. %q: %v", logOutput.String(), err)
			}

			if callLogLine.StatusCode != c.wantCode {
				t.Errorf("got status %d in log, want %d", callLogLine.StatusCode, c.wantCode)
			}

			if callLogLine.Host != c.wantLoggedHost {
				t.Errorf("got host %q in log, want %q", callLogLine.Host, c.wantLoggedHost)
			}

			if callLogLine.DurationSeconds == nil {
				t.Errorf("duration_seconds field in log is nil")
			}

			metricsPage := readMetricsPage(t, metricsRegistry)
			wantSeries := fmt.Sprintf(`%s{code="%d"} 1`, callsMetricName, c.wantCode)

			if !strings.Contains(metricsPage, wantSeries) {
				t.Errorf("the page of metrics does not hold %q", wantSeries)
			}

		})
	}
}

// TestProxyTakesOverTheConnection checks that an open tunnel passes bytes in
// both directions, and that the bytes the app sends in the same write as its
// request reach the host once. It also checks that the proxy writes one log
// line when the tunnel is over, with the status code 200, the host and the
// number of bytes of each direction. It checks the same numbers in the
// metrics, and that the gauge counts the tunnel only while it is open.
func TestProxyTakesOverTheConnection(t *testing.T) {

	contract, err := NewContract([]string{"api.github.com"})

	if err != nil {
		t.Fatal(err)
	}

	// The proxy gets one end of a pipe as its connection to the host. The test
	// holds the other end and plays the host.
	upstream, host := net.Pipe()
	defer host.Close()

	err = host.SetDeadline(time.Now().Add(5 * time.Second))
	if err != nil {
		t.Fatal(err)
	}

	var logOutput bytes.Buffer
	testLogger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	metricsRegistry := prometheus.NewRegistry()
	proxy := NewProxy(testLogger, metricsRegistry, contract)
	proxy.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		return upstream, nil
	}

	// The proxy writes the log line in a goroutine of the server, when the
	// tunnel is over. The handler closes callIsOver once the line is written,
	// so that the test waits for it.
	callIsOver := make(chan struct{})
	customHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
		close(callIsOver)
	})

	server := httptest.NewServer(customHandler)
	defer server.Close()

	conn, err := net.Dial("tcp", server.Listener.Addr().String())

	if err != nil {
		t.Fatal(err)
	}

	defer conn.Close()

	err = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err != nil {
		t.Fatal(err)
	}

	// The app sends "ping" in the same write as its request, so that the HTTP
	// server reads "ping" into its buffer.
	_, err = io.WriteString(conn, "CONNECT api.github.com:443 HTTP/1.1\r\nHost: api.github.com:443\r\n\r\nping")

	if err != nil {
		t.Fatal(err)
	}

	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)

	if err != nil {
		t.Fatal(err)
	}

	if response.Status != "200 Connection established" {
		t.Errorf("got status %q, want %q", response.Status, "200 Connection established")
	}

	got := make([]byte, 4)

	_, err = io.ReadFull(host, got)

	if err != nil {
		t.Fatalf("the host reads: %v", err)
	}

	if string(got) != "ping" {
		t.Errorf("the host got %q, want %q", got, "ping")
	}

	// The host must get "more" next. It gets "ping" again if the proxy sends the
	// buffer twice.
	_, err = io.WriteString(conn, "more")

	if err != nil {
		t.Fatalf("the app writes: %v", err)
	}

	_, err = io.ReadFull(host, got)

	if err != nil {
		t.Fatalf("the host reads: %v", err)
	}

	if string(got) != "more" {
		t.Errorf("the host got %q, want %q", got, "more")
	}

	_, err = io.WriteString(host, "pong")

	if err != nil {
		t.Fatalf("the host writes: %v", err)
	}

	_, err = io.ReadFull(reader, got)

	if err != nil {
		t.Fatalf("the app reads: %v", err)
	}

	if string(got) != "pong" {
		t.Errorf("the app got %q, want %q", got, "pong")
	}

	// The tunnel is open here, so the gauge must be at 1.
	metricsPage := readMetricsPage(t, metricsRegistry)

	if !strings.Contains(metricsPage, openTunnelsMetricName+" 1") {
		t.Errorf("the page of metrics does not count one open tunnel")
	}

	// The app closes its connection, which ends the tunnel.
	conn.Close()

	select {
	case <-callIsOver:
	case <-time.After(5 * time.Second):
		t.Fatal("the call is not over 5 seconds after the app closed its connection")
	}

	// The app sent "ping" and "more", which is 8 bytes. The host sent "pong",
	// which is 4.
	var callLogLine logLine
	err = json.Unmarshal(logOutput.Bytes(), &callLogLine)
	if err != nil {
		t.Fatalf("the log does not hold exactly one JSON line. %q: %v", logOutput.String(), err)
	}

	if callLogLine.StatusCode != http.StatusOK {
		t.Errorf("got status %d in log, want %d", callLogLine.StatusCode, http.StatusOK)
	}

	if callLogLine.Host != "api.github.com" {
		t.Errorf("got host %q in log, want %q", callLogLine.Host, "api.github.com")
	}

	if callLogLine.BytesFromApp != 8 {
		t.Errorf("got bytesFromApp = %d, want %d", callLogLine.BytesFromApp, 8)
	}

	if callLogLine.BytesFromHost != 4 {
		t.Errorf("got BytesFromHost = %d, want %d", callLogLine.BytesFromHost, 4)
	}

	// The tunnel is over: the metrics hold one call with 200, no open tunnel,
	// one duration, and the same bytes as the log line.
	metricsPage = readMetricsPage(t, metricsRegistry)
	wantSeries := []string{
		callsMetricName + `{code="200"} 1`,
		openTunnelsMetricName + " 0",
		tunnelDurationMetricName + "_count 1",
		tunnelBytesMetricName + `{direction="from_app"} 8`,
		tunnelBytesMetricName + `{direction="from_host"} 4`,
	}

	for _, series := range wantSeries {
		if !strings.Contains(metricsPage, series) {
			t.Errorf("the page of metrics does not hold %q", series)
		}
	}

	// Security: checks that no metric holds the host that the app asked for.
	// The app chooses the host. With the host in a label, each new host is one
	// more series that the egress proxy keeps in memory, so an app could make
	// it run out of memory. The check fails if the page of metrics holds the
	// host.
	if strings.Contains(metricsPage, "api.github.com") {
		t.Errorf("the page of metrics holds the host")
	}
}

func TestProxyEndToEnd(t *testing.T) {

	hostName := "example.com"
	wantedHostResponse := "hello there"

	hostHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, wantedHostResponse)
	})

	hostServer := httptest.NewTLSServer(hostHandler)

	defer hostServer.Close()

	appHTTPClient := hostServer.Client()

	contract, err := NewContract([]string{hostName})

	if err != nil {
		t.Fatal(err)
	}

	silentLogger := slog.New(slog.DiscardHandler)
	proxy := NewProxy(silentLogger, prometheus.NewRegistry(), contract)

	var proxyDialedAddress string

	proxy.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		proxyDialedAddress = address
		conn, err := net.Dial("tcp", hostServer.Listener.Addr().String())
		return conn, err
	}

	proxyServer := httptest.NewServer(proxy)
	defer proxyServer.Close()

	proxyURL, err := url.Parse(proxyServer.URL)

	if err != nil {
		t.Fatal(err)
	}

	transport := appHTTPClient.Transport.(*http.Transport)
	transport.Proxy = http.ProxyURL(proxyURL)
	response, err := appHTTPClient.Get("https://" + hostName)

	if err != nil {
		t.Fatal(err)
	}

	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Errorf("got status %d, want %d", response.StatusCode, http.StatusOK)
	}

	responseBodyContent, err := io.ReadAll(response.Body)

	if err != nil {
		t.Fatal(err)
	}

	if string(responseBodyContent) != wantedHostResponse {
		t.Errorf("got response %q, want %q", responseBodyContent, wantedHostResponse)
	}

	if proxyDialedAddress != hostName+":443" {
		t.Errorf("got address %q, want %q", proxyDialedAddress, hostName+":443")
	}

}

// startEchoHost starts a host on 127.0.0.1 that accepts one connection and
// sends back every byte it receives. It returns the host's address.
func startEchoHost(b *testing.B) string {

	b.Helper()

	hostListener, err := net.Listen("tcp", "127.0.0.1:0")

	if err != nil {
		b.Fatal(err)
	}

	b.Cleanup(func() { hostListener.Close() })

	go func() {

		hostConn, err := hostListener.Accept()
		if err != nil {
			return
		}
		defer hostConn.Close()

		// The error is dropped. The echo host stops when the proxy closes the connection.
		_, _ = io.Copy(hostConn, hostConn)

	}()

	return hostListener.Addr().String()

}

// BenchmarkRoundTripWithoutProxy measures one round trip of 32 KB between an
// app and an echo host that are connected directly.
func BenchmarkRoundTripWithoutProxy(b *testing.B) {

	hostAddress := startEchoHost(b)

	appConn, err := net.Dial("tcp", hostAddress)

	if err != nil {
		b.Fatal(err)
	}

	defer appConn.Close()

	message := make([]byte, 32*1024)
	answer := make([]byte, len(message))

	b.SetBytes(int64(len(message)))

	for b.Loop() {

		_, err := appConn.Write(message)

		if err != nil {
			b.Fatal(err)
		}

		_, err = io.ReadFull(appConn, answer)

		if err != nil {
			b.Fatal(err)
		}

	}

}

// BenchmarkRoundTripThroughProxy measures the same round trip through the
// egress proxy. The app opens the tunnel once, before the measured loop.
func BenchmarkRoundTripThroughProxy(b *testing.B) {

	hostAddress := startEchoHost(b)

	contract, err := NewContract([]string{"example.com"})

	if err != nil {
		b.Fatal(err)
	}

	silentLogger := slog.New(slog.DiscardHandler)
	proxy := NewProxy(silentLogger, prometheus.NewRegistry(), contract)
	proxy.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := net.Dial("tcp", hostAddress)
		return conn, err
	}

	proxyServer := httptest.NewServer(proxy)

	defer proxyServer.Close()

	appConn, err := net.Dial("tcp", proxyServer.Listener.Addr().String())

	if err != nil {
		b.Fatal(err)
	}

	defer appConn.Close()

	_, err = io.WriteString(appConn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")

	if err != nil {
		b.Fatal(err)
	}

	reader := bufio.NewReader(appConn)
	response, err := http.ReadResponse(reader, nil)

	if err != nil {
		b.Fatal(err)
	}

	if response.Status != "200 Connection established" {
		b.Fatalf("got status %q, want %q", response.Status, "200 Connection established")
	}

	message := make([]byte, 32*1024)
	answer := make([]byte, len(message))

	b.SetBytes(int64(len(message)))

	for b.Loop() {

		_, err := appConn.Write(message)

		if err != nil {
			b.Fatal(err)
		}

		_, err = io.ReadFull(reader, answer)

		if err != nil {
			b.Fatal(err)
		}

	}

}
