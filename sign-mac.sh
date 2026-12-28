#!/bin/sh
# Signs macOS builds of amarit with the project's own certificate, in place.
# macOS ties the permissions it saves (folders, screen recording) to the
# signature: without a certificate that is the hash of one build, and every
# update loses them. Never change the identifier or the key.
#
#   ./sign-mac.sh dist/amarit-darwin-*
#   ./sign-mac.sh                       # only checks that it could sign
#
# The key, release-signing.pem (certificate then key), is read from
# $KEYKOSH_ROOT/amarit, else from .keys/ in this repository.
set -eu
cd "$(dirname "$0")"
IDENTIFIER=io.github.debkosh.amarit
LEAF=7744b39d3e16d40576bd5ca52396e45740a6a908
RCODESIGN_URL=https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign%2F0.29.0/apple-codesign-0.29.0-macos-universal.tar.gz
RCODESIGN_SHA=d98372d5524226ccf9dc0eda03d4e4f5826182dabb2fc3f2bd303ed9113a748d

KEY=${KEYKOSH_ROOT:+$KEYKOSH_ROOT/amarit}
KEY=${KEY:-.keys}/release-signing.pem
[ -f "$KEY" ] || { echo "no signing key at $KEY (keykosh unlock)" >&2; exit 1; }
[ "$(openssl x509 -in "$KEY" -outform der | shasum -a 1 | cut -d' ' -f1)" = "$LEAF" ] ||
	{ echo "$KEY is not the amarit release certificate" >&2; exit 1; }

# Apple's codesign refuses a certificate macOS doesn't trust; rcodesign signs.
TOOL=.tmp/rcodesign-0.29.0
if [ ! -x "$TOOL" ]; then
	mkdir -p .tmp
	WORK=$(mktemp -d .tmp/rcodesign.XXXXXX)
	curl -fsSL -o "$WORK/r.tar.gz" "$RCODESIGN_URL"
	echo "$RCODESIGN_SHA  $WORK/r.tar.gz" | shasum -a 256 -c - >/dev/null
	tar xzf "$WORK/r.tar.gz" -C "$WORK"
	mv "$(find "$WORK" -type f -name rcodesign)" "$TOOL"
	rm -rf "$WORK"
fi

REQUIREMENT="identifier \"$IDENTIFIER\" and certificate leaf = H\"$LEAF\""
echo "$REQUIREMENT" | csreq -r- -b .tmp/requirement.bin
for f in "$@"; do
	"$TOOL" sign --pem-file "$KEY" --timestamp-url none --binary-identifier "$IDENTIFIER" \
		--code-requirements-path .tmp/requirement.bin "$f" >/dev/null
	codesign --verify --strict -R="$REQUIREMENT" "$f"
done
