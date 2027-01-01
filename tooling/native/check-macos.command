#!/bin/sh
# SPDX-License-Identifier: GPL-2.0-or-later
# Run in the affected desktop account. No developer tools, network, sudo or TCC queries.
set -u
PATH=/usr/bin:/bin:/usr/sbin:/sbin
LC_ALL=C
export PATH LC_ALL

if [ "$(uname -s)" != Darwin ]; then
    echo '请在需要检查的 macOS 桌面上运行。' >&2
    exit 2
fi
uid=$(id -u) || exit 2
if [ "$uid" = 0 ]; then
    echo '请用登录桌面的普通用户运行，不要使用 sudo。' >&2
    exit 2
fi

# Report only the selected system paths. Never print volume identifiers, user paths or app inventories.
build=$(sw_vers -buildVersion 2>/dev/null) || build=unknown
case "$build" in ''|*[!A-Za-z0-9]*) build=unknown ;; esac
printf 'macOS build %s\n' "$build"
echo '【显示刷新率】'
# A sample of the active GOP mode and the last panel measurement are
# different observations. Neither counts frames produced by WindowServer.
gop=$(sysctl -n machdep.native_gop_refresh_hz 2>/dev/null) || gop=''
mhz=$(ioreg -r -c PianoDpu -l -w 0 2>/dev/null | awk '
    /"piano-dpu-refresh-mhz" = / && $NF ~ /^[0-9]+$/ {print $NF; exit}')
printf '%s\n%s\n' "$gop" "$mhz" | awk '
    NR == 1 && /^[0-9]+$/ && $1 >= 1 && $1 <= 240 {printf "GOP 当前档位 %d Hz\n", $1; seen=1}
    NR == 2 && /^[0-9]+$/ && $1 >= 1000 && $1 <= 240000 {printf "面板最近测量 %.2f Hz\n", $1 / 1000; seen=1}
    END {if (!seen) print "驱动未提供可用的刷新率读数。"}'
# The last completed AVR interval includes actual frame counts from both
# halves of the display. Do not print the raw sysctl or its free-text fields.
sysctl -n machdep.piano_dpu_idle_state 2>/dev/null | awk '
    {
        for (i=1; i<=NF; i++) {
            split($i,p,"=")
            if ($i ~ /^avr_frames=[0-9]+\/[0-9]+$/) split(p[2],f,"/")
            if ($i ~ /^avr_us=[0-9]+$/) us=p[2]+0
            if ($i ~ /^avr_sample_hz=(30|48|50|60)$/) hz=p[2]+0
            if ($i=="adaptive=1") selected=1
            if ($i=="still_armed=1") ready=1
            if ($i=="display=on") lit=1
        }
        if (selected && ready && lit) print "自适应 30–120 Hz 已开启"
        if (hz && us>=500000 && f[1]!="" && f[2]!="")
            printf "上次降频目标 %d Hz，左右扫描计数折算 %.2f / %.2f Hz（%.2f 秒）\n", hz, f[1]*1000000/us, f[2]*1000000/us, us/1000000
    }'
echo '单次读数无法确认自适应切换或窗口实际帧率。'
echo '【Finder 和开发目录】'
mounts=$(mount 2>/dev/null) || mounts=''
data=/System/Volumes/Data
printf '%s\n' "$mounts" | awk '
    / on \/ \(/ { roots++; if (/[, (]union[,)]/) unioned=1 }
    / on \/System\/Volumes\/Data \(/ { data=1; if (/read-only/) ro=1 }
    END {
        if (unioned) print "根目录使用 union 叠加挂载，同名条目可能重复显示。"
        else if (roots) print "根目录未见 union 标记。"
        else print "无法读取根挂载信息。"
        print "Data 卷：" (!data ? "未确认" : ro ? "只读，检查安装布局" : "未标记只读")
    }'
# Different APFS volumes normally have different identifiers even within a
# single container. Only compare container references and never print them.
container() {
    diskutil info -plist "$1" 2>/dev/null | plutil -extract APFSContainerReference raw -o - - 2>/dev/null
}
if system_container=$(container /) && data_container=$(container "$data") &&
    [ -n "$system_container" ] && [ -n "$data_container" ]; then
    if [ "$system_container" = "$data_container" ]; then echo '系统与 Data 在同一 APFS 容器中。'
    else echo '系统与 Data 分属不同 APFS 容器，请核对安装布局。'; fi
else
    echo '无法核对 APFS 容器。'
fi
if names=$(ls -1f / 2>/dev/null); then
    printf '%s\n' "$names" | awk '
        /^(System|Applications|Library|Users|Volumes|private|usr)$/ { seen[$0]++ }
        END {
            for (name in seen) if (seen[name] > 1) { count++; print "重复条目 /" name " × " seen[name] }
            if (count) print "不要删除同名目录。"
            else if (seen["System"]) print "根目录枚举未见重复的常用系统目录。"
            else print "无法确认根目录枚举结果。"
        }'
else
    echo '无法列出根目录。'
fi

# Follow the directory to its backing mount, including links under /Library.
# A matching Data path can itself link back to the read-only system volume.
# Only classify the two known mount points. Never print a device or volume name.
volume() {
    where=$(df -P "$1" 2>/dev/null | awk 'NR == 2 && NF == 6 { print $6 }')
    case "$where" in
        /) label='系统卷' ;;
        "$data") label='Data 卷' ;;
        *) echo '挂载点未确认'; return ;;
    esac
    printf '%s\n' "$mounts" | awk -v path="$where" -v label="$label" '
        index($0, " on " path " (") { found++; if (/[, (]read-only[,)]/) ro=1 }
        END { print label (found != 1 ? "状态未确认" : ro ? "只读" : "未标记只读") }'
}

