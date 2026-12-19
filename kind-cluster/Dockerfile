# Builds the image that creates Polder's kind cluster on a computer that has Docker and no
# other tool. The image holds kind, kubectl, the Docker CLI and create.sh, with the code
# that the script builds. Build it from the root of the repository, then run it:
#
#   docker build --file kind-cluster/Dockerfile --tag polder-kind-cluster .
#   docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock polder-kind-cluster
#
# The second command gives the container the socket of the Docker that starts it. Through
# that socket, create.sh creates the kind node beside the container, and builds the images
# of polder-server and of the egress proxy. A container that holds that socket can start,
# read and delete every container of that Docker, and start one that reads the files of
# the Docker host.
#
# The image also holds the end-to-end test and the example app that the test publishes.
# A third command runs the test on the cluster:
#
#   docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock \
#     --entrypoint test/end-to-end-test.sh polder-kind-cluster

FROM golang:1.27.4 AS kind
# Compiles kind, in the same version as .devcontainer/devcontainer.json. "go install"
# verifies the download by itself, so no checksum is written here.
RUN go install sigs.k8s.io/kind@v0.33.0

# Starts the final image from Debian, as the Dev Container does, so that create.sh runs
# with the same tools in both.
FROM debian:trixie-slim

# Installs the packages that create.sh needs.
RUN apt-get update \
  && apt-get install --yes --no-install-recommends ca-certificates curl \
  && rm -rf /var/lib/apt/lists/*

# Copies the Docker CLI from its official image, with Buildx, the plugin that runs
# "docker build". create.sh calls both to create the kind node and to build two images.
COPY --from=docker:29.10.1-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker:29.10.1-cli /usr/local/libexec/docker/cli-plugins/docker-buildx \
  /usr/local/libexec/docker/cli-plugins/docker-buildx
# Copies kind from the first stage.
COPY --from=kind /go/bin/kind /usr/local/bin/kind

# Downloads kubectl, in the same version as .devcontainer/devcontainer.json, and stops
# the build if its checksum is wrong. A release can be replaced by other content. Docker
# sets TARGETARCH to the architecture that the image is built for.
ARG TARGETARCH
RUN case "$TARGETARCH" in \
    amd64) kubectl_sha256=c04487523e7aa7d1493f7808174c899db93d7a9cf57531420cd76b9bd415f8f4 ;; \
    arm64) kubectl_sha256=fcc16f63186659d9722014b7e02d5fdd2d4e669cb8c0ab66365d7d3b8ba03509 ;; \
  esac \
  && curl -fsSL "https://dl.k8s.io/release/v1.37.2/bin/linux/$TARGETARCH/kubectl" \
    -o /usr/local/bin/kubectl \
  && echo "$kubectl_sha256  /usr/local/bin/kubectl" | sha256sum --check --quiet \
  && chmod +x /usr/local/bin/kubectl

# Copies the code that create.sh builds the two images from, and the files of the cluster.
WORKDIR /polder
COPY go.mod go.sum ./
COPY cmd cmd
COPY internal internal
COPY kind-cluster kind-cluster
# Copies the end-to-end test, and the example app that the test builds and publishes.
COPY test test
COPY examples examples

ENTRYPOINT ["kind-cluster/create.sh"]
