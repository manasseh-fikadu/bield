#!/bin/sh
# Builds guacamole-common-js, Apache Guacamole's JavaScript client, from the
# source of the guacamole-client release at GUACAMOLE_VERSION, into
# web/src/lib/desktop/guacamole, as the Windows desktop's view imports it:
# one ES module, with Namespace.js first and the rest in order, as Apache's
# own build joins them. Apache publishes no npm package of it, so the result
# is committed.
set -eu

GUACAMOLE_VERSION=1.6.0
GUACAMOLE_SHA256=de5c489471544f93dfc0cc821cf95805aaf9b84e2e3314b6d52e41aeeffd7c16

out=$(cd "$(dirname "$0")/.." && pwd)/src/lib/desktop/guacamole
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl -fsSL --max-time 120 -o "$work/client.tar.gz" \
	"https://github.com/apache/guacamole-client/archive/refs/tags/$GUACAMOLE_VERSION.tar.gz"
echo "$GUACAMOLE_SHA256  $work/client.tar.gz" | sha256sum -c - >/dev/null
tar xzf "$work/client.tar.gz" -C "$work"
src=$work/guacamole-client-$GUACAMOLE_VERSION
modules=$src/guacamole-common-js/src/main/webapp/modules

mkdir -p "$out"
{
	echo '// @ts-nocheck'
	echo "// guacamole-common-js $GUACAMOLE_VERSION, from Apache Guacamole's guacamole-client. Built by web/scripts/guacamole.sh."
	cat "$modules/Namespace.js"
	for f in $(find "$modules" -name '*.js' ! -name Namespace.js | LC_ALL=C sort); do
		cat "$f"
	done
	echo 'export default Guacamole;'
} >"$out/guacamole-common.js"
cp "$src/LICENSE" "$src/NOTICE" "$out/"
echo "$GUACAMOLE_VERSION" >"$out/VERSION"
ls -l "$out"
