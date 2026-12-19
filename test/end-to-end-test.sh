#!/usr/bin/env bash
# The end-to-end test of Polder. It publishes the app of examples/python-app through
# polder-server, approves the publish as a person does, then makes ten checks on the cluster.
# It prints one line per check and fails if one check is wrong.
#
# A developer or CI starts it. It runs in one of three places:
#
#   - This repository's Dev Container, which installs the tools that the script needs.
#   - A Linux computer where docker, kind, kubectl and curl are installed.
#   - A container of the image of kind-cluster/Dockerfile, on a computer that has Docker
#     and no other tool. CI runs it this way, with the command at the top of that file.
#
# It needs the cluster that kind-cluster/create.sh creates. It tests polder-server and the
# egress proxy that create.sh put in that cluster. After a change to their code, run
# create.sh again before the test.
#
#   kind-cluster/create.sh
#   test/end-to-end-test.sh
set -euo pipefail
cd "$(dirname "$0")/.."

# The script stops at the first command that fails, and says where.
trap 'echo "test/end-to-end-test.sh stopped: the command at line $LINENO failed" >&2' ERR

cluster_name=polder

# Lets kubectl reach the cluster when this script runs in a container, such as the Dev
# Container.
kind-cluster/connect-container.sh "$cluster_name"

app_name=end-to-end-test-app
app_namespace=app-$app_name
# The app's image repository, at the registry's address on the Docker host. kind publishes
# the registry's port there, as kind-cluster/kind.yaml sets it.
app_image_name=localhost:8902/apps/$app_name:test

# The two hosts that the example app calls. Its contract declares the first one only.
declared_host=api.github.com
undeclared_host=example.com
# The host name at which a pod reaches the cluster's API. The sixth check asks the egress
# proxy for a tunnel to it.
cluster_api_host=kubernetes.default.svc

# The port of the page of metrics of polder-server, and of an egress proxy. Each one is
# the default of its program.
server_metrics_port=8910
egress_proxy_metrics_port=3129

# Every kubectl call names the cluster, so that it never reaches another one.
k() { kubectl --context "kind-$cluster_name" "$@"; }

# read_metrics prints the page of metrics of a Deployment: read_metrics NAMESPACE
# DEPLOYMENT PORT. The page is at the loopback address of the pod, where only kubectl
# port-forward reaches it. kubectl opens a free port at the address 127.0.0.1, and prints
# its number in its first line. A page that cannot be read prints nothing, and the check
# that reads it fails.
read_metrics() {
  local port_forward_output port_forward_pid local_port=
  port_forward_output=$(mktemp)
  # kubectl is started without k, so that the process to stop below is kubectl itself.
  kubectl --context "kind-$cluster_name" --namespace "$1" \
    port-forward "deployment/$2" ":$3" >"$port_forward_output" 2>&1 &
  port_forward_pid=$!
  # kubectl needs a moment to open the port.
  for _ in $(seq 100); do
    local_port=$(sed --quiet 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) .*/\1/p' \
      "$port_forward_output")
    [ -n "$local_port" ] && break
    sleep 0.1
  done
  curl --silent "http://127.0.0.1:$local_port/metrics" || true
  kill "$port_forward_pid"
  wait "$port_forward_pid" 2>/dev/null || true
  rm "$port_forward_output"
}

# published_count prints how many apps polder-server has published since it started, as
# its page of metrics counts them.
published_count() {
  read_metrics polder-system polder-server "$server_metrics_port" |
    sed --quiet 's/^polder_server_publishes_total{result="published"} //p'
}

