# Logs and metrics

This page says what Polder's two programs write in their log lines and serve as metrics,
and how to read them. The two programs are:

- **`polder-server`**, Polder's backend. It serves the HTTP API, the MCP server and the
  console, and it publishes the apps.
- **The egress proxy**, one for each app published with Polder. It lets the app call only
  the hosts that the app declared.

Each log line is a JSON object, with the field names of OpenTelemetry's semantic
conventions. Each program serves its metrics as one page in the Prometheus format, on
`127.0.0.1` inside its own pod, so no other pod can read it. Nothing gathers the log
lines or the metrics in one place yet. The [design page](design.md) says what the two
programs write and serve.

Run the commands on this page in the Dev Container. On your own computer, first run
`kind export kubeconfig --name polder`, as [`CONTRIBUTING.md`](../CONTRIBUTING.md) says.

## `polder-server`

`polder-server` writes one line for each HTTP request, and one each time it refuses a
publish, makes it wait for an approval, or publishes an app. It also writes one line for
each error from the cluster. No line holds the body of a request or the app's contract. To
read the lines:

```sh
kubectl -n polder-system logs deployment/polder-server
```

Its metrics give the duration of each HTTP request, the number of publishes by result, and
the metrics of the Go runtime and of the process. To read them, forward the metrics port of
`polder-server` in one terminal, and leave the command running:

```sh
kubectl -n polder-system port-forward deployment/polder-server 8910:8910
```

Then, in a second terminal:

```sh
curl http://127.0.0.1:8910/metrics
```

## Egress proxy of an app

Each app's egress proxy runs in the app's namespace, whose name is `app-` followed by the
app's name. The commands below read the egress proxy of `end-to-end-test-app`. The
end-to-end test publishes that app and checks it. Run the commands after that test.
[`CONTRIBUTING.md`](../CONTRIBUTING.md#end-to-end-test) says how to run it.

The egress proxy writes one line for each call of its app, once the call is over. The line
holds the host that the app asked for, the status code that the egress proxy answered, the
duration of the call in seconds, and the number of bytes sent in each direction. To read
the lines:

```sh
kubectl -n app-end-to-end-test-app logs deployment/egress-proxy
```

The test leaves three lines:

- **`200` for `api.github.com`.** The app declared that host. The line is written
  when the tunnel closes, so it holds the bytes of the whole call.
- **`403` for `example.com`.** The app did not declare that host.
- **`502` for `kubernetes.default.svc`.** The test declares the cluster's API too, and a
  network rule drops the connection. The line is written when the app stops waiting,
  after 5 seconds.

Each time someone opens the app's page, the app calls the first two hosts again, and the
egress proxy writes two more lines.

Its metrics give the number of calls by status code, the number of open tunnels, the
duration of each call that got a tunnel, the number of bytes by direction, and the
metrics of the Go runtime and of the process. To read them, forward the metrics port of the
egress proxy in one terminal, and leave the command running:

```sh
kubectl -n app-end-to-end-test-app port-forward deployment/egress-proxy 3129:3129
```

Then, in a second terminal:

```sh
curl http://127.0.0.1:3129/metrics
```

The names of the egress proxy's own metrics start with `polder_egress_proxy`. No metric
holds a host name. The app chooses its host names, so a metric for each one could make the
egress proxy run out of memory. The log lines say which hosts an app called.
