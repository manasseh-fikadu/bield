#!/bin/sh
# SPDX-License-Identifier: MIT
# Run in an empty container. Reuse the IPK payload, dependencies and service hooks.
set -eu
name=$1
version=$2
# apk orders _rc1 before the final release. Snapshots use the CI run number.
case "$version" in
    *-SNAPSHOT.*) version=${version%-*}_alpha${version##*.};;
    *-rc.*) version=${version%-*}_rc${version##*.};;
esac
tar xzf "/src/$name.ipk"
mkdir root
tar xzf data.tar.gz -C root
tar xzf control.tar.gz
set -- --files root --info "name:$name" --info "version:$version-r1" \
    --info arch:noarch --info license:MIT \
    --info "description:$(sed -n 's/^Description: //p' control)" \
    --info "depends:$(sed -n 's/^Depends: //p' control | tr -d ',')" \
    --script post-install:postinst --script post-upgrade:postinst

if [ -f prerm ]; then
    set -- "$@" --script pre-upgrade:prerm --script pre-deinstall:prerm
fi
if [ -f postrm ]; then
    # apk passes the old version on removal. The opkg hook expects "remove".
    printf '#!/bin/sh\nset -- remove\n' > remove
    tail -n +2 postrm >> remove
    set -- "$@" --script post-deinstall:remove
fi
if [ -f conffiles ]; then
    # OpenWrt records the original hashes for its configuration backup tools.
    mkdir -p root/lib/apk/packages
    list=root/lib/apk/packages/$name.conffiles
    cp -p conffiles "$list"
    while IFS= read -r file; do
        hash=$(sha256sum "root$file")
        printf '%s %s\n' "$file" "${hash%% *}"
    done < conffiles > "${list}_static"
    # Keep the IPK's fixed timestamps for repeatable APK builds.
    touch -r conffiles "${list}_static"
fi
apk mkpkg "$@" --output package.apk
mkdir check
apk extract --allow-untrusted --destination check package.apk >&2
diff -r root check >&2
cat package.apk
