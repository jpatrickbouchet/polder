# The image of the egress proxy. Build it from the root of the repository:
#   docker build -f cmd/polder-egress-proxy/Dockerfile -t polder-egress-proxy:dev .

# The first stage compiles the program, with the Go version of go.mod.
FROM golang:1.27.4 AS build

WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/polder-egress-proxy cmd/polder-egress-proxy
COPY internal/egressproxy internal/egressproxy

# The program is built without cgo, because the final image has no system library.
RUN CGO_ENABLED=0 go build -trimpath -o /polder-egress-proxy ./cmd/polder-egress-proxy

# The final image holds the program and nothing else. The egress proxy opens tunnels and never
# does TLS itself, so it needs no certificate.
FROM scratch
COPY --from=build /polder-egress-proxy /polder-egress-proxy

# The egress proxy's manifest sets runAsNonRoot, which accepts only a user given as a number.
USER 65532:65532

EXPOSE 3128
ENTRYPOINT ["/polder-egress-proxy"]
