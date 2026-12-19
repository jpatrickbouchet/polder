# How to write an app for Polder

Polder runs small web apps in a Kubernetes cluster. Each app runs behind an egress proxy of
its own. The egress proxy lets a call pass only to the hosts the app has declared.

An app is three things in one directory: the code, a `Dockerfile` and a contract. You
write them, you build the app's image and push it, and you publish the app. The person
you work for approves the hosts that the contract adds, before the app can call them.

## What a Polder app is

A Polder app is a container that follows two rules:

1. **It listens for HTTP on port 8080**, on all interfaces and not only on `127.0.0.1`.
2. **It reaches the outside only by HTTPS, through the proxy that `HTTPS_PROXY` names.**
   Polder sets that variable when it starts the app. Use an HTTP client that reads it.
   Python's `urllib` and `curl` read it by themselves. Check that yours does, and set the
   proxy in the code if it does not.

The language is free. Two things are closed to the app on purpose:

- It cannot look up a host name. Give the full URL to the HTTP client, and the egress proxy
  looks the name up.
- It cannot reach another app or the cluster.

Two more things are not possible in this version of Polder:

- The app cannot reach a database. Reaching one through the egress proxy is planned.
- The app cannot keep data. Its disk is lost each time it restarts.

## Dockerfile

Any `Dockerfile` that builds the app and starts it on port 8080 works. This one is enough
for a Python app in one file:

```dockerfile
FROM python:3.15.2-slim
WORKDIR /app
COPY app.py .
USER 65534
CMD ["python", "app.py"]
```

- Give the base image its full version, as `3.15.2` above, and not `3` or `latest`. Use
  the latest version that the app's dependencies and the environment you work in allow.
  The one in the example may be old.
- Do not run the app as root: set a `USER`.
- Make the app stop when it gets the signal `SIGTERM`.

## Contract

The contract is the file `polder.contract.json`, beside the `Dockerfile`. It lists the hosts
the app may call:

```json
{
  "schema_version": 1,
  "egress": [
    { "destination": "api.github.com" },
    { "destination": "api.example.com" }
  ]
}
```

- `schema_version` is always `1`.
- `egress` has one entry per host. An app that calls nothing has `"egress": []`.
- `destination` is one exact host name. It has no `https://`, no port, no path and no `*`.
  `example.com` does not cover `www.example.com`: list each host.
- No other key is accepted, at the top or in an entry.

Declare only the hosts the app needs. The person you work for approves the hosts that the
contract adds, so a short contract is a good one.

## What the egress proxy refuses

- **A call to a host that is not in the contract.** The egress proxy answers `403` to the
  client's `CONNECT` request, and the app's call fails. With Python's `urllib` the error
  reads `Tunnel connection failed: 403 Forbidden`.
- **A call to another port than 443.** The egress proxy answers `403`.
- **A plain HTTP call.** Only HTTPS passes.

A call that does not go through the proxy gets no answer at all. It ends in a timeout. If
the app hangs on a call, check that its HTTP client uses `HTTPS_PROXY`.

When the app needs a new host, add it to the contract and publish the app again. That
publish waits for the person's approval, as "Approval" says.

## Image

Polder does not build the app's image in this version. Build it yourself and push it to
Polder's registry, before the publish.

First choose the app's name. It becomes the first part of the app's URL. Use at most 59
lower-case letters, digits and hyphens, with a letter or a digit at each end.

Then run these three commands in the directory of the `Dockerfile`, with the app's name
in the place of `APP_NAME`:

```sh
docker build --tag REGISTRY_PUSH_ADDRESS/apps/APP_NAME:1 .
docker push REGISTRY_PUSH_ADDRESS/apps/APP_NAME:1
docker inspect --format '{{index .RepoDigests 0}}' REGISTRY_PUSH_ADDRESS/apps/APP_NAME:1
```

The last command prints the image's name, then `@`, then the image's digest. The digest is
`sha256:` followed by 64 characters. Keep it for the publish.

Run the three commands again after each change to the app. The image then has a new
digest.

If you cannot run Docker, ask the person you work for to run the three commands, and to
give you the digest.

## Publish

`publish_app` takes three values:

- `name` is the app's name, as in the three commands.
- `image_digest` is the digest that the last of the three commands printed.
- `contract` is the content of `polder.contract.json`, unchanged. Polder does not read
  the file. It applies the value that `publish_app` receives, so keep the two the same.

## Approval

A publish waits when its contract declares a new host. A host is new when the contract of
the published app does not declare it. For an app that is not published yet, every host
of the contract is new.

In that case Polder publishes nothing, and the answer of `publish_app` holds the URL of a
page of Polder's console. Give that URL to the person you work for. Tell them that Polder
publishes this version of the app only when they approve. On that page, the person reads
the new hosts, and approves or refuses them all at once.

Only the person approves or refuses. Do not open that page, and send no request to an
address that starts with its URL.

A publish waits with no time limit. While it waits, do not call `read_app_status` in a
loop. Stop, and go on when the person tells you that they have decided.

While a publish waits, the answer of `read_app_status` holds the same URL in
`approval_url`. An app that is not published yet has the phase `waiting for approval`. A
published app keeps its phase, because Polder has changed nothing in it. It stays in its
earlier version, with its earlier contract. Its phase says nothing about the version
that waits. `image_digest` and `hosts` describe the published version: its image digest,
and the hosts that its contract declares, in lower case.

Once the person has decided, `read_app_status` gives no URL in `approval_url`. If it
still gives one, the publish still waits, so tell the person. If it gives none:

- For an app that was not published, the answer says what they decided. The phase
  `starting`, `running` or `cannot start` says that they approved. The error "The app is
  not published." says that they refused.
- For a published app, `image_digest` and `hosts` say what they decided. They approved
  if `image_digest` is the digest that you published, and `hosts` holds every host of the
  contract that you published. If not, they refused.

If they approved, Polder published this version of the app. Go on with "After the
publish". If they refused, Polder published nothing. Do not publish the same contract
again. Ask the person what to change.

Publish again while a publish waits only when the app has changed. The new publish
replaces the one that waits, and the page at the earlier URL then shows nothing to
approve. When the new publish waits too, give its URL to the person.

After an error of `publish_app`, call `read_app_status`. A publish still waits when the
answer holds a URL in `approval_url`. If not, nothing waits, and the person has refused
nothing.

A publish with no new host does not wait, and Polder publishes the app at once. That is
the publish of a contract that declares no host, and the publish of a new version whose
contract adds no host.

## After the publish

`publish_app` returns before the app runs. When the publish did not wait, or once the
person has approved, call `read_app_status` until the phase is `running`.

The phase is `running` when the app and its egress proxy are both ready. The app is ready
when it accepts a connection on port 8080. Polder does not request a page from it, so an
app that answers every request with an error still reaches `running`.

The answer holds `url`, the URL at which a browser opens the app. Give that URL to the
person you work for once the phase is `running`. Before that, the app does not answer there.

None of Polder's tools opens that URL or reads the app's logs. Ask the person you work
for to open it, and to tell you what the page shows.

If the phase is `cannot start`, the answer gives the reason. Correct the app and publish it
again under the same name.

When the reason says that Polder could not get the app's image, Polder's registry most
likely has no image with that digest under the app's name. Run the three commands again,
and publish with the digest that the last one prints.
