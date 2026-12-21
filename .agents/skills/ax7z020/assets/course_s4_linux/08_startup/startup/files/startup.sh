#!/bin/sh

start() {
    device=/dev/mmcblk0p1
    mountpoint=/sd
    script=$mountpoint/startup.sh

    mounted_device=$(awk -v target="$mountpoint" '$2 == target { print $1; exit }' /proc/mounts) || return 1
    case "$mounted_device" in
        '')
            mkdir -p "$mountpoint" || return 1
            mount -t vfat "$device" "$mountpoint" || return 1
            ;;
        "$device") ;;
        *)
            printf '%s is already mounted from %s\n' "$mountpoint" "$mounted_device" >&2
            return 1
            ;;
    esac

    if [ -f "$script" ]; then
        /bin/sh "$script"
    fi
}

case "$1" in
    start|restart) start ;;
    stop) exit 0 ;;
    *)
        printf 'Usage: %s {start|stop|restart}\n' "$0" >&2
        exit 1
        ;;
esac
