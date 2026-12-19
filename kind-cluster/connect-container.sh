#!/usr/bin/env bash
# Lets kubectl reach the kind cluster from inside a container. kind-cluster/create.sh and
# test/end-to-end-test.sh start this script, in the container where they run. On the
# Docker host itself, kubectl already reaches the cluster, and this script changes nothing.
#
#   connect-container.sh CLUSTER_NAME
#
# kind writes a kubeconfig that points at 127.0.0.1. In a container, such as the Dev
# Container, that address is the container itself and not the cluster. So the container
# joins the cluster's Docker network and gets a kubeconfig that points at the node.
#
# In the Dev Container, the first run of kind-cluster/create.sh starts this script, because
# the cluster's Docker network exists only once the cluster does.
set -euo pipefail

# The script stops at the first command that fails, and says where.
trap 'echo "kind-cluster/connect-container.sh stopped: the command at line $LINENO failed" >&2' ERR

cluster_name=$1

if docker container inspect "$HOSTNAME" >/dev/null 2>&1; then
  networks=$(docker container inspect "$HOSTNAME" --format '{{json .NetworkSettings.Networks}}')
  if ! grep -q '"kind"' <<<"$networks"; then
    docker network connect kind "$HOSTNAME"
  fi
  kind export kubeconfig --name "$cluster_name" --internal --quiet
fi
