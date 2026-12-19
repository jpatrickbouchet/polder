# Publish an app via the API

A coding assistant publishes an app through Polder's MCP server. You can also publish one
by hand, with Polder's HTTP API. The commands on this page publish the example app in
`examples/python-app`, under the name `hello`.

You need Docker, curl and a kind cluster with Polder in it. The
[`kind-cluster`](../kind-cluster/) page says how to create the cluster, and gives the
addresses that the commands use. You also need a browser, to approve the publish.

On your computer, from the root of a clone of this repository, build the image of the
example app and push it to Polder's registry. An app's images go under `apps/APP_NAME` in
the registry, so here `apps/hello`:

```sh
docker build --tag localhost:8902/apps/hello:1 examples/python-app
docker push localhost:8902/apps/hello:1
```

The push gives the image a digest: `sha256:` followed by 64 characters. Then, from the
same folder, publish the app with that digest. The first command below reads the image's
name with its digest, and the third command keeps only the digest:

```sh
image_name_with_digest=$(docker inspect --format '{{index .RepoDigests 0}}' \
  localhost:8902/apps/hello:1)
contract=$(cat examples/python-app/polder.contract.json)
curl --request PUT --header 'Content-Type: application/json' \
  --data "{\"image_digest\": \"${image_name_with_digest#*@}\", \"contract\": $contract}" \
  http://127.0.0.1:8900/apps/hello
```

An app's contract lists the hosts that the app may call. Polder waits for an approval when
the contract names a new host. For an app that is not published yet, every host is new.
The example app's contract names one host, `api.github.com`. So Polder does not publish
`hello` yet. Polder's answer gives the URL of a console page, in the field `approval_url`:

```json
{"name":"hello","approval_url":"http://127.0.0.1:8900/console/approvals/hello-jdzdj"}
```

The last five characters of the URL change at each publish. Copy the URL from the answer
that `curl` printed, and open it in your browser. The page shows the image digest and the
host that the app asks to call. Click "Approve and publish", and Polder publishes the app.
If you click "Refuse" instead, Polder publishes nothing.

Check the app's status:

```sh
curl http://127.0.0.1:8900/apps/hello
```

The answer gives the app's phase, which may be `starting` at first. Run the command again
until the phase is `running`. The app is then at `http://hello.localhost:8901`.

Polder waits again only when a new contract names a host that the published one does not.
To check, run the publish commands again, in the same terminal. The contract has not
changed, so Polder publishes the app at once, and the field `approval_url` of its answer
is empty.
