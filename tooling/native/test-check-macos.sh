#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-or-later
# Use only synthetic OS responses, including in a developer's logged-in Mac session.
set -eu
cd "$(dirname "$0")"
fixture=$(mktemp -d)
mkdir -p "$fixture/computer-use/Codex Computer Use.app"
trap 'rmdir "$fixture/computer-use/Codex Computer Use.app" "$fixture/computer-use" "$fixture"' EXIT

run_check() (
    # No live mounts, service lists, system logs or version checks.
    HOME=/no-such-check-home
    CODEX_HOME=$helper_home
    uname() { echo Darwin; }
    id() { echo 501; }
    sw_vers() { echo "$build_fixture"; }
    sysctl() {
        case "$layout:$*" in
            'old:-n machdep.native_gop_refresh_hz') echo 144 ;;
            'data:-n machdep.piano_dpu_idle_state')
                echo 'state=lit display=on hz=120 adaptive=1 still_armed=1 avr_sample_hz=48 avr_us=2000000 avr_frames=96/95 why=do-not-print' ;;
            *) return 1 ;;
        esac
    }
    ioreg() {
        echo '"serial" = "do-not-print"'
        if [ "$layout" = old ] || [ "$layout" = missing ]; then return; fi
        echo '    "piano-dpu-refresh-mhz" = 119982'
    }
    mount() { printf '%s\n' "$volumes"; }
    # Simulate directory visibility, current-user access and object identity
    # separately from mount flags. A symlink on Data can still resolve to /.
    test() {
        case "$1" in
            -d) case "$layout:$2" in
                    old:/System/Volumes/Data/pkg|old:/System/Volumes/Data/System/Library/AssetsV2) return 1 ;;
                    missing:/Library/Developer) return 1 ;;
                esac ;;
            -w) [ "$2" = /Applications ] ;;
            *) [ "$2" = -ef ] && [ "$3" = "/System/Volumes/Data$1" ] && [ "$1" != /Users ] ;;
        esac
    }
    df() {
        [ "$1" = -P ] || exit 84
        case "$layout:$2" in
            old:/System/Library/AssetsV2|old:/pkg|old:/Library/Apple*) target=/ ;;
            missing:/pkg) return 1 ;;
            missing:/Library/Apple*) target=/Volumes/do-not-print ;;
            *) target=/System/Volumes/Data ;;
        esac
        printf 'Filesystem 512-blocks Used Available Capacity Mounted on\ndo-not-print 12 5 7 42%% %s\n' "$target"
    }
    diskutil() {
        [ "$1 $2" = 'info -plist' ] || exit 81
        if [ "$3" = / ]; then echo 'do-not-print'; else echo "$data_ref"; fi
    }
    plutil() {
        case "$2" in
            APFSContainerReference) cat ;;
            CFBundleShortVersionString) echo "$version_fixture" ;;
            *) exit 82 ;;
        esac
    }
    codesign() {
        [ "$1 $2 $3" = '--verify --deep --strict' ] || exit 83
        echo 'do-not-print' >&2
        [ "$valid" = yes ]
    }
    ls() { printf '%s\n' "$entries"; }
    tail() { [ "$*" = '-n 2000 /var/log/install.log' ] || exit 85; printf '%s\n' "$install_log"; }
    launchctl() {
        [ "$1" = print-disabled ] || exit 80
        case "$2" in
            system) printf '%s\n' "$system_settings" ;;
            gui/501) printf '%s\n' "$settings" ;;
            *) exit 86 ;;
        esac
    }
    xcode-select() { [ "$1" = --print-path ] && printf '%s\n' "$selected"; }
    pkgutil() {
        [ "$1" = --pkg-info ] || exit 87
        echo 'do-not-print'
        case "$2" in
            com.apple.pkg.CLTools_Executables) [ "$receipt" = yes ] ;;
            com.apple.pkg.XcodeSystemResources) [ "$resources" = yes ] ;;
            com.apple.pkg.MobileDeviceDevelopment) [ "$mobile" = yes ] ;;
            *) exit 88 ;;
        esac
    }
    . ./check-macos.command
)
has() { case "$result" in *"$1"*) ;; *) echo "missing: $1" >&2; exit 1 ;; esac; }
lacks() { case "$result" in *"$1"*) echo "unexpected: $1" >&2; exit 1 ;; esac; }

