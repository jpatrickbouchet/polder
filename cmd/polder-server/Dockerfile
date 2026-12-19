# The image of polder-server. Build it from the root of the repository:
#   docker build -f cmd/polder-server/Dockerfile -t polder-server:dev .

# The first stage compiles the program, with the Go version of go.mod.
FROM golang:1.27.4 AS build

WORKDIR /src
# The modules are downloaded before the code is copied, so that a change in the code
# does not download them again.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/polder-server cmd/polder-server
COPY internal internal

# The program is built without cgo, because the final image has no system library.
RUN CGO_ENABLED=0 go build -trimpath -o /polder-server ./cmd/polder-server

# The final image holds the program and nothing else. polder-server calls the cluster's API
# only, and Kubernetes gives the pod the certificate of that API. So the image needs no
# other certificate.
FROM scratch
COPY --from=build /polder-server /polder-server

# The user is given as a number, because a manifest that sets runAsNonRoot accepts no name.
USER 65532:65532

EXPOSE 8900
ENTRYPOINT ["/polder-server"]
