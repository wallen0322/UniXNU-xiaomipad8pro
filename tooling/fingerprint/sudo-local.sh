#!/bin/bash -p
# SPDX-License-Identifier: BSD-2-Clause-Patent
# Explicit, on-device opt-in only. Never change Apple's sudo policy.
set -euo pipefail
export LC_ALL=C PATH=/usr/bin:/bin:/usr/sbin:/sbin
unset CDPATH PERL5LIB PERL5OPT
umask 077
private=/private
usr=/usr
library=/Library
pam=$private/etc/pam.d
live=$pam/sudo_local
module=$usr/local/lib/pam_piano_fp.so
cli=$usr/local/bin/piano-fp-cli
mark='# PianoFingerprint sudo v1'
rule='auth sufficient /usr/local/lib/pam_piano_fp.so'

fail() { printf 'Fingerprint sudo: %s\n' "$*" >&2; exit 1; }
[[ $# == 1 ]] || fail 'usage: sudo /bin/bash -p sudo-local.sh check|enable|disable'
case $1 in check|enable|disable) action=$1 ;; *) fail 'expected check, enable or disable' ;; esac
[[ $(id -u) == 0 ]] || fail 'run as root on the tablet'

# Require physical paths owned by root:wheel, without third-party write access.
trusted() {
    local path=$1 type=$2 meta uid gid links listing
    [[ ! -L $path ]] || fail "symbolic link: $path"
    if [[ $type == dir ]]; then
        [[ -d $path ]] || fail "missing directory: $path"
    else
        [[ -f $path ]] || fail "missing file: $path"
    fi
    meta=$(stat -f '%u %g %Lp %l %z' "$path") || fail "cannot stat $path"
    read -r uid gid mode links size <<< "$meta"
    [[ $uid == 0 && $gid == 0 && $mode =~ ^[0-7]{3}$ && ( $type == dir || $links == 1 ) ]] &&
        (( (8#$mode & 0022) == 0 )) || fail "unsafe permissions or links: $path"
    listing=$(ls -lde "$path") || fail "cannot check access control lists: $path"
    [[ $listing != *$'\n'* ]] || fail "unexpected access control list: $path"
}
policy_file() {
    trusted "$1" file
    (( size <= 65536 )) && [[ $(tr -d '\011\012\040-\176' < "$1" | wc -c) -eq 0 ]] ||
        fail "unexpected policy format: $1"
}
exists() { [[ -e $1 || -L $1 ]]; }
# Apple sudo 802f972bdc92b5d54dea338bfcc1ac7ad30d1ef6, pam.d/sudo.
# Match complete active lines, including ordering. A different stack may
# enforce SSO, smart cards or other mandatory auth after the local include.
stock_policy() {
    policy_file "$pam/sudo"
    awk '
        /^[ \t]*(#|$)/ { next }
        { $1=$1; lines[++n]=$0 }
        END { exit !(n == 6 &&
            lines[1] == "auth include sudo_local" &&
            lines[2] == "auth sufficient pam_smartcard.so" &&
            lines[3] == "auth required pam_opendirectory.so" &&
            lines[4] == "account required pam_permit.so" &&
            lines[5] == "password required pam_deny.so" &&
            lines[6] == "session required pam_permit.so") }
    ' "$pam/sudo" || fail 'unrecognized sudo policy. Keep the existing password method.'
}
unmanaged() {
    local info path
    info=$(profiles status -type enrollment) || fail 'cannot determine device management status'
    [[ $info == $'Enrolled via DEP: No\nMDM enrollment: No' ]] ||
        fail 'managed Mac or unknown enrollment status'
    # OpenPAM can load managed policies before /etc and other locations
    # when a local file is empty. Do not shadow those configurations.
    for path in "$private/var/db/ManagedConfigurationFiles/com.apple.pam" \
        "$private/etc/pam.conf" "$usr/local/etc/pam.conf" \
        "$usr/local/etc/pam.d/sudo_local" "$usr/share/pam.d/sudo_local" \
        "$library"/{Preferences,Managed\ Preferences,Managed\ Preferences/*}/com.apple.{security.smartcard,extensiblesso}*.plist; do
        if exists "$path"; then fail "managed or alternate authentication policy: $path"; fi
    done
}
preflight() {
    local path
    stock_policy
    unmanaged
    for path in "$usr" "$usr/local" "$usr/local/lib" "$usr/local/bin"; do trusted "$path" dir; done
    trusted "$module" file
    # Apple OpenPAM tries the versioned name before the literal module.
    for path in "$module".[0-9]*; do
        if exists "$path"; then fail "ambiguous PAM module: $path"; fi
    done
    trusted "$cli" file
    codesign --verify --strict -R='identifier "com.unixnu.pam-piano-fp"' "$module" ||
        fail 'fingerprint PAM signature check failed'
    codesign --verify --strict -R='identifier "com.unixnu.piano-fp-cli"' "$cli" ||
        fail 'preflight tool signature check failed'
    "$cli" pam-preflight 9>&- || fail 'cannot load the fingerprint module or initialize sudo PAM'
}
for path in "$private" "$private/etc" "$pam"; do trusted "$path" dir; done
rollback=no
cleanup() {
    if [[ $rollback == yes ]] && cmp -s "$work/expected" "$live"; then
        if [[ -f $work/original ]]; then
            mv -f "$work/original" "$live" || fail "restore $work/original manually"
        else
            rm -f "$live" || fail 'could not undo the new sudo_local file'
        fi
    fi
    rm -f "$work/next" "$work/original" "$work/expected"
    rmdir "$work"
}
if [[ $action != check ]]; then
    # Keep this inode stable. The shell holds the advisory lock on fd 9
    # until exit, even when cleanup cannot run (SIGKILL or power loss).
    lock=$private/etc/.piano-sudo.lock
    if exists "$lock"; then trusted "$lock" file; fi
    exec 9>>"$lock"
    /usr/bin/lockf -s -t 0 9 || fail 'another edit is active or the sudo policy lock is unavailable'
    # Never reuse or delete snapshots left by an interrupted writer.
    work=$(mktemp -d "$private/etc/.piano-sudo-edit.XXXXXXXX")
    trap cleanup EXIT
    trap 'exit 1' HUP INT TERM
fi

# Keep any original inactive file after the two-line prefix, byte for
# byte. Its original mode stays in force.
source_kind=new
local_mode=444
active=no
if exists "$live"; then
    policy_file "$live"
    local_mode=$mode
    source_kind=existing
    input=$live
    if [[ $action != check ]]; then
        cp -p "$live" "$work/original"
        input=$work/original
    fi
    first=$(sed -n '1p' "$input")
    if [[ $first == "$mark new" || $first == "$mark existing" ]]; then
        [[ $(sed -n '2p' "$input") == "$rule" ]] || fail 'modified managed entry. Inspect sudo_local.'
        active=yes
        [[ $first != "$mark new" ]] || source_kind=new
    fi
    if [[ $action != disable ]]; then
        awk -v active="$active" 'active == "yes" && NR <= 2 {next}
            /^[ \t]*(#|$)/ {next} {exit 1}' "$input" || fail 'sudo_local already has an active authentication policy'
    fi
fi

# Recovery must work without the module, the CLI or the original OS version.
assert_detached() {
    awk '
        /^[ \t]*(#|$)/ { next }
        index(tolower($0), "pam_piano_fp") { exit 1 }
    ' "$1" || fail 'unrecognized or duplicate fingerprint entry. Inspect sudo_local.'
}
if [[ $action == disable ]]; then
    if [[ $active == yes ]]; then
        tail -n +3 "$input" > "$work/next"
        assert_detached "$work/next"
        cmp -s "$live" "$input" || fail 'sudo_local changed during removal'
        if [[ $source_kind == new && ! -s $work/next ]]; then
            rm -f "$live"
        else
            chmod "$local_mode" "$work/next"
            mv -f "$work/next" "$live"
        fi
    fi
    if exists "$live"; then
        policy_file "$live"
        assert_detached "$live"
    fi
    echo 'Fingerprint sudo disabled. No other authentication entries changed.'
    exit 0
fi

preflight
if [[ $action == check || $active == yes ]]; then
    echo "Fingerprint sudo preflight passed. Managed sudo_local entry: $active."
    exit 0
fi
printf '%s %s\n%s\n' "$mark" "$source_kind" "$rule" > "$work/next"
if [[ $source_kind == existing ]]; then
    cat "$work/original" >> "$work/next"
    cmp -s "$live" "$work/original" || fail 'sudo_local changed during installation'
elif exists "$live"; then
    fail 'sudo_local was created during installation'
fi
chmod "$local_mode" "$work/next"
cp "$work/next" "$work/expected"
rollback=yes
mv -f "$work/next" "$live"
# Initialize the full new PAM chain without asking for any credentials.
"$cli" pam-preflight 9>&- || fail 'new sudo PAM chain failed validation. Rolling back.'
rollback=no
echo 'Installed optional fingerprint support in sudo_local. Password authentication remains in the Apple policy.'
