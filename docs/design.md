# Design

## Overview

Polder runs in a Kubernetes cluster of its own.

Today, Polder comes with one cluster configuration: a [kind](https://kind.sigs.k8s.io/)
cluster on one computer. kind runs each node of a cluster as a Docker container.
Configurations for other clusters are coming.

Each app published with Polder:

- runs in a namespace of its own
- is currently sandboxed in a container, with strict restrictions (stronger sandboxes are
  coming)
- comes with a contract: a short JSON file that lists the hosts the app may call
- gets an egress proxy of its own: a proxy that lets the app call only the hosts of its
  contract

A person approves each new host of a contract before the app can call it.

People use Polder in three journeys:

- **Build an app.** A person asks a coding assistant to create an app for Polder. The MCP
  server gives the assistant a guide to build the app the way Polder needs.
- **Publish an app.** The assistant asks Polder to publish the app. When the app asks to
  call a new host, a person approves it in Polder's console first.
- **Open an app.** People open the published app in a browser.

The diagram shows the components of the three journeys.

```mermaid
flowchart LR
    assistant["Coding assistant"]
    httpClient["HTTP client, such as curl"]
    person["Browser"]
    host["Host named in the app's contract"]

    subgraph cluster["Kubernetes cluster"]
        subgraph polderServer["polder-server"]
            mcpServer["MCP server"]
            httpAPI["HTTP API"]
            console["Console"]
        end
        kubernetesAPI["Kubernetes's API"]
        registry["Distribution, the registry"]
        node["Node of the cluster"]
        gateway["Traefik, the gateway"]
        subgraph appNamespace["Namespace of one published app"]
            app["App"]
            egressProxy["polder-egress-proxy"]
        end
    end

    assistant -- "reads the guide" --> mcpServer
    assistant -- "pushes the app's image, with Docker" --> registry
    assistant -- "publishes the app" --> mcpServer
    httpClient -- "publishes the app" --> httpAPI
    person -- "approves the app's hosts" --> console
    polderServer -- "reads and writes the apps' objects" --> kubernetesAPI
    node -- "reads which pods to run" --> kubernetesAPI
    node -- "pulls the app's image" --> registry
    gateway -- "reads the apps' routes" --> kubernetesAPI
    person -- "opens the app" --> gateway
    gateway -- "forwards the request" --> app
    app -- "asks to connect to a host" --> egressProxy
    egressProxy -- "connects to the host" --> host
```

### Core components of Polder

| Component | What it does | Code |
|---|---|---|
| `polder-server` | Serves the MCP server, the HTTP API and the console, and publishes the apps | `cmd/polder-server`, `internal/api`, `internal/console`, `internal/deploy` |
| `polder-egress-proxy` (one per published app) | Lets its app call only the hosts of the app's contract | `cmd/polder-egress-proxy`, `internal/egressproxy` |
| Traefik | Forwards each request for an app to that app | Open source: [`traefik/traefik`](https://github.com/traefik/traefik) |
| Distribution | Stores the image of each app | Open source: [`distribution/distribution`](https://github.com/distribution/distribution) |
| Kubernetes's API | Stores every object of Polder and of its apps | Open source: [`kubernetes/kubernetes`](https://github.com/kubernetes/kubernetes) |

## Installing Polder

Polder runs in a Kubernetes cluster of its own. To install Polder is to create a new
cluster from one of the cluster configurations of this repository. Polder is not installed into a
cluster that already exists.

Polder's security depends on how the cluster is set up: its network plugin, its pod
settings, its admission policy and its gateway.

Each cluster configuration is code, in this repository. Today there is one, for a kind
cluster on one computer, in the folder `kind-cluster`. Configurations for other clusters
are coming.

Polder installs in two namespaces of its own: `polder-system`, with `polder-server` and the
registry, and `polder-gateway`, with Traefik.

Each published app adds a namespace of its own, `app-APP_NAME`, with the app and its
egress proxy.

Polder also adds objects that are in no namespace:

- the definition of `PublishRequest`, the kind of object that holds a publish while it
  waits for an approval
- the ClusterRoles of `polder-server` and Traefik, and their bindings
- the ValidatingAdmissionPolicy of `polder-server`, and its binding
- the GatewayClass of Traefik, and the definitions of the Gateway API's objects

[`kind-cluster/README.md`](../kind-cluster/README.md) says how to create the kind cluster,
and at which addresses it serves Polder.

## Building an app (detailed flow)

This section shows how a coding assistant writes an app, builds its image and pushes the
image to Polder's registry.

```mermaid
sequenceDiagram
    autonumber
    actor person as Person who publishes
    participant assistant as Coding assistant
    participant docker as Docker, on the person's computer
    participant mcpServer as MCP server of polder-server
    participant registry as Distribution, the registry

    person->>assistant: asks it to create an app
    assistant->>mcpServer: reads the guide
    assistant->>assistant: writes the code, the Dockerfile and the contract
    assistant->>docker: builds the app's image
    assistant->>docker: pushes the app's image
    docker->>registry: sends the image's layers
    registry->>docker: answers with the image's digest
    docker->>assistant: gives the image's digest
```

`polder-server` never receives the image. Docker pushes it to the registry.

An assistant that cannot run Docker asks the person to run the same commands.

## Publishing an app (detailed flow)

This section shows how Polder checks an app, asks a person to approve its new hosts, and
creates the app in Kubernetes.

```mermaid
sequenceDiagram
    autonumber
    actor person as Person who publishes
    participant assistant as Coding assistant
    box polder-server
        participant mcpServer as MCP server
        participant console as Console
        participant deployer as Deployer
    end
    participant kubernetesAPI as Kubernetes's API
    participant node as Node of the cluster
    participant registry as Distribution, the registry

    rect rgba(128, 128, 128, 0.1)
    Note over assistant, kubernetesAPI: Checks of the publish, and comparison of its hosts
    assistant->>mcpServer: publishes the app's name, digest and contract
    mcpServer->>mcpServer: checks the name, the digest and the contract
    mcpServer->>deployer: asks to publish the app
    deployer->>kubernetesAPI: deletes the app's older PublishRequest objects
    deployer->>kubernetesAPI: reads the contract of the published app, if the new one names a host
    end

    rect rgba(128, 128, 128, 0.1)
    Note over person, kubernetesAPI: Approval, only when the contract adds a host
    deployer->>kubernetesAPI: creates a PublishRequest
    mcpServer->>assistant: answers with the URL of the approval page
    assistant->>person: gives the URL of the approval page
    person->>console: clicks "Approve and publish"
    console->>deployer: asks to publish the app of the PublishRequest
    deployer->>kubernetesAPI: reads the PublishRequest
    console->>console: checks the name, the digest and the contract again
    end

    rect rgba(128, 128, 128, 0.1)
    Note over assistant, kubernetesAPI: Creation of the app's objects
    deployer->>kubernetesAPI: applies the namespace app-APP_NAME and its NetworkPolicies
    deployer->>kubernetesAPI: applies the ConfigMap named contract, and the egress proxy's Deployment and Service
    deployer->>kubernetesAPI: applies the app's Deployment, Service and HTTPRoute
    deployer->>kubernetesAPI: deletes the app's PublishRequest objects, after an approval
    console->>person: shows the page of the app, after an approval
    mcpServer->>assistant: answers that the app is published, without an approval
    end

    rect rgba(128, 128, 128, 0.1)
    Note over assistant, registry: Pods of the app and of its egress proxy, run by the node
    node->>kubernetesAPI: reads which pods to run
    node->>registry: pulls the app's image
    node->>node: runs the app's pod and its egress proxy's pod
    assistant->>mcpServer: reads the app's status, until the app runs
    end
```

The deployer is the code of `polder-server` that talks to Kubernetes's API, in
`internal/deploy`.

A `PublishRequest` holds a publish while the publish waits for an approval.

"Applies" creates an object, or updates it for a new version of the app.

A refusal deletes the `PublishRequest`. The published version of the app, if there is
one, keeps running.

An HTTP client publishes the same way, with `PUT /apps/APP_NAME` on the HTTP API.

## Opening an app (detailed flow)

This section shows how a request reaches an app, and how the app calls a host.

```mermaid
sequenceDiagram
    autonumber
    actor person as Browser
    participant gateway as Traefik, the gateway
    participant app as App
    participant egressProxy as polder-egress-proxy
    participant dns as Cluster's DNS
    participant host as Host named in the app's contract

    person->>gateway: opens the app's URL
    gateway->>app: forwards the request
    app->>egressProxy: asks for a tunnel to a host, on port 443
    alt the contract names the host
        egressProxy->>dns: looks up the host
        egressProxy->>host: opens the tunnel
        app->>host: calls the host, through the tunnel
    else the contract does not name the host
        egressProxy->>app: answers 403
    end
    app->>gateway: answers the request
    gateway->>person: answers the request
```

Each app has a URL of its own. On the kind cluster, it is `http://APP_NAME.localhost:8901`.

## Sandboxing (per app)

Currently, each app runs in a container with strict restrictions (stronger sandboxes are
coming).

The container does not run as root, and it cannot gain extra privileges. A seccomp
profile limits the system calls that it can make. Kubernetes's `restricted` level, the
strictest of its Pod Security Standards, enforces these rules on the app's pod, among
others.

The app's pod holds no credential for Kubernetes's API.

Kubernetes NetworkPolicies decide which connections the app's pod may open and accept.
Every other connection is dropped.

The app can connect only to its egress proxy.

The app cannot look up a name, so it cannot hide data in a lookup.

The app cannot reach another app, Kubernetes's API, `polder-server` or the registry.

Only Traefik, the gateway, can connect to the app.

The NetworkPolicies hold only if the cluster's network plugin enforces them.

`polder-server` writes the app's NetworkPolicies from
[`internal/deploy/manifests/app-namespace.yaml`](../internal/deploy/manifests/app-namespace.yaml).

On the kind cluster, the network plugin is Calico, which
[`kind-cluster/create.sh`](../kind-cluster/create.sh) installs.

## Egress proxy (per app)

Each app has an egress proxy of its own, in a pod of its own. It lets the app call only
the hosts of the app's contract.

The contract is a JSON file, `polder.contract.json`, in the app's folder:

```json
{
  "schema_version": 1,
  "egress": [
    { "destination": "api.github.com" }
  ]
}
```

The egress proxy opens a tunnel only to a host that the contract names, on port 443. It
answers `403` to any other host or port.

It can connect only to the cluster's DNS and to public addresses, so it cannot reach a
host at a private address, as most hosts inside an organization's network are.

It does not open the encryption. It sees the host's name and port, and not the content of
the requests.

It sets no limit on the duration of a tunnel, its bytes or the number of tunnels.

Its code is in [`internal/egressproxy`](../internal/egressproxy).

## Access control

Polder does not check who uses it yet.

Anyone who reaches `polder-server` can publish an app, approve or refuse a new host, and
read every app's name, hosts and image digest.

Anyone who reaches the registry can push or read an image.

Anyone who reaches Traefik can open an app.

`polder-server` is the only component of Polder that creates objects in Kubernetes. A
ValidatingAdmissionPolicy keeps its writes in the namespaces of apps, except for the
`PublishRequest` objects, which are in no namespace. It cannot read a Secret.

Traefik can read the Secrets of every namespace. Polder keeps no Secret in the cluster.

On the kind cluster, Docker opens the ports of `polder-server`, the registry and Traefik on
the address `127.0.0.1` of the Docker host only. So only a program on the Docker host can
reach them, or a container on the Docker network of the kind node.

On the kind cluster, the rights of `polder-server` and Traefik are defined in
[`kind-cluster/polder-server.yaml`](../kind-cluster/polder-server.yaml) and
[`kind-cluster/gateway.yaml`](../kind-cluster/gateway.yaml).

## Logging

`polder-server` and each egress proxy write one JSON object per line, on standard error.
Nothing gathers the lines yet.

`polder-server` writes a line for each HTTP request, each publish, each approval, and each
failure of the cluster.

The egress proxy writes a line for each call of its app, once the call is over. The line
holds the host, the status code, the duration, and the bytes in each direction.

A line holds an app's name, a digest or a host only once it is checked. Otherwise a caller
could write very large lines, which fill the node's disk. The line of a request holds its
path as the caller sent it, and Go's server limits the size of that path.

No line holds the body of a request, the contract or a header.

No line says who published.

[Logs and metrics](logs-and-metrics.md) says how to read the lines.

## Metrics

`polder-server` and each egress proxy serve their metrics at `/metrics`, in the Prometheus
format. Nothing gathers them yet.

Each of them serves that page on `127.0.0.1`, inside its own pod, so no other pod can read
it.

`polder-server` counts the publishes by result: published, waiting, refused or failed. It
also measures the duration of each HTTP request.

The egress proxy counts the calls of its app by status code, and the tunnels that are
open. It measures the duration of each tunnel, and the bytes in each direction.

No label holds a host or an app's name. Each new value of a label takes memory, so a
caller could make the program run out of memory.

[Logs and metrics](logs-and-metrics.md) says how to read the metrics.
