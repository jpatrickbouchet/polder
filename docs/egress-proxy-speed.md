# Egress proxy speed

Each app published with Polder reaches other hosts through an egress proxy of its own. The
egress proxy lets a call pass only when the app has declared the host in its contract. This
page says how much time the egress proxy adds to a round trip, once the connection is
open, and how to measure it.

## Results

Two benchmarks make the same round trip on `127.0.0.1`: a test client sends 32 KiB to a
test server, and the server sends them back. In the first benchmark, the client connects
to the server directly. In the second one, the client goes through the egress proxy, in a
tunnel that is already open.

| | One round trip | Throughput |
|---|---|---|
| With no proxy | 6.5 µs | 4.7 GiB/s |
| Through the egress proxy | 11.2 µs | 2.7 GiB/s |

These numbers come from ten runs of each benchmark, on a Linux computer with 12 arm64
cores. They depend on the computer.

## Run the benchmarks

Run this command from the root of a clone of this repository, in the Dev Container or on a
computer where Go is installed:

```sh
go test ./internal/egressproxy -run '^$' -bench RoundTrip
```

## Compare two versions of the code

Run the benchmarks ten times on each version, on the same computer, from the root of the
clone. On the first version:

```sh
go test ./internal/egressproxy -run '^$' -bench RoundTrip -count 10 > /tmp/before.txt
```

On the second version:

```sh
go test ./internal/egressproxy -run '^$' -bench RoundTrip -count 10 > /tmp/after.txt
```

Then compare the two files with `benchstat`. This command downloads it and runs it:

```sh
go run golang.org/x/perf/cmd/benchstat@latest /tmp/before.txt /tmp/after.txt
```

CI runs each benchmark once, to check that it still works. It does not detect a benchmark
that became slower. One run is too short to measure, and CI's computers differ from one
run to the next.
