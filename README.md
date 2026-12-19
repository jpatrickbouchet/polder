# Polder

Polder is a minimal, self-hostable platform that enables people in an organization to
publish small AI-built apps on their own, from a coding assistant over MCP, with sandboxing
and data access control.

> [!NOTE]
> Polder is a personal project at an early stage, built in spare time. It is kept
> minimal on purpose, so that its code is easy to dive into, learn from and change.
>
> Contributions are welcome, but please open an issue before writing any code and opening
> a pull request. The details are in [`CONTRIBUTING.md`](CONTRIBUTING.md).
>
> Also note that I might not reply very fast. I will reply eventually, though.

> [!WARNING]
> Polder has not had a security audit yet, and it may have flaws that nobody has found.
> Use it at your own risk. Under its [license](LICENSE), Polder comes with no warranty,
> and its contributors are not liable for any damage.
>
> Each app is currently sandboxed in a container, with strict restrictions. Stronger
> sandboxes are coming, with gVisor first, then Firecracker. In the meantime, keep a close
> eye on what your apps do and what they connect to.

<img src="docs/images/publish-from-claude-code.gif" alt="In a terminal, Claude Code creates an app that shows the earthquakes of one day on a world map, and publishes it with Polder. In the console, a person approves the one outside host that the app asks to call, huggingface.co, then opens the app in the browser" width="100%">

<img src="docs/images/console-app-list.png" alt="The console's list of apps shows one app, earthquake-map, with the status Running and 1 host that it may call" width="100%">

## Quick start

Today, Polder can only be tried locally, on a [kind](https://kind.sigs.k8s.io/) cluster.
kind is a tool that runs a Kubernetes cluster in Docker containers.

You need Docker and git.

**1. Clone this repository.**

```sh
git clone https://github.com/jpatrickbouchet/polder.git
cd polder
```

**2. Create the cluster on your computer, with Polder in it.** The first time, the two
commands take a few minutes.

```sh
docker build --tag polder-kind-cluster --file kind-cluster/Dockerfile .
docker run --rm --volume /var/run/docker.sock:/var/run/docker.sock polder-kind-cluster
```

**3. Connect your coding assistant to Polder.**

The first command creates a folder for the app, outside the clone. The second one adds
Polder's MCP server to the assistant.

<details open>
<summary>With Claude Code</summary>

```sh
mkdir ~/my-app && cd ~/my-app
claude mcp add --transport http polder http://127.0.0.1:8900/mcp
```

</details>

<details>
<summary>With Codex</summary>

This command comes from Codex's help. It has not been tried with Polder yet.

```sh
mkdir ~/my-app && cd ~/my-app
codex mcp add polder --url http://127.0.0.1:8900/mcp
```

</details>

**4. Ask the assistant to create an app.** For example, give it this request:

```text
Build a small web app that converts an amount between euros, US dollars and British pounds,
with today's exchange rates from the Frankfurter API. Publish it with Polder under the name
currency-converter.
```

The assistant writes the app and asks Polder to publish it. It then gives you the link to
a console page where you approve the hosts that the app asks to call, before Polder
publishes it.

**5. Approve the hosts.** Open the link that the assistant gave you. The page lists each
host that the app asks to call. Click "Approve and publish".

**6. Open your app.** After the approval, the console shows the app's page. Click "Open
the app". The app can take a few seconds to start. Later, you can open it from the
console's list of apps, at `http://127.0.0.1:8900`, or ask the assistant for its URL.

To delete the cluster, see the [`kind-cluster`](kind-cluster/) page. To publish an app
without a coding assistant, see
[Publish an app via the API](docs/publish-an-app-via-api.md).

## Why Polder

People can now build small apps for their team more easily, with AI.

In some organizations, a vendor's platform such as Claude Artifacts or ChatGPT Sites is not
an option, for several reasons:

- They need or want to keep their data on their own infrastructure.
- They want full visibility into how everything runs.
- They want to control the experience, and build for their own needs.

But hosting these apps in-house is not easy. It takes either a conversation with IT for each
app, or a proper setup from IT first. Many people give up, and useful apps are lost.

Polder is here to help by providing four things:

- **Self-hosting.** Polder runs on a dedicated Kubernetes cluster, which an organization can
  host on its own infrastructure. For now, it runs only on [kind](https://kind.sigs.k8s.io/),
  for local trials. Amazon EKS and Google GKE are the next targets.
- **Autonomy and simplicity.** Admins set up Polder once. From then on, people publish apps
  on their own, from their coding assistant, over MCP.
- **Security.** Each app runs in its own sandbox, isolated from the other apps and from
  other systems. An egress proxy blocks every call to a host that was not approved. Next,
  admins will choose which data sources apps may use.
- **Openness.** Polder is open source, and it builds on open standards and open-source
  software. Also, it is not tied to any coding assistant.

## Current features

- **Publish small web apps that can run in a single container.**
- **An MCP server that tells coding assistants how to build an app for Polder, and lets
  them publish apps directly.**
- **Open each published app at its own URL.**
- **Declare the hosts that an app may call.** An egress proxy blocks all other hosts
  automatically.
- **Approve the hosts that an app asks to call, before Polder publishes the app.** A new
  version waits for an approval only when it adds a host.
- **See the published apps in a console**, with the hosts that each one may call.
- **Read the logs and the metrics of `polder-server` and of each app's egress proxy**, with
  a tool such as kubectl. Nothing gathers them in one place yet. The log lines are in JSON,
  with the field names of OpenTelemetry's semantic conventions. The metrics are in the
  Prometheus format. To read them, see [Logs and metrics](docs/logs-and-metrics.md).

## Coming next

1. **A stronger sandbox for each app**, with gVisor first, then with Firecracker microVMs.
2. **A Helm chart that installs Polder on a cluster.** Today a script installs Polder, on
   kind only.
3. **A first cluster configuration at a cloud provider.** Today Polder runs only on kind,
   on one computer.
4. **Sign-in, with OpenID Connect.** Today Polder does not check who publishes an app,
   who approves its hosts or who opens it.
5. **Logs, metrics and traces in one dashboard.** An OpenTelemetry Collector will gather
   them from Polder's own parts, and Grafana will show them.
6. **Data sources that apps can connect to**, such as a database or an API that needs a
   key.
7. **A Kubernetes operator that deploys the apps**, so that `polder-server` needs fewer
   rights on the cluster, and an attack on it can do less harm.

## Supported configurations

Polder runs on Kubernetes. For now, it runs only locally, on kind. The goal is to support
other platforms too, such as Amazon EKS or Google GKE.

| Configuration | Where it runs | Sandbox | Network plugin | What proves it |
|---|---|---|---|---|
| [`kind-cluster`](kind-cluster/) | One computer. kind runs each node as a Docker container | A container, at the `restricted` level of Kubernetes's Pod Security Standards | Calico | The end-to-end test, in CI |

## Documentation

- [Design](docs/design.md): how Polder is installed, how an app is built, published and
  opened, and how each app is sandboxed.
- [Logs and metrics](docs/logs-and-metrics.md): how to read the logs and the metrics of
  `polder-server` and of each app's egress proxy.
- [Egress proxy speed](docs/egress-proxy-speed.md): two benchmarks, their numbers, and how
  to run them.
- [Publish an app via the API](docs/publish-an-app-via-api.md): how to publish the example
  app without a coding assistant.

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) to set up a development environment, run the checks
and open a pull request.

## Security

To report a security problem privately, see [`SECURITY.md`](SECURITY.md).

## License

Polder is under the [Apache License 2.0](LICENSE).
