# Internet Bonding

A cross-platform (Windows, Debian, and Zorin OS) client that exposes a local
SOCKS5 proxy and distributes new TCP connections across available IPv4 network
interfaces. The first milestone is a small, dependency-free Go implementation
focused on correctness and a clearly stated capability boundary.

## What this version does

- Serves SOCKS5 `CONNECT` on `127.0.0.1:1080` (no authentication; loopback only).
- Discovers active physical network interfaces (one IPv4 address each; virtual
  interfaces such as Docker, VM bridges and VPN tunnels are skipped unless you
  name them with `-interfaces`) and round-robins outbound connections between
  them.
- Pins each outbound connection to its interface (`SO_BINDTODEVICE` on Linux,
  `IP_UNICAST_IF` on Windows) so traffic really leaves through the chosen link
  instead of the default route.
- Fails over to the next path when one times out or is unreachable, and tries a
  failed path last for 15 seconds. Dials time out instead of hanging.
- Replies with accurate SOCKS5 error codes (network/host unreachable,
  connection refused, TTL expired).
- Refreshes the interface list every five seconds by default.
- Resolves SOCKS domain targets locally and forwards TCP traffic bidirectionally.
- Includes an optional browser dashboard for proxy controls and path status.
- Builds from the same source on Windows and Linux (including Debian and Zorin OS).

Select the proxy in an application that supports SOCKS5:

```text
Host: 127.0.0.1
Port: 1080
```

### Windows

Build the portable executable with Go 1.26 or newer:

```powershell
New-Item -ItemType Directory -Force .\dist
$env:CGO_ENABLED = "0"
go build -trimpath -o .\dist\internet-bonding-windows-amd64.exe .\cmd\bonding
```

Run it from PowerShell or Command Prompt, keep it running while using the
proxy, and press Ctrl+C to stop it. Confirm the binary version with:

```powershell
.\dist\internet-bonding-windows-amd64.exe -version
```

### Debian and Zorin OS

Build a `.deb` package for `amd64` or `arm64` on a system with Go and `dpkg-deb`:

```sh
sh ./scripts/build-deb.sh 1.0.0 amd64
sh ./scripts/build-deb.sh 1.0.0 arm64
```

Install the matching package and start the included systemd service:

```sh
sudo apt install ./dist/internet-bonding_1.0.0_amd64.deb
sudo systemctl enable --now internet-bonding
systemctl status internet-bonding
```

The service runs as a restricted dynamic system user and listens only on
loopback. View its logs with `journalctl -u internet-bonding`.
If startup fails, check `journalctl -u internet-bonding -b` and confirm that
the system has an active IPv4 network interface with `ip -4 addr`.

To run the Linux binary without installing the service:

```sh
make build VERSION=1.0.0
./dist/internet-bonding -version
./dist/internet-bonding
```

Keep the process running and configure the application using the SOCKS5
address above. Press Ctrl+C to stop it.

### Run from source

Install Go 1.26 or newer, then run:

```sh
go run ./cmd/bonding
```

Start the browser dashboard and open the printed local URL in a browser:

```sh
go run ./cmd/bonding -gui
```

The dashboard displays discovered IPv4 paths and lets you start or stop the
SOCKS5 proxy. It listens only on loopback and uses a per-run access token for
control requests. Command-line proxy mode remains the default; packaged
systemd services continue to run without a dashboard.

Optional flags:

```text
-listen 127.0.0.1:1080   SOCKS5 listen address (must be loopback)
-gui                     start the local browser dashboard
-gui-listen 127.0.0.1:8787 dashboard address (must be loopback)
-refresh 5s              interface refresh interval
-interfaces eth0,wlan0   only use these interfaces (default: all physical ones)
-version                 print version and exit
```

Build binaries from the repository root:

```sh
make test
make windows VERSION=1.0.0
make debian VERSION=1.0.0
```

## Release packages

Build a complete versioned release bundle on Linux with Go, `zip`, `tar`,
`dpkg-deb`, and `sha256sum` installed:

```sh
sh ./scripts/build-release.sh 0.1.0
```

The script creates Windows x64 ZIP, Linux amd64/arm64 tarballs and Debian
packages, plus a `SHA256SUMS` manifest, under
`dist/internet-bonding-v0.1.0/`. Review the generated files before publishing;
the repository is private, so GitHub release downloads are limited to people
with repository access.

## Important bonding limitation

This milestone is **multi-path connection balancing, not true link bonding**.
Each TCP connection uses one selected interface; a single download connection
cannot combine the capacity of multiple links this way. Interface pinning is
implemented on Linux and Windows. On Linux kernels older than 5.7 it needs
`CAP_NET_RAW` (the packaged service grants it); without it the proxy falls back
to source-address binding, which depends on the operating system's routing table
and may not use the intended physical interface. Other platforms use
source-address binding only.

Increasing the speed of one download requires a compatible remote aggregation
endpoint and a tunnel protocol that can stripe and reassemble traffic across
independent paths. Without that endpoint, such as a self-hosted relay under the
user's control, the client cannot provide genuine single-flow bonding. Future
milestones should add a secure, documented client/relay protocol before
claiming single-flow acceleration.

## Development and CI

```sh
make test
```

GitHub Actions runs tests (race-enabled on Linux) on Linux and Windows with the
oldest and newest supported Go releases, a formatting check, static analysis, a
Windows cross-compile, and builds and verifies the Linux release packages. Pushing a
`v*` tag also publishes the generated release assets automatically.
The packaged Linux binaries are started in CI and tested with a SOCKS5 echo
connection over a discovered IPv4 path.
