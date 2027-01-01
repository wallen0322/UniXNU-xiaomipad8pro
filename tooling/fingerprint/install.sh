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
user=$1
[[ $user =~ ^[A-Za-z_][A-Za-z0-9._-]*$ ]] || fail "expected a local account short name"
account=$(dscl . -read "/Users/$user" UniqueID GeneratedUID) || fail "no such local account"
uid=$(awk '/^UniqueID: /{print $2}' <<< "$account")
uuid=$(awk '/^GeneratedUID: /{print toupper($2)}' <<< "$account")
[[ $uid =~ ^[1-9][0-9]{2,9}$ && $uid == "$(id -u "$user")" ]] &&
    (( uid >= 500 && uid < 4294967295 )) || fail "invalid local UID"
[[ $uuid =~ ^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$ ]] || fail "invalid directory UUID"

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
[[ -d $2 && ! -L $2 ]] || fail "expected a private directory from stage-assets.py"
src=$(cd -P -- "$2" && pwd -P)
dirs=(firmware init data data/vendor_de data/vendor_de/0 data/vendor_de/0/fpdata persist persist/data)
private_input "$src" dir
for dir in "${dirs[@]}"; do private_input "$src/$dir" dir; done
private_input "$src/SHA256SUMS" file
(( size > 0 && size < 4096 )) || fail "unexpected checksum list size"

base=$piano/fingerprint
lock=$piano/.fingerprint-install
mkdir "$lock" || fail "another install is active or an unfinished staging directory exists"
cleanup() {
    # Only remove this invocation's unpublished scratch tree.
    if [[ $lock == "$piano/.fingerprint-install" && ! -L $lock ]]; then rm -rf "$lock"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
tree=$lock/assets
mkdir "$tree" "$tree/qtee-storage"
for dir in "${dirs[@]}"; do
    case $dir in
        firmware|init) mkdir "$tree/$dir" ;;
        *) mkdir "$tree/qtee-storage/$dir" ;;
    esac
done

# Generate the complete ordered manifest from our private copies. Never pass an
# untrusted manifest to a checksum utility in "check" mode.
sums=$lock/SHA256SUMS
: > "$sums"
assets=(firmware/gfpia.mdt init/payload-{1000,1001,1113-asp-{0,1,2},1113-palm-{0,1,2},1005,1014}.bin)
seeds=(data/vendor_de/0/fpdata/{gf_calibration,gf_fdt_base,gf_module_info_0,gf_otp_info}.so persist/data/fingerprint_version)
for name in "${assets[@]}" "${seeds[@]}"; do
    private_input "$src/$name" file
    case $name in
        firmware/*) dest=$tree/$name; (( size >= 120 && size <= 67108864 )) || fail "bad GFPIA size" ;;
        init/*)
            dest=$tree/$name
            case $name in
                *1000.bin) expected=640 ;;
                *1001.bin) expected=360 ;;
                *1005.bin) expected=116 ;;
                *1014.bin) expected=624 ;;
                *1113-*) expected=512020 ;;
            esac
            (( size == expected )) || fail "bad payload size: $name"
            ;;
        *) dest=$tree/qtee-storage/$name; (( size > 0 && size <= 16777216 )) || fail "bad calibration size: $name" ;;
    esac
    head -c "$size" < "$src/$name" > "$dest"
    [[ $(stat -f %z "$dest") == "$size" ]] || fail "short copy: $name"
    digest=$(shasum -a 256 < "$dest" | awk '{print $1}')
    [[ $digest =~ ^[0-9a-f]{64}$ ]] || fail "could not hash $name"
    printf '%s  %s\n' "$digest" "$name" >> "$sums"
done
cmp -s "$sums" "$src/SHA256SUMS" || fail "incomplete or altered package"
printf '%s %s\n' "$uid" "$uuid" > "$tree/owner"
trusted "$tree/owner" file
[[ $mode == 600 ]] || fail "could not create a private owner record"
trusted "$tree/qtee-storage" dir
[[ $mode == 700 ]] || fail "could not create private storage"

if [[ -e $base || -L $base ]]; then
    # Never merge or replace live storage. An identical reinstall keeps even
    # TA-updated calibration data. A different or partial installation is refused.
    trusted "$base" dir
    trusted "$base/owner" file
    [[ $mode == 600 ]] && (( size > 0 && size < 80 )) || fail "invalid existing account record"
    existing=$(awk '{for (i=1; i<=NF; i++) print toupper($i)}' "$base/owner")
    [[ $existing == "$(printf '%s\n%s' "$uid" "$uuid")" ]] || fail "existing account binding differs"
    trusted "$base/qtee-storage" dir
    [[ $mode == 700 ]] || fail "existing QTEE storage is not private"
    for dir in "${dirs[@]}"; do
        case $dir in
            firmware|init) trusted "$base/$dir" dir ;;
            *) trusted "$base/qtee-storage/$dir" dir ;;
        esac
    done
    for name in "${assets[@]}"; do
        trusted "$base/$name" file
        cmp -s "$base/$name" "$tree/$name" || fail "existing firmware or initialization differs: $name"
    done
    for name in "${seeds[@]}"; do trusted "$base/qtee-storage/$name" file; done
    echo 'Already provisioned. Kept all existing files.'
    exit 0
fi
# Single rename on Data publishes the owner and the complete set together.
mv "$tree" "$base"
echo 'Installed private fingerprint assets. No account settings were changed.'
