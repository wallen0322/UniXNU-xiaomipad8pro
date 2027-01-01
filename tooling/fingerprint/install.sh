#!/bin/bash -p
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Local, opt-in provisioning. The system provides both binaries and owns service startup.
set -euo pipefail
export LC_ALL=C PATH=/usr/bin:/bin:/usr/sbin:/sbin
unset CDPATH PERL5LIB PERL5OPT OPENSSL_CONF OPENSSL_MODULES OPENSSL_ENGINES
umask 077
piano=/private/var/piano
daemon=/usr/local/libexec/piano-fpd
cli=/usr/local/bin/piano-fp-cli

fail() { printf 'Fingerprint assets: %s\n' "$*" >&2; exit 1; }
[[ $# == 2 ]] || fail "usage: sudo /bin/bash install.sh LOCAL_USER PRIVATE_DIR"
[[ $(id -u) == 0 ]] || fail "run as root on the target tablet"
user=$1 uid='' missing=''
if [[ $user == --missing ]]; then
    # piano-update at a start of macOS, with what an installation or update left on the EFI partition: only what is not there is added, and
    # the sensor is given to an account only when there is one it can be. Otherwise the folder has no owner.
    missing=1
    user=$(dscl . -list /Users UniqueID | awk '$2 >= 500 && $2 < 4294967294 {n++; user = $1} END {if (n == 1) print user}')
fi
if [[ -n $user ]]; then
    [[ $user =~ ^[A-Za-z_][A-Za-z0-9._-]*$ ]] || fail "expected a local account short name"
    account=$(dscl . -read "/Users/$user" UniqueID GeneratedUID) || fail "no such local account"
    uid=$(awk '/^UniqueID: /{print $2}' <<< "$account")
    uuid=$(awk '/^GeneratedUID: /{print toupper($2)}' <<< "$account")
    [[ $uid =~ ^[1-9][0-9]{2,9}$ && $uid == "$(id -u "$user")" ]] &&
        (( uid >= 500 && uid < 4294967295 )) || fail "invalid local UID"
    [[ $uuid =~ ^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$ ]] || fail "invalid directory UUID"
fi

# Check every path component below the source and the protected destination.
# Nothing from the source is executed, sourced, or used to form paths.
inspect() {
    local path=$1 kind=$2 meta links
    [[ ! -L $path ]] || fail "symbolic link: $path"
    if [[ $kind == dir ]]; then
        [[ -d $path ]] || fail "missing directory: $path"
    else
        [[ -f $path ]] || fail "missing regular file: $path"
    fi
    meta=$(stat -f '%u %Lp %l %z' "$path") || fail "cannot stat $path"
    read -r owner mode links size <<< "$meta"
    [[ $mode =~ ^[0-7]{3}$ && ( $kind == dir || $links == 1 ) ]] || fail "unsafe mode or link count: $path"
}
trusted() {
    inspect "$1" "$2"
    [[ $owner == 0 ]] && (( (8#$mode & 0022) == 0 )) || fail "expected root-owned protected path: $1"
    [[ $(ls -lde "$1" | wc -l) -eq 1 ]] || fail "unexpected access control list: $1"
}
private_input() {
    inspect "$1" "$2"
    [[ ( $owner == 0 || $owner == "$uid" ) && ( $mode == 600 && $2 == file || $mode == 700 && $2 == dir ) ]] ||
        fail "preserve the package's private permissions and owner: $1"
}
for tool in "$daemon" "$cli"; do
    trusted "$tool" file
    [[ -x $tool ]] || fail "missing system executable: $tool"
done
trusted "$piano" dir
[[ -d $2 && ! -L $2 ]] || fail "expected a private directory from goodix_files.py"
src=$(cd -P -- "$2" && pwd -P)
inputs=(firmware models)
storage=(data data/vendor_de data/vendor_de/0 data/vendor_de/0/fpdata persist persist/data)
private_input "$src" dir
for dir in "${inputs[@]}"; do private_input "$src/$dir" dir; done
private_input "$src/SHA256SUMS" file
(( size > 0 && size < 4096 )) || fail "unexpected checksum list size"

base=$piano/fingerprint
lock=$piano/.fingerprint-install
[[ -z $missing ]] || rm -rf "$lock"   # left by a start that was cut short
mkdir "$lock" || fail "another install is active or an unfinished staging directory exists"
cleanup() {
    # Only remove this invocation's unpublished scratch tree.
    if [[ $lock == "$piano/.fingerprint-install" && ! -L $lock ]]; then rm -rf "$lock"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
tree=$lock/assets
mkdir "$tree" "$tree/qtee-storage"
for dir in "${inputs[@]}"; do mkdir "$tree/$dir"; done
# The secure application fills this itself: it calibrates from what the factory wrote into the sensor.
for dir in "${storage[@]}"; do mkdir "$tree/qtee-storage/$dir"; done

# Generate the complete ordered manifest from our private copies. Never pass an
# untrusted manifest to a checksum utility in "check" mode.
sums=$lock/SHA256SUMS
: > "$sums"
assets=(firmware/gfpia.mdt models/{cap-s,cap-t,palm}.bin)
for name in "${assets[@]}"; do
    private_input "$src/$name" file
    dest=$tree/$name
    case $name in
        firmware/*) (( size >= 120 && size <= 67108864 )) || fail "bad GFPIA size" ;;
        models/palm.bin) (( size == 298120 )) || fail "bad model size: $name" ;;
        *) (( size == 308544 )) || fail "bad model size: $name" ;;
    esac
    head -c "$size" < "$src/$name" > "$dest"
    [[ $(stat -f %z "$dest") == "$size" ]] || fail "short copy: $name"
    digest=$(shasum -a 256 < "$dest" | awk '{print $1}')
    [[ $digest =~ ^[0-9a-f]{64}$ ]] || fail "could not hash $name"
    printf '%s  %s\n' "$digest" "$name" >> "$sums"
done
cmp -s "$sums" "$src/SHA256SUMS" || fail "incomplete or altered package"
if [[ -n $uid ]]; then
    printf '%s %s\n' "$uid" "$uuid" > "$tree/owner"
    trusted "$tree/owner" file
    [[ $mode == 600 ]] || fail "could not create a private owner record"
fi
trusted "$tree/qtee-storage" dir
[[ $mode == 700 ]] || fail "could not create private storage"

there() { [[ -e $base/$1 || -L $base/$1 ]]; }
if [[ -n $missing && ( -e $base || -L $base ) ]]; then
    # Each thing by one rename of a checked copy: after a stop the next start goes on. What is there stays, whoever put it there.
    trusted "$base" dir
    sync
    lacking=$(for name in "${assets[@]}"; do there "$name" || echo "$name"; done)
    if [[ -n $lacking ]]; then
        # Firmware and models belong together: no set of two Android versions.
        for name in "${assets[@]}"; do
            ! there "$name" || cmp -s "$base/$name" "$tree/$name" || fail "existing firmware or model differs: $name"
        done
        there qtee-storage || mv "$tree/qtee-storage" "$base/qtee-storage"
        for dir in "${inputs[@]}"; do
            there "$dir" || mkdir "$base/$dir"
            trusted "$base/$dir" dir
        done
        for name in $lacking; do mv "$tree/$name" "$base/$name"; done
        echo 'Added the missing firmware and models.'
    else echo 'All firmware and models are there already.'
    fi
    # Fingers without a record of their account are nobody's.
    there owner || there metadata.v1 || [[ -z $uid ]] || { mv "$tree/owner" "$base/owner"; echo "Fingers of $user can be enrolled."; }
    there owner || fail "no account is recorded: there is not exactly one, or there are fingers already"
    exit 0
fi
if [[ -e $base || -L $base ]]; then
    # Never merge or replace live storage. An identical reinstall keeps even
    # TA-updated calibration data. A different or partial installation is refused.
    trusted "$base" dir
    # The installer put the files there without an owner when it made no account: this one becomes it.
    [[ -e $base/owner || -L $base/owner ]] || { cp "$tree/owner" "$lock/owner" && mv "$lock/owner" "$base/owner"; }
    trusted "$base/owner" file
    [[ $mode == 600 ]] && (( size > 0 && size < 80 )) || fail "invalid existing account record"
    existing=$(awk '{for (i=1; i<=NF; i++) print toupper($i)}' "$base/owner")
    [[ $existing == "$(printf '%s\n%s' "$uid" "$uuid")" ]] || fail "existing account binding differs"
    trusted "$base/qtee-storage" dir
    [[ $mode == 700 ]] || fail "existing QTEE storage is not private"
    for dir in "${inputs[@]}"; do trusted "$base/$dir" dir; done
    for dir in "${storage[@]}"; do trusted "$base/qtee-storage/$dir" dir; done
    for name in "${assets[@]}"; do
        trusted "$base/$name" file
        cmp -s "$base/$name" "$tree/$name" || fail "existing firmware or model differs: $name"
    done
    echo 'Already provisioned. Kept all existing files.'
    exit 0
fi
# Single rename on Data publishes the owner and the complete set together.
sync
mv "$tree" "$base"
echo 'Installed private fingerprint assets. No account settings were changed.'
[[ -e $base/owner ]] || fail "no account is recorded: there is not exactly one"