build_fixture=26C5035r
layout=old
data_ref='second-container'
helper_home=$fixture
version_fixture='26.1209.1002408'
valid=yes
volumes='disk-a on / (apfs, local, read-only, union)
disk-b on /System/Volumes/Data (apfs, local)'
entries='System
Library
Applications
System
Library
Applications
do-not-print'
settings='"com.apple.tccd" => disabled
"com.apple.bird" => true
"com.apple.cloudd" => enabled
"do-not-print" => disabled'
system_settings='"com.apple.mobileassetd" => disabled'
selected=/do-not-print/Xcode.app/Contents/Developer
receipt=no
resources=no
mobile=yes
install_log='IFJS: Package Authoring Error: access to path do-not-print
SUErrorDomain Code=209 "do-not-print"
system_installd[4193]: PackageKit: Install Failed: Error Domain=PKInstallErrorDomain Code=100 "do-not-print"
NSPOSIXErrorDomain Code=30 do-not-print'
result=$(run_check)
has 'union'
has 'Data 卷：未标记只读'
has 'GOP 当前档位 144 Hz'
lacks '自适应 30–120 Hz 已开启'
lacks '左右扫描计数'
lacks '面板最近测量'
has '/System/Library/AssetsV2  系统卷只读，当前用户不可直接写入，Data 对应目录不存在或不可见'
has '/pkg  系统卷只读，当前用户不可直接写入，Data 对应目录不存在或不可见'
has '/Library/Apple  系统卷只读，当前用户不可直接写入，与 Data 对应目录为同一对象'
has '/Library/Apple/System/Library/Receipts  系统卷只读'
has '/private/var/db/receipts  Data 卷未标记只读，当前用户不可直接写入'
has '/Library/Developer  Data 卷未标记只读，当前用户不可直接写入'
has '/Applications  Data 卷未标记只读，当前用户可写'
has '与 Data 对应目录的文件标识不同'
has '不同 APFS 容器'
has '本地助手版本 26.1209.1002408'
has '签名校验通过'
has '重复条目 /Applications × 2'
has '重复条目 /System × 2'
has '所选路径不存在或不可见'
has '未查到独立命令行工具收据'
has 'XcodeSystemResources  未查到安装收据'
has 'MobileDeviceDevelopment  已查到安装收据'
has '#67463'
has 'IFJS'
has '209'
has 'PKInstallErrorDomain 100'
has 'EROFS'
has 'com.apple.mobileassetd'
has 'com.apple.tccd'
has 'com.apple.bird'
lacks 'com.apple.cloudd'
lacks 'do-not-print'
lacks 'disk-a'

build_fixture=26C91
layout=data
data_ref='do-not-print'
version_fixture='do-not-print'
valid=no
volumes='disk-a on / (apfs, sealed, read-only)
disk-b on /System/Volumes/Data (apfs, local)'
entries='System
Library
Applications
Users'
settings='"com.apple.tccd" => false'
system_settings=''
selected=.
receipt=yes
resources=yes
mobile=no
install_log='SUErrorDomain Code=2091
PKInstallErrorDomain Code=1001
OtherErrorDomain Code=100
NSPOSIXErrorDomain Code=301'
result=$(run_check)
has '根目录未见 union 标记'
has '面板最近测量 119.98 Hz'
has '自适应 30–120 Hz 已开启'
has '上次降频目标 48 Hz，左右扫描计数折算 48.00 / 47.50 Hz（2.00 秒）'
lacks 'GOP 当前档位'
has '未见重复'
has '存在独立命令行工具的安装收据'
has 'XcodeSystemResources  已查到安装收据'
has 'MobileDeviceDevelopment  未查到安装收据'
has '/System/Library/AssetsV2  Data 卷未标记只读'
has '/pkg  Data 卷未标记只读'
has '同一 APFS 容器'
has '签名未通过'
lacks 'do-not-print'
lacks '已明确停用'
lacks '#67463'
lacks '近期安装日志'

volumes='disk-b on /System/Volumes/Data (apfs, read-only, local)'
layout=missing
data_ref=''
helper_home=/no-such-check-home
entries=''
install_log='system_installd: Error Domain=PKInstallErrorDomain Code=100'
result=$(run_check)
has '无法读取根挂载信息'
has '驱动未提供可用的刷新率读数'
lacks 'GOP 当前档位'
lacks '面板最近测量'
has '无法确认根目录枚举结果'
has 'Data 卷：只读'
has '/System/Library/AssetsV2  Data 卷只读'
has '/Library/Developer  不存在或不可见，可见 Data 对应目录'
has '/pkg  挂载点未确认'
has '/Library/Apple  挂载点未确认'
has 'PKInstallErrorDomain 100'
lacks 'EROFS'
lacks 'do-not-print'
has '无法核对 APFS 容器'
has '未找到本地助手'
echo 'PASS macOS desktop checks'
