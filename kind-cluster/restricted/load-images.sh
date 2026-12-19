#!/usr/bin/env bash
# Copies the images used by the given manifests into the kind node. It is for a kind node
# that cannot reach a registry. For each image, the script pulls it with Docker on the
# Docker host, then imports it into the kind node's containerd.
#
#   load-images.sh NODE MANIFEST...
set -euo pipefail

node=$1
shift

# The node imports one platform, the one Docker runs on.
platform=linux/$(docker version --format '{{.Server.Arch}}')

# An image whose name starts with "polder-" is left out. "docker build" makes it from
# this repository, so no registry has it. "kind load docker-image" puts it in the node.
mapfile -t images < <(
  grep -h '^ *image:' "$@" | awk '{print $2}' | grep -v '^polder-' | sort -u
)

for image in "${images[@]}"; do
  # Calico publishes the same images on Docker Hub. Pull them there, then give them the
  # name that Calico's manifest asks for.
  source=${image/#quay.io\/calico\//docker.io/calico/}
  docker pull --quiet --platform "$platform" "$source"
  docker tag "$source" "$image"
  docker save --platform "$platform" "$image" |
    docker exec -i "$node" ctr -n k8s.io images import --platform "$platform" -
done
