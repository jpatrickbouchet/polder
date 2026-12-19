# kind cluster

The kind cluster is a small Kubernetes cluster, with Polder in it, that runs on your
computer. It is the first cluster configuration, for trying Polder and for working on its
code. Configurations at a cloud provider come later.

[kind](https://kind.sigs.k8s.io/) is a tool that runs each node of a Kubernetes cluster as
a Docker container. The script `create.sh`, in this folder, creates the cluster with kind.
The script runs in a container too, so Docker is the only tool you need.

## What runs in the cluster

The cluster has one node. The script installs three of Polder's parts in it:

- **`polder-server`**, which publishes the apps and serves the console.
- **A gateway**, which passes each request to the right app.
- **A registry**, which stores the images of the apps.

Each app published with Polder then runs in the cluster too. Calico, the cluster's network
plugin, enforces the network rules that limit what each app can reach.

## Addresses

Polder does not check yet who uses it, so anyone who can reach it can publish an app and
approve its hosts. That is why Docker opens the cluster's ports on `127.0.0.1` only, so
that other computers cannot connect to them.

On your computer, the addresses are:

- **`http://127.0.0.1:8900`**: `polder-server`, with its HTTP API, its MCP server at
  `/mcp`, and the console.
- **`http://APP_NAME.localhost:8901`**: a published app, where `APP_NAME` is the app's
  name.
- **`localhost:8902`**: the registry. You push an app's image to it with `docker push`.

## Create the cluster

Run these two commands from the root of a clone of this repository (they take a few
minutes the first time):

```sh
docker build --file kind-cluster/Dockerfile --tag polder-kind-cluster .
docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock polder-kind-cluster
```

The first command builds an image that holds kind, kubectl, the Docker CLI and the script.
The second one runs the script in a container of that image.

The second command mounts the socket of the Docker daemon in the container. With that
socket, the container can start, read and delete every container of the Docker daemon, and
start a container that reads the files of your computer.

CI creates its cluster with these two commands, on Ubuntu.

## Delete the cluster

Run kind in a container of the image `polder-kind-cluster`:

```sh
docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock \
  --entrypoint kind polder-kind-cluster delete cluster --name polder
```
