#!/bin/sh
# Cut a release of amarit itself: build every target with the version and
# amarit.json stamped in, build the Android library's AAR, write SHA256SUMS
# and releases.json, and publish them as a GitHub release, which .github/workflows/npm.yml
# then publishes to npm. The manifest carries the earlier releases over
# from the one published last, so the channel never forgets a version.
#
#   ./release.sh v0.5.0
set -eu
VERSION=${1:?usage: release.sh vX.Y.Z}
DIST=dist
NOTES=$(mktemp)

./sign-mac.sh # fails now, not after the tests, without the key
go vet ./... && go test ./...
rm -rf "$DIST" && mkdir -p "$DIST"
STAMP=$(go run ./cmd/amarit stamp -version "$VERSION")
# macOS remembers "may use the local network" by the binary's build UUID, so a
# new one in each release would cut off units started before the update. Never
# change it.
MAC_UUID=616d61726974800080000000000000a1
for target in $(sed -n 's/.*"targets": \[\(.*\)\].*/\1/p' amarit.json | tr -d '",'); do
	FLAGS=$STAMP
	case $target in darwin/*) FLAGS="$STAMP -B 0x$MAC_UUID" ;; esac
	GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 go build -trimpath \
		-ldflags "$FLAGS" \
		-o "$DIST/amarit-${target%/*}-${target#*/}" ./cmd/amarit
done
./sign-mac.sh "$DIST"/amarit-darwin-*
for f in "$DIST"/amarit-darwin-*; do
	otool -l "$f" | awk '/^ *uuid /{print $2}' | tr -d - | grep -qix "$MAC_UUID" || { echo "$f: wrong build UUID" >&2; exit 1; }
done
(cd android && ./gradlew -q :amarit:assembleRelease -PamaritVersion="$VERSION" --no-daemon)
cp android/amarit/build/outputs/aar/amarit-release.aar "$DIST/amarit-android.aar"
(cd "$DIST" && shasum -a 256 amarit-* > SHA256SUMS)
gh release download --pattern releases.json -O "$DIST/releases.json" 2>/dev/null || true
go run ./cmd/amarit release -version "$VERSION" -dist "$DIST" -out "$DIST/releases.json"

# Release notes: the CHANGELOG section for this version.
awk -v v="## $VERSION" '$0 == v {on = 1; next} /^## / {on = 0} on' CHANGELOG.md > "$NOTES"
gh release create "$VERSION" "$DIST"/* --title "$VERSION" --notes-file "$NOTES"
rm -f "$NOTES"
