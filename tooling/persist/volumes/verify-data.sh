# SPDX-License-Identifier: BSD-2-Clause-Patent
# Read-only guest verification after applying the Data seed and overlay.
if test -n "${overlay:-}"; then /usr/bin/tar -df "$overlay"; fi
test -d private/var/db/dslocal/nodes/Default/users

# A legacy seed can have links back to read-only SystemOS. Check ancestors too.
require_directory() {
    dir=$1
    while test -n "$dir"; do
        if test -L "$dir" || ! test -d "$dir"; then
            echo "Data: expected a directory at /$dir" >&2
            exit 1
        fi
        case "$dir" in */*) dir=${dir%/*} ;; *) break ;; esac
    done
}
for path in Applications Library Users private/var; do require_directory "$path"; done
apple="$SYSTEM_ROOT/System/Library/Templates/Data/Library/Apple"
if test -d "$apple" && ! test -L "$apple"; then require_directory Library/Apple; fi

# On releases declaring these firmlinks, the kernel constructs their target
# by prefixing the source path with /System/Volumes/Data.
tab=$(printf '\t')
while IFS="$tab" read -r source target || test -n "$source"; do
    case "$source" in
        /System/Library/AssetsV2|/pkg)
            if test "$target" != "${source#/}" || ! test -d "$SYSTEM_ROOT$source"; then
                echo "System: unexpected firmlink for $source" >&2
                exit 1
            fi
            require_directory "$target" ;;
    esac
done < "$SYSTEM_ROOT/usr/share/firmlinks"
ls -ld Applications Library/Apple Users Volumes private/var