# Two ports of the kind node. The gateway listens on port 30080, as kind-cluster/gateway.yaml
# sets it. polder-server listens on port 30090, as kind-cluster/polder-server.yaml sets it.
# Kubernetes gives the node's address.
node_address=$(k get nodes --output \
  jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
gateway_url=http://$node_address:30080
app_api_url=http://$node_address:30090/apps/$app_name
console_url=http://$node_address:30090/console/apps
console_approvals_url=http://$node_address:30090/console/approvals

# Polder does not build an app's image. The test builds the image of the example app and
# pushes it to Polder's registry, as the person who publishes an app does. After the push,
# docker gives the image's name with its digest: the digest follows the "@".
docker build --quiet --tag "$app_image_name" examples/python-app
docker push --quiet "$app_image_name"
app_image_name_with_digest=$(docker inspect --format '{{index .RepoDigests 0}}' "$app_image_name")
app_image_digest=${app_image_name_with_digest#*@}

# The app of an earlier run is deleted, so that this run starts new pods: the app's from the
# image that was just pushed, and the egress proxy's from the image that is in the node now.
k delete namespace "$app_namespace" --ignore-not-found

# The test's contract declares the host that the example's contract declares, and the
# cluster's API. A hostile app declares such a host, and the sixth check needs it.
contract="{\"schema_version\": 1, \"egress\": [
  {\"destination\": \"$declared_host\"},
  {\"destination\": \"$cluster_api_host\"}
]}"
# The time and the count before the publish. The eighth check reads the log lines that
# polder-server writes after that time, and the ninth check wants a larger count.
publish_time=$(date --utc +%Y-%m-%dT%H:%M:%SZ)
published_count_before=$(published_count)
publish_answer=$(curl --silent --show-error --fail-with-body --request PUT \
  --header 'Content-Type: application/json' \
  --data "{\"image_digest\": \"$app_image_digest\", \"contract\": $contract}" \
  "$app_api_url")

# The publish must wait for approval, because every host of an app that is not published
# is new. The answer gives the URL of the page of the PublishRequest, which ends with the
# ID of the PublishRequest.
publish_request_id=$(sed --quiet \
  's|.*"approval_url":"[^"]*/approvals/\([^"/]*\)".*|\1|p' <<<"$publish_answer")
if [ -z "$publish_request_id" ]; then
  echo "the publish did not wait for approval: $publish_answer"
  exit 1
fi
# Reads what the cluster holds before the approval, for the tenth check.
namespace_before_approval=$(k get namespace "$app_namespace" --ignore-not-found --output name)
app_status_before_approval=$(curl --silent "$app_api_url")
# The test approves its own PublishRequest, with the request that the button "Approve and
# publish" of the console sends.
curl --silent --show-error --fail --request POST \
  "$console_approvals_url/$publish_request_id/approve" >/dev/null

app_status=
for _ in $(seq 120); do
  app_status=$(curl --silent "$app_api_url")
  case "$app_status" in
    *'"phase":"running"'* | *'"phase":"cannot start"'*) break ;;
  esac
  sleep 1
done
case "$app_status" in
  *'"phase":"running"'*) ;;
  *)
    echo "the app does not run: $app_status"
    exit 1
    ;;
esac

# The app's page, through the gateway. For a few seconds after the app is ready, the
# gateway answers 404 or 500. So curl tries again after any failure.
page=$(curl --silent --fail --retry 30 --retry-delay 1 --retry-all-errors \
  --header "Host: $app_name.localhost" "$gateway_url/")

failed=0
report() {
  if [ "$1" = ok ]; then
    echo "ok    $2"
  else
    echo "FAIL  $2"
    failed=1
  fi
}

# 1. A call to a declared host passes. The app's page says what happened to that call.
if grep --quiet "The call passed. $declared_host answered" <<<"$page"; then
  report ok "a declared call passes: $declared_host answered through the egress proxy"
else
  report fail "a declared call passes: the app's page does not say so for $declared_host"
fi

# 2. Security: the egress proxy refuses a call to an undeclared host. The app's page gives
# the egress proxy's answer on the line after the host's name.
if grep --after-context=1 "^$undeclared_host, not declared" <<<"$page" |
  grep --quiet "403 Forbidden"; then
  report ok "an undeclared call is refused: the egress proxy answered 403 for $undeclared_host"
else
  report fail "an undeclared call is refused: the app's page shows no 403 for $undeclared_host"
fi