# -w only checks effective access for this user. No write probes or elevation.
directory() {
    access='不存在或不可见'
    if test -d "$1"; then
        access='当前用户不可直接写入'
        if test -w "$1"; then access='当前用户可写'; fi
        if [ -n "${3:-}" ]; then access="$(volume "$1")，$access"; fi
    fi
    pairing=''
    if [ -n "${3:-}" ]; then
        if ! test -d "$3"; then pairing='，Data 对应目录不存在或不可见'
        elif ! test -d "$1"; then pairing='，可见 Data 对应目录'
        elif test "$1" -ef "$3"; then pairing='，与 Data 对应目录为同一对象'
        else pairing='，与 Data 对应目录的文件标识不同'; fi
    fi
    printf '%s  %s%s\n' "$2" "$access" "$pairing"
}
for dir in /Applications /Library /Users /private/var /System/Library/AssetsV2 /pkg /Library/Apple \
    /Library/Apple/System/Library/Receipts /private/var/db/receipts /Library/Developer; do
    directory "$dir" "$dir" "$data$dir"
done
directory "$HOME" '~'
directory "$HOME/Library" '~/Library'
directory "$HOME/Library/Developer" '~/Library/Developer'
echo '系统卷通常只读。当前用户的写入能力不能代表系统安装服务的权限。'

