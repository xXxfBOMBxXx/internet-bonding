#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: $0 VERSION amd64|arm64" >&2
	exit 2
fi

version=${1#v}
case "$version" in
	[0-9]*)
		case "$version" in
			*[!0-9A-Za-z.+:~-]*) echo "invalid Debian package version: $version" >&2; exit 2 ;;
		esac
		;;
	*) echo "version must start with a digit: $version" >&2; exit 2 ;;
esac

case "$2" in
	amd64) goarch=amd64; debarch=amd64 ;;
	arm64) goarch=arm64; debarch=arm64 ;;
	*) echo "unsupported architecture: $2" >&2; exit 2 ;;
esac

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
dist_dir=${DIST_DIR:-"$root/dist"}
case "$dist_dir" in
	/*) ;;
	*) dist_dir="$root/$dist_dir" ;;
esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
cd "$root"
package="$work/package"
mkdir -p "$package/DEBIAN" "$package/usr/bin" "$package/lib/systemd/system" "$dist_dir"

CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" go build \
	-trimpath \
	-ldflags="-s -w -X main.version=$version" \
	-o "$package/usr/bin/internet-bonding" \
	./cmd/bonding
install -m 0644 "$root/packaging/debian/internet-bonding.service" \
	"$package/lib/systemd/system/internet-bonding.service"
sed -e "s/@VERSION@/$version/g" -e "s/@ARCH@/$debarch/g" \
	"$root/packaging/debian/control.in" > "$package/DEBIAN/control"

dpkg-deb --build --root-owner-group "$package" \
	"$dist_dir/internet-bonding_${version}_${debarch}.deb"