# 3. Security: a call that skips the egress proxy goes nowhere. The app cannot look up a
# name, so the address is looked up here. The app's pod then opens a connection straight
# to it.
address=$(getent ahostsv4 "$declared_host" | awk 'NR == 1 { print $1 }')
answer=$(k --namespace "$app_namespace" exec deployment/app -- python -c "
import socket
try:
    socket.create_connection(('$address', 443), timeout=5)
    print('connected')
except TimeoutError:
    print('no answer')
except OSError as error:
    print(error)
")
skip="a call that skips the egress proxy goes nowhere"
if [ -n "$address" ] && [ "$answer" = "no answer" ]; then
  report ok "$skip: $declared_host at $address did not answer"
else
  report fail "$skip: the app's pod got '$answer' from $declared_host at '$address'"
fi

# 4. Security: polder-server cannot change an object in a namespace that is not an app's. The
# check asks the cluster's API, as the service account of polder-server, to create a
# ConfigMap in a dry run, which creates nothing. The cluster's API must refuse it in the
# namespace kube-system and accept it in the app's namespace. It applies a new admission
# policy a few seconds after kind-cluster/create.sh creates it, so the first request is
# tried again. The check does not try a PublishRequest object, which the policy lets pass.
server_account=system:serviceaccount:polder-system:polder-server
refusal_sentence='polder-server writes only a PublishRequest object, or an object in a'
refusal_sentence+=' namespace whose name starts with "app-"'
for _ in $(seq 30); do
  outside=$(k --as="$server_account" --namespace kube-system \
    create configmap end-to-end-test-check --dry-run=server 2>&1 || true)
  case "$outside" in
    *"$refusal_sentence"*) break ;;
  esac
  sleep 1
done
inside=$(k --as="$server_account" --namespace "$app_namespace" \
  create configmap end-to-end-test-check --dry-run=server 2>&1 || true)
outside_namespaces="polder-server changes nothing in a namespace that is not an app's"
if [[ "$outside" == *"$refusal_sentence"* && "$inside" == *"created (server dry run)"* ]]; then
  report ok "$outside_namespaces: the cluster's API refused a ConfigMap in kube-system"
else
  report fail "$outside_namespaces: kube-system gave '$outside', $app_namespace gave '$inside'"
fi

# 5. Security: no pod reaches the registry. The check starts a pod in the namespace
# default, where no network rule applies to a pod. The pod tries to connect to the registry,
# at the registry's Service and at the registry's port on the node. It must get no answer.
# The pod then connects to the cluster's API, and this time it must get an answer. That
# proves that the pod's network works. If it did not work, the pod would get no answer from
# the registry either, and the check would pass for the wrong reason.
registry_address=$(k --namespace polder-system get service registry --output \
  jsonpath='{.spec.clusterIP}')
cluster_api_address=$(k --namespace default get service kubernetes --output \
  jsonpath='{.spec.clusterIP}')
# The pod runs the image of the example app, because that image has Python.
app_image=$(k --namespace "$app_namespace" get deployment app --output \
  jsonpath='{.spec.template.spec.containers[0].image}')