echo '【Xcode】'
dev=$(xcode-select --print-path 2>/dev/null) || dev=''
case "$dev" in
    '') active='未选择或无法读取' ;;
    */AppTranslocation/*) active='临时隔离路径，请核对实际安装位置' ;;
    /Volumes/*) active='其他挂载卷，请核对是否仍在安装镜像中' ;;
    /Library/Developer/CommandLineTools) active='独立命令行工具' ;;
    *.app/Contents/Developer) active='Xcode 开发目录' ;;
    *) active='其他开发目录' ;;
esac
if [ -n "$dev" ] && [ ! -d "$dev" ]; then active='所选路径不存在或不可见'; fi
printf '当前工具链  %s\n' "$active"
full=no
for root in /Applications/Xcode*.app/Contents/Developer "$dev"; do
    if [ -n "$root" ] && [ -x "$root/usr/bin/xcodebuild" ]; then full=yes; break; fi
done
if [ "$full" = yes ]; then echo '检测到 Xcode 的 xcodebuild 文件。'
else echo '在应用程序目录和当前开发目录未找到 xcodebuild。'; fi
if pkgutil --pkg-info com.apple.pkg.CLTools_Executables >/dev/null 2>&1; then
    echo '存在独立命令行工具的安装收据。'
else
    echo '未查到独立命令行工具收据，完整版 Xcode 可以单独提供工具。'
fi
for component in XcodeSystemResources MobileDeviceDevelopment; do
    if pkgutil --pkg-info "com.apple.pkg.$component" >/dev/null 2>&1; then
        printf '%s  已查到安装收据\n' "$component"
    else
        printf '%s  未查到安装收据或无法读取\n' "$component"
    fi
done
# Match signatures in a bounded read. They can come from other installations.
# Do not print actual log messages, even on a parse error.
if recent=$(tail -n 2000 /var/log/install.log 2>/dev/null); then
    printf '%s\n' "$recent" | awk '
        /IFJS:.*(access to path|allow-external-scripts|allow-external)/ { ifjs=1 }
        /SUErrorDomain.*Code=209([^0-9]|$)/ { update=1 }
        /PKInstallErrorDomain[[:space:]]+Code=100([^0-9]|$)/ { auth=1 }
        /[Rr]ead-only file system|NSPOSIXErrorDomain[[:space:]]+Code=30([^0-9]|$)/ { ro=1 }
        END {
            if (ifjs || update || auth || ro) print "近期安装日志中的线索（可能来自其他安装）"
            if (ifjs) print "  IFJS 安装包路径访问受限"
            if (update) print "  软件更新服务错误 209"
            if (auth) print "  PKInstallErrorDomain 100 安装授权失败，具体原因未确认"
            if (ro) print "  文件系统只读 EROFS"
        }'
else
    echo '安装日志不可用，跳过。'
fi

echo '【Codex Computer Use】'
# Check the local helper without launching it or treating a valid signature
# as evidence of a privacy grant. Newer distributions may use other paths.
helper="${CODEX_HOME:-$HOME/.codex}/computer-use/Codex Computer Use.app"
if [ -d "$helper" ]; then
    version=$(plutil -extract CFBundleShortVersionString raw -o - "$helper/Contents/Info.plist" 2>/dev/null) || version=''
    case "$version" in
        ''|*[!0-9.]*) ;;
        *) if [ "${#version}" -le 32 ]; then printf '本地助手版本 %s\n' "$version"; fi ;;
    esac
    if codesign --verify --deep --strict "$helper" >/dev/null 2>&1; then
        echo '本地助手签名校验通过。'
    else
        echo '本地助手签名未通过校验或无法验证，请核对客户端安装。'
    fi
else
    echo '常用位置未找到本地助手，其他安装位置未检查。'
fi
if [ "$build" = 26C5035r ]; then
    echo '此 Beta 构建有 Computer Use 重复授权报告（openai/codex #67463）。'
fi
echo '请分别核对屏幕录制和控制目标应用的授权。若设置为每次询问，重复提示是预期行为。'
echo '【授权、安装、App Store 和 iCloud 服务】'
# Only flag explicit launchd overrides. An idle on-demand service may not be loaded.
overrides() {
    domain=$1
    shift
    if ! table=$(launchctl print-disabled "$domain" 2>/dev/null); then
        echo '无法读取此会话的服务设置。'
        return
    fi
    for label do
        printf '%s\n' "$table" | awk -v key="\"$label\"" '
            $1 == key && $2 == "=>" && $3 ~ /^(disabled|true)([,;]|$)/ {print "已明确停用 " $1}'
    done
}
overrides system com.apple.tccd.system com.apple.softwareupdated com.apple.mobileassetd com.apple.appstored com.apple.installd com.apple.system_installd com.apple.appinstalld
overrides "gui/$uid" com.apple.tccd com.apple.replayd com.apple.appstoreagent com.apple.storeaccountd com.apple.accountsd com.apple.akd com.apple.bird com.apple.cloudd
echo '未读取应用权限或账户信息。'
echo '没有停用提示不代表已获授权、App Store 可下载或 iCloud 已同步。'
