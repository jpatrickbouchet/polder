#!/usr/bin/env bash
# Creates the kind cluster that Polder runs on: one node, with Calico, the gateway,
# polder-server and the registry. It needs docker, kind and kubectl. Install them yourself, or
# work in this repository's Dev Container, which installs them.
#
#   kind-cluster/create.sh               creates the cluster
#   kind delete cluster --name polder    deletes it
#
# The script is safe to run again. A step whose result is already there does nothing.
#
# RESTRICTED=1 kind-cluster/create.sh is for a Docker whose containers have no kernel log and
# cannot pull images. It adds one mount to the kind node, and it puts the images in the
# node with kind-cluster/restricted/load-images.sh.
set -euo pipefail
cd "$(dirname "$0")"

name=polder
node=$name-control-plane

# Calico's manifest, at the commit of its release v3.33.1. A tag can be moved to other
# content and a commit cannot.
calico=https://raw.githubusercontent.com/projectcalico/calico/d95e175f6be5a0e8ed29645ac8faedf08bd800e7/manifests/calico.yaml

# The types of the Gateway API, in the version that Traefik v3.7.19 supports. The file is a
# download of a release, which can be replaced by other content. So its checksum is checked.
gateway_api=https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.3/standard-install.yaml
gateway_api_sha256=356c2b8e286a964dc20995435659ad1095386329974793af10bbfe3eff977fe5

# Prints the config that kind gets: kind.yaml, and one mount under its node with
# RESTRICTED=1.
kind_config() {
  cat kind.yaml
  if [ -n "${RESTRICTED:-}" ]; then
    # The kubelet reads the kernel log at /dev/kmsg and does not start without it.
    cat <<'EOF'
    extraMounts:
      - hostPath: /dev/null
        containerPath: /dev/kmsg
EOF
  fi
}

if ! kind get clusters 2>/dev/null | grep -qx "$name"; then
  kind_config | kind create cluster --name "$name" --config -
fi

# Lets kubectl reach the cluster when this script runs in a container, such as the Dev
# Container.
./connect-container.sh "$name"

# Every kubectl call names the cluster, so that it never reaches another one.
k() { kubectl --context "kind-$name" "$@"; }

manifest=$(mktemp)
trap 'rm -f "$manifest"' EXIT
curl -fsSL "$calico" -o "$manifest"

if [ -n "${RESTRICTED:-}" ]; then
  restricted/load-images.sh "$node" "$manifest" gateway.yaml registry.yaml
fi

k apply -f "$manifest"

# The node is ready when Calico runs on it.
k -n kube-system rollout status daemonset/calico-node --timeout=300s
k -n kube-system rollout status deployment/calico-kube-controllers --timeout=300s
k wait --for=condition=Ready nodes --all --timeout=300s
k get nodes

curl -fsSL "$gateway_api" -o "$manifest"
echo "$gateway_api_sha256  $manifest" | sha256sum --check --quiet
# The file is too large for a plain "kubectl apply".
k apply --server-side -f "$manifest"
k wait --for=condition=Established --timeout=60s \
  crd/gatewayclasses.gateway.networking.k8s.io crd/gateways.gateway.networking.k8s.io

k apply -f gateway.yaml
k -n polder-gateway rollout status deployment/gateway --timeout=300s
k -n polder-gateway wait --for=condition=Programmed gateway/apps --timeout=60s

# Polder's own images are built from this repository and put in the kind node: polder-server,
# and the egress proxy that polder-server gives to each app.
docker build --quiet --file ../cmd/polder-server/Dockerfile --tag polder-server:dev ..
docker build --quiet --file ../cmd/polder-egress-proxy/Dockerfile --tag polder-egress-proxy:dev ..
kind load docker-image polder-server:dev polder-egress-proxy:dev --name "$name"

k apply -f custom-resource-definitions.yaml
k wait --for=condition=Established --timeout=60s crd/publishrequests.polder.jpbouchet.com

k apply -f polder-server.yaml
# A pod that runs keeps the image that it started from. The restart starts a pod from the
# image that was just put in the node.
k -n polder-system rollout restart deployment/polder-server
k -n polder-system rollout status deployment/polder-server --timeout=300s

k apply -f registry.yaml
k -n polder-system rollout status statefulset/registry --timeout=300s

# A pod names the registry registry.polder-system.svc:5000, and the node pulls an image
# under that same name. The node cannot look up the name of a Service. So this file gives
# the node's containerd the address of the registry's Service.
registry_address=$(k -n polder-system get service registry --output jsonpath='{.spec.clusterIP}')
node_registry_folder=/etc/containerd/certs.d/registry.polder-system.svc:5000
docker exec "$node" mkdir -p "$node_registry_folder"
echo "server = \"http://$registry_address:5000\"" |
  docker exec --interactive "$node" cp /dev/stdin "$node_registry_folder/hosts.toml"
