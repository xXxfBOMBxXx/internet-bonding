# Unreleased

## Fixes

- **Debian/Zorin service could not find any network path.** The systemd unit
  restricted address families without `AF_NETLINK`, which Go needs to list
  interfaces, so the packaged service ran with zero paths. The unit now allows
  it (and `CAP_NET_RAW` for interface pinning).
- Connections are pinned to their interface (`SO_BINDTODEVICE` on Linux,
  `IP_UNICAST_IF` on Windows) instead of relying on source-address routing.
- Outbound dials have timeouts; a path that times out or is unreachable fails
  over to the next one and is tried last for 15 seconds.
- Virtual interfaces (Docker, bridges, VM adapters, VPN tunnels) are skipped by
  default; use `-interfaces eth0,wlan0` to choose explicitly.
- "Stop proxy" in the dashboard now closes active tunnels, not just the listener.
- SOCKS5 replies report accurate error codes instead of always "general failure".
- The accept loop survives transient errors; SIGTERM shuts down cleanly.
- The dashboard rejects non-loopback `Host` headers on every route (DNS
  rebinding) and sends security headers.
- Path changes are logged once instead of every refresh interval.

## Toolchain

- Go 1.26 or newer; CI now tests Linux and Windows with the oldest and newest
  supported Go and uses current GitHub Actions versions.

# Internet Bonding v0.1.2

This experimental release adds a local browser dashboard for controlling the
SOCKS5 proxy and viewing discovered IPv4 paths. Start it with
`internet-bonding -gui`; the command-line proxy and headless systemd service
remain available.

## Downloads

- `internet-bonding-v0.1.2-windows-amd64.zip`: portable Windows x64 executable.
- `internet-bonding_0.1.2_amd64.deb` and `internet-bonding_0.1.2_arm64.deb`:
  Debian/Zorin packages with a systemd service.
- `internet-bonding-v0.1.2-linux-amd64.tar.gz` and
  `internet-bonding-v0.1.2-linux-arm64.tar.gz`: standalone Linux bundles.
- `SHA256SUMS`: checksums for the release assets.

## Known limitations

- This is connection balancing, not true aggregation of several links into one
  TCP download. Genuine single-flow bonding requires a compatible remote relay
  and a striping/reassembly protocol, which are not part of this release.
- Source-address binding relies on operating-system routing and cannot guarantee
  which physical interface is used on every machine.
- Windows binaries are unsigned; Windows may display a SmartScreen warning.
- Only Windows x64 is packaged. Linux packages cover amd64 and arm64.

Configure an application to use SOCKS5 at `127.0.0.1:1080`. Linux packages
install the service but require enabling it with `systemctl`. The GUI is an
opt-in interactive mode; the system service remains headless.