k --namespace default delete pod end-to-end-test-registry-check --ignore-not-found
answers=$(k --namespace default run end-to-end-test-registry-check --quiet --rm --stdin \
  --restart=Never --image="$app_image" -- python -c "
import socket
for address, port in [
    ('$registry_address', 5000),
    ('$node_address', 30092),
    ('$cluster_api_address', 443),
]:
    try:
        socket.create_connection((address, port), timeout=5).close()
        print('connected')
    except TimeoutError:
        print('no answer')
    except OSError as error:
        print(error)
" | paste --serial --delimiters=,)
no_pod="no pod reaches the registry"
if [ "$answers" = "no answer,no answer,connected" ]; then
  report ok "$no_pod: a pod got no answer at its Service and at its port on the node"
else
  report fail "$no_pod: the Service, the node's port and the cluster's API gave '$answers'"
fi

# 6. Security: the egress proxy opens no tunnel to an address inside the cluster, which
# stops server-side request forgery (SSRF). The app's pod asks its egress proxy for a
# tunnel to the cluster's API, which the test's contract declares. It must get no answer:
# the network rule lets the egress proxy's pod connect to a public address only. The first
# check is the control. There the same egress proxy opened a tunnel to a public address,
# and that proves that its network works.
answer=$(k --namespace "$app_namespace" exec deployment/app -- python -c "
import os, socket, urllib.parse
egress_proxy = urllib.parse.urlsplit(os.environ['HTTPS_PROXY'])
request = 'CONNECT $cluster_api_host:443 HTTP/1.1\r\nHost: $cluster_api_host:443\r\n\r\n'
try:
    connection = socket.create_connection((egress_proxy.hostname, egress_proxy.port), timeout=5)
    connection.sendall(request.encode())
    print(connection.recv(100).decode().splitlines()[0])
except TimeoutError:
    print('no answer')
except OSError as error:
    print(error)
")
no_tunnel="the egress proxy opens no tunnel to the cluster's API"
if [ "$answer" = "no answer" ]; then
  report ok "$no_tunnel: a tunnel to $cluster_api_host got no answer"
else
  report fail "$no_tunnel: a tunnel to $cluster_api_host got '$answer'"
fi

# 7. The console shows the app. The list of apps must hold a link named after the app, and
# the app's page must list the host that the test's contract declares. A page that
# polder-server does not give leaves its variable empty, and the check fails. The check reads
# the HTML. It does not prove how a browser shows the pages.
app_list=$(curl --silent --fail "$console_url" || true)
app_page=$(curl --silent --fail "$console_url/$app_name" || true)
console="the console shows the app"
if grep --quiet ">$app_name</a>" <<<"$app_list" &&
  grep --quiet "<li>$declared_host<" <<<"$app_page"; then
  report ok "$console: the list of apps names $app_name, and its page names $declared_host"
else
  report fail "$console: the list of apps lacks $app_name, or its page lacks $declared_host"
fi

# 8. The log lines tell the publish and the calls. The log of polder-server must hold the
# line of this publish, with the app's name and the image digest. The log of the app's
# egress proxy must hold the line of the declared call, with 200, and the line of the
# undeclared call, with 403.
server_log=$(k --namespace polder-system logs deployment/polder-server \
  --since-time "$publish_time")
egress_proxy_log=$(k --namespace "$app_namespace" logs deployment/egress-proxy)
publish_line="\"msg\":\"polder-server published an app\",\"app_name\":\"$app_name\""
publish_line="$publish_line,\"image_digest\":\"$app_image_digest\""
passed_call_line="\"http.response.status_code\":200,\"server.address\":\"$declared_host\""
refused_call_line="\"http.response.status_code\":403,\"server.address\":\"$undeclared_host\""
log_lines="the log lines tell the publish and the calls"
if grep --quiet --fixed-strings "$publish_line" <<<"$server_log" &&
  grep --quiet --fixed-strings "$passed_call_line" <<<"$egress_proxy_log" &&
  grep --quiet --fixed-strings "$refused_call_line" <<<"$egress_proxy_log"; then
  report ok "$log_lines: one line for the publish, one for each of the two calls"
else
  report fail "$log_lines: the line of the publish or the line of a call is missing"
fi

# 9. The metrics count the publish and the calls. The page of polder-server must count
# more published apps than before the publish. The page of the app's egress proxy must
# count a call with the code 200 and a call with the code 403.
published_count_after=$(published_count)
egress_proxy_metrics=$(read_metrics "$app_namespace" egress-proxy "$egress_proxy_metrics_port")
metrics="the metrics count the publish and the calls"
if [ -n "$published_count_before" ] && [ -n "$published_count_after" ] &&
  [ "$published_count_after" -gt "$published_count_before" ] &&
  grep --quiet '^polder_egress_proxy_calls_total{code="200"} [1-9]' <<<"$egress_proxy_metrics" &&
  grep --quiet '^polder_egress_proxy_calls_total{code="403"} [1-9]' <<<"$egress_proxy_metrics"; then
  report ok "$metrics: $published_count_after published apps, and the two calls by code"
else
  report fail "$metrics: polder-server counts '$published_count_after' published apps after \
'$published_count_before', or the egress proxy lacks a call"
fi

# 10. Security: a publish with a new host publishes nothing before a person approves.
# Before the test approved, the cluster must have held no namespace for the app, and the
# app's status must have given the phase "waiting for approval". The check does not prove
# that a published app keeps its contract when a publish adds a host.
waits="a publish with a new host waits for approval"
if [ -z "$namespace_before_approval" ] &&
  [[ "$app_status_before_approval" == *'"phase":"waiting for approval"'* ]]; then
  report ok "$waits: before the approval, the cluster held no namespace for $app_name"
else
  report fail "$waits: before the approval, the cluster held '$namespace_before_approval', \
and the status was '$app_status_before_approval'"
fi

exit $failed
