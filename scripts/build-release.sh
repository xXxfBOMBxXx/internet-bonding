#!/bin/sh
set -eu

if [ "$#" -ne 1 ]; then
	echo "usage: $0 VERSION" >&2
	exit 2
fi

version=${1#v}
case "$version" in
	[0-9]*)
		case "$version" in
			*[!0-9A-Za-z.+:~-]*) echo "invalid release version: $version" >&2; exit 2 ;;
		esac
		;;
	*) echo "version must start with a digit: $version" >&2; exit 2 ;;
esac

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
release_dir="$root/dist/internet-bonding-v$version"
if [ -e "$release_dir" ]; then
	echo "release output already exists: $release_dir" >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
out="$work/out"
mkdir -p "$out/windows" "$out/linux-amd64" "$out/linux-arm64"
cd "$root"
ldflags="-s -w -X main.version=$version"

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
	-ldflags="$ldflags" -o "$out/windows/internet-bonding.exe" ./cmd/bonding
cp README.md "$out/windows/README.md"
(
	cd "$out/windows"
	zip -X -9 "$out/internet-bonding-v${version}-windows-amd64.zip" \
		internet-bonding.exe README.md
)

for arch in amd64 arm64; do
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
		-ldflags="$ldflags" -o "$out/linux-$arch/internet-bonding" ./cmd/bonding
	cp README.md "$out/linux-$arch/README.md"
	cp packaging/debian/internet-bonding.service "$out/linux-$arch/"
	tar -C "$out/linux-$arch" -czf \
		"$out/internet-bonding-v${version}-linux-${arch}.tar.gz" .
	DIST_DIR="$out" sh ./scripts/build-deb.sh "$version" "$arch"
done

(
	cd "$out"
	LC_ALL=C sha256sum internet-bonding* > SHA256SUMS
)
mkdir -p "$release_dir"
cp "$out"/internet-bonding* "$out/SHA256SUMS" "$release_dir/"
printf 'Release artifacts created in %s\n' "$release_dir"
