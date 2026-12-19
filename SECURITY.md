# Security

Please report a security problem in Polder privately, through GitHub, and not in a public
issue.

## How to report a problem

1. On this repository's page on GitHub, open the tab **Security**.
2. Open **Advisories**, and click **Report a vulnerability**.
3. Say what you did, what happened and what you expected. Name the commit that you tested.

The report stays private between you and the maintainer. Polder is built in spare time,
so an answer can take a while.

## What counts as a security problem

Polder treats the code of every app published with it as hostile. Each app lists in its
contract the hosts that it may call. A person approves each new host in Polder's console,
before Polder publishes the app. Each of these is a security problem:

- A published app calls a host that its contract does not name.
- Polder publishes an app, or a new version of it, before a person approves its new hosts.
- A published app reaches the outside without going through its egress proxy.
- A published app reaches another app, or the cluster's API.
- A published app reads or changes any part of Polder itself.

The [design page](docs/design.md#sandboxing-per-app) explains how Polder sandboxes each
app. The limits below are already known, so they need no private report.

## Known limits

Polder does not check yet who publishes an app, who approves a new host, or who opens an
app.

An approval does not prove that a person clicked. A program that sends the request itself
can approve.

Polder does not keep a record yet of who approved a host.

A new version of an app that adds no host is published without an approval. An approval
covers the hosts of a contract, not the code of an app.

An app's container still shares the node's kernel with the other apps.

The egress proxy does not open the encryption. An app can send anything to a host that its
contract names.

An organization that uses public address ranges inside its own network is not protected
from its apps: the egress proxy reaches such a host if a contract names it and a person
approves it.

The NetworkPolicies hold only if the cluster's network plugin enforces them.

The registry has no accounts. Anyone who reaches it can read or push the image of any app.
A push to the registry is plain HTTP.

Traefik can read every Secret of the cluster. Polder keeps no Secret in the cluster.

Nothing limits how many requests a caller sends to `polder-server`, or how long and how
large the tunnels of an app are.

## Versions

Polder has no release yet, so please test the branch `main`.

## Project status

Polder is at an early stage. It has not had a security audit yet.
