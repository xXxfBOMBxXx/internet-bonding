# Internet Bonding

A cross-platform (Windows and Debian) client that exposes a local SOCKS5 proxy
and distributes new TCP connections across available IPv4 network interfaces.
The first milestone is a small, dependency-free Go implementation focused on
correctness and a clearly stated capability boundary.

## What this version does

- Serves SOCKS5 `CONNECT` on `127.0.0.1:1080` (no authentication; loopback only).
- Discovers active non-loopback IPv4 addresses and round-robins outbound
  connections between them.
- Refreshes the interface list every five seconds by default.
- Resolves SOCKS domain targets locally and forwards TCP traffic bidirectionally.
- Builds from the same source on Windows and Debian.

Select the proxy in an application that supports SOCKS5:

```text
Host: 127.0.0.1
Port: 1080
```

Run it with Go 1.22 or newer:

```sh
go run ./cmd/bonding
```

Optional flags:

```text
-listen 127.0.0.1:1080   SOCKS5 listen address (must be loopback)
-refresh 5s              interface refresh interval
```

Build binaries from the repository root:

```sh
go build -o bonding ./cmd/bonding
GOOS=windows GOARCH=amd64 go build -o bonding.exe ./cmd/bonding
```

## Important bonding limitation

This milestone is **multi-path connection balancing, not true link bonding**.
Each TCP connection uses one selected source IPv4 address; a single download
connection cannot combine the capacity of multiple links this way. Source
address binding also relies on the operating system's routing table and is not
a guarantee that every host will use the intended physical interface.

Increasing the speed of one download requires a compatible remote aggregation
endpoint and a tunnel protocol that can stripe and reassemble traffic across
independent paths. Without that endpoint, such as a self-hosted relay under the
user's control, the client cannot provide genuine single-flow bonding. Future
milestones should add explicit path pinning and health checks, then a secure,
documented client/relay protocol before claiming single-flow acceleration.

## Development

```sh
go test ./...
```
