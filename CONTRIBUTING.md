# Contributing

> [!NOTE]
> Polder is a personal project at an early stage, built in spare time. It is kept
> minimal on purpose, so that its code is easy to dive into, learn from and change.
>
> Contributions are welcome, but please open an issue before writing any code and opening
> a pull request.
>
> Also note that I might not reply very fast. I will reply eventually, though.

## Developer loop

Polder runs on Kubernetes. For local development (and in CI), this project uses
[kind](https://kind.sigs.k8s.io/), which runs a single-node Kubernetes cluster in a Docker
container.

[Tilt](https://tilt.dev/) manages the developer loop. It watches Polder's code. Each time
you save a change, it rebuilds each program that the change affects:

- **`polder-server`.** Tilt compiles the program and copies it into the running
  container. The new program runs a few seconds later.
- **Egress proxy.** Tilt builds its image again and loads it into the cluster. An egress
  proxy that already runs keeps its old image.

## Get set up

Clone this repository, then get set up in one of two ways:

### In the Dev Container

First, install Docker Desktop, and Visual Studio Code with its Dev Containers extension.
Then:

1. Open the root of the clone in Visual Studio Code, and run the command
   **Dev Containers: Reopen in Container**.
2. In a terminal of the Dev Container, create the cluster, then start Tilt:

   ```sh
   kind-cluster/create.sh
   tilt up
   ```

The first time, the script takes a few minutes. Run the other commands on this page in a
terminal of the Dev Container too.

### Directly on your computer (Docker is still needed)

First, install Docker, Go, golangci-lint, kind, kubectl, Tilt, Python, Ruff and mypy. On
Linux, also install a C compiler, which Go's race detector uses. You can find the version
to install in these files:

- `go.mod` for Go.
- `.github/workflows/go-checks.yml` for golangci-lint.
- `.devcontainer/devcontainer.json` for kind and kubectl.
- `.devcontainer/install-tilt.sh` for Tilt.
- `.github/workflows/example-python-app-checks.yml` for Python, Ruff and mypy.

Then, from the root of the clone, create the cluster and start Tilt:

```sh
docker build --file kind-cluster/Dockerfile --tag polder-kind-cluster .
docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock polder-kind-cluster
kind export kubeconfig --name polder
tilt up
```

The first time, the first two commands take a few minutes. The second command mounts the
socket of the Docker daemon in a container.

## Try the developer loop

1. Start Tilt with `tilt up`, if it does not run yet.
   - Check that it runs by opening its web page at `http://localhost:10350`, in a browser
     on the Docker host.
2. Wait until every resource on the page has run. To see what each resource does, read the
   `Tiltfile`.
3. Open the Polder console at `http://127.0.0.1:8900`.
4. In `internal/console/templates/bar-and-menu.html`, change the word "Apps" in the menu,
   and save the file.
5. Tilt's web page shows the update. Then reload the console. Its menu shows the new word.
6. Put the word "Apps" back, and save the file.

To delete the cluster when you are done, stop Tilt with Ctrl-C, then run
`kind delete cluster --name polder`.

## Run the checks

Run the commands below from the root of the clone.

### Go code

```sh
go vet ./...
go test -race ./...
go test -race -run '^$' -bench . -benchtime 1x ./...
golangci-lint run
```

The first two checks run `go vet` and the unit tests. The third one runs each benchmark
once, to check that it still works. It does not detect a benchmark that became slower. To
compare the speed of two versions of the code, see
[Egress proxy speed](docs/egress-proxy-speed.md). The last check runs the linters listed in
`.golangci.yml`, and reports any file that `gofmt` would change.

`.github/workflows/go-checks.yml` runs the same four checks on every pull request.

### End-to-end test

The end-to-end test publishes the example app through `polder-server` and approves it in
the console, as a person would. Then it makes ten checks on the cluster.

First, stop Tilt (because the commands below replace the Deployment of `polder-server`
that Tilt creates, and therefore interfere with it).

Then run these 3 commands (from the Dev Container or not):

```sh
docker build --file kind-cluster/Dockerfile --tag polder-kind-cluster .
docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock polder-kind-cluster
docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock \
  --entrypoint test/end-to-end-test.sh polder-kind-cluster
```

- The first command builds an image with the code of your clone, the script that creates
  the cluster, and the test.
- The second command runs that script in a container. The script builds the images of
  `polder-server` and of the egress proxy from your code, and loads them into the
  cluster. So the test checks your code.
- The third command runs the test in a container. The test ends with ten lines that start
  with `ok`.

The last two commands mount the socket of the Docker daemon in a container. To see what such
a container can do, read the [`kind-cluster`](kind-cluster/) page.

Start Tilt again with `tilt up` to go back to the developer loop.

`.github/workflows/end-to-end-test.yml` runs the same three commands on every pull request.

### About the example app in `examples/python-app`

Run the three checks from the example app's folder:

```sh
cd examples/python-app
ruff format --check
ruff check
mypy .
cd ../..
```

`.github/workflows/example-python-app-checks.yml` runs the same three checks on every
pull request.

## Folders

| Folder | What it holds |
|---|---|
| `cmd/polder-server` | The code that starts `polder-server`, Polder's backend, with its `Dockerfile` and the `Dockerfile.tilt` of its development image |
| `cmd/polder-egress-proxy` | The code that starts the egress proxy, with its `Dockerfile` |
| `internal/api` | The HTTP API, the MCP server and the guide for coding assistants |
| `internal/console` | The console: its pages, its stylesheet and its fonts |
| `internal/deploy` | The code that asks Kubernetes to run an app and reads its status, and the three manifests of an app, in `manifests/` |
| `internal/egressproxy` | The egress proxy's code, with the code that reads an app's contract |
| `kind-cluster` | The script that creates the kind cluster, with the files that it gives to kind and to Kubernetes. Also the `Dockerfile` of an image that holds the script, its tools and the end-to-end test. See its page to create and delete the cluster |
| `examples/python-app` | An example app: its code, its `Dockerfile`, its contract and the settings of Ruff and mypy |
| `test` | The end-to-end test, which needs the cluster |
| `.devcontainer` | The configuration of the Dev Container, and the script that installs Tilt in it |
| `.github/workflows` | The three workflows of CI: the Go checks, the checks of the example app and the end-to-end test |
| `docs` | The design page and the other documentation pages. The README's picture is in `images/` |

## Pull requests

- **Please open an issue before you open a pull request.** Say what you want to change
  and why. That way, you and the maintainer can agree on the change before you implement
  anything, to save as much of your time as possible.
- **Keep each pull request to one topic.** If a change is not needed for that topic, open
  a separate pull request for it.
- **Keep each pull request small and focused.** Smaller pull requests are easier to
  review. If a change is large, split it into several pull requests, and make sure the
  checks pass on each one. The maintainer may ask you to split a pull request that is
  hard to review.
- **Explain what changed and why in the title and the description.** Pull requests are
  squash-merged, so they become the commit message on `main`.
- **Add a test with every change to the code.**
- **Run the checks before you open the pull request.**
