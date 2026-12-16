#!/usr/bin/env bash
# One-time system setup for the board plantpi runs on. Run as root:
#   sudo bash ~/plantpi/deploy/setup-system.sh
#
# Enables the header I2C bus, gives the camera ISP enough GPU memory on a
# Raspberry Pi, and turns off services a headless plant monitor does not need.
#
# Raspberry Pi OS and the u-boot images configure the device tree in completely
# different files, so this detects which it is on. It will not write a
# Raspberry Pi config.txt onto a board that has none: an empty
# /boot/firmware/config.txt is ignored by every bootloader that is not the
# Pi's, so creating one would look like it worked and change nothing.
set -euo pipefail

PI_CONFIG="${PI_CONFIG:-/boot/firmware/config.txt}"
ARMBIAN_ENV="${ARMBIAN_ENV:-/boot/armbianEnv.txt}"
# Armbian and the vendor's own Ubuntu/Debian images use the same u-boot
# key=value format, under different names.
ORANGEPI_ENV="${ORANGEPI_ENV:-/boot/orangepiEnv.txt}"
GPIO_RULES="${GPIO_RULES:-/etc/udev/rules.d/60-plantpi-gpio.rules}"
SYSFS_GPIO="${SYSFS_GPIO:-/sys/class/gpio}"

# Where a u-boot image keeps its compiled overlays.
OVERLAY_DIRS="${OVERLAY_DIRS:-/boot/dtb/allwinner/overlay /boot/dtb/overlay /boot/overlay-user}"

# Set I2C_OVERLAY to force a particular overlay name; left empty, the one that
# is actually installed is used.
I2C_OVERLAY="${I2C_OVERLAY:-}"

# The shell reports a failed redirect itself, so the file has to be checked
# before it is opened rather than relying on tr's stderr being discarded.
model() {
    if [ -r /proc/device-tree/model ]; then
        tr -d '\0' < /proc/device-tree/model
    else
        echo "unknown"
    fi
}

# Apply a sed script to a file in place. Not `sed -i`: that flag means
# different things to GNU and BSD sed (BSD reads the next argument as a backup
# suffix), so the portable spelling is a temporary file. Writing back with cat
# rather than mv keeps the original inode, owner and mode, which matters for a
# file the bootloader reads.
edit_in_place() {
    local script="$1" file="$2" tmp
    tmp="$(mktemp)"
    sed "$script" "$file" > "$tmp"
    cat "$tmp" > "$file"
    rm -f "$tmp"
}

setup_raspberry_pi() {
    echo "Raspberry Pi detected: $(model)"

    # raspi-config also reloads the module config; fall back to the
    # config.txt line if it is not installed.
    if command -v raspi-config >/dev/null 2>&1; then
        raspi-config nonint do_i2c 0
    else
        grep -q '^dtparam=i2c_arm=on' "$PI_CONFIG" || echo 'dtparam=i2c_arm=on' >> "$PI_CONFIG"
    fi

    # The camera ISP needs 128M on a 512M Zero 2 W; a fresh image defaults to
    # 64M, and a headless image is often set far lower. Below ~128M the
    # VideoCore firmware cannot start its VCHI services, bcm2835-isp registers
    # no device nodes, and libcamera reports no usable camera -- with an error
    # that says nothing about memory.
    edit_in_place '/^gpu_mem=/d' "$PI_CONFIG"
    echo 'gpu_mem=128' >> "$PI_CONFIG"
    echo "Set gpu_mem=128 (needed by the camera ISP)."
}

# Overlay names are not consistent between images: Armbian ships
# sun50i-h616-i2c1-pi.dtbo while the Orange Pi Ubuntu image ships
# sun50i-h616-pi-i2c1.dtbo for the same bus on the same SoC. Hardcoding either
# spelling writes a name that resolves to no file on the other, and u-boot
# fails that silently. So use whichever one is actually installed.
find_i2c_overlay() {
    local prefix="$1" dir name
    for dir in $OVERLAY_DIRS; do
        [ -d "$dir" ] || continue
        for name in pi-i2c1 i2c1-pi; do
            if [ -f "$dir/$prefix-$name.dtbo" ]; then
                echo "$name"
                return 0
            fi
        done
    done
    return 1
}

# Armbian and the vendor images share this format: an overlay_prefix naming the
# SoC, and a space-separated overlays list of bare names.
setup_uboot_env() {
    local env_file="$1" prefix overlay
    echo "u-boot board detected: $(model)"
    echo "Device tree configured in $env_file"

    # A missing prefix means no overlay name can be resolved, so say so rather
    # than guessing at the SoC.
    prefix="$(sed -n 's/^overlay_prefix=//p' "$env_file" | head -1)"
    if [ -z "$prefix" ]; then
        echo "WARNING: no overlay_prefix in $env_file; add one for your SoC" >&2
        echo "         (for example overlay_prefix=sun50i-h616) and re-run." >&2
        return
    fi

    if grep -qE '^overlays=.*\bi2c' "$env_file"; then
        echo "An I2C overlay is already enabled; leaving the overlays line alone."
        show_overlay_lines "$env_file"
        return
    fi

    if [ -n "$I2C_OVERLAY" ]; then
        overlay="$I2C_OVERLAY"
    elif overlay="$(find_i2c_overlay "$prefix")"; then
        echo "Found $prefix-$overlay.dtbo installed; using overlay name $overlay."
    else
        echo "WARNING: no I2C overlay found for prefix $prefix in:" >&2
        echo "         $OVERLAY_DIRS" >&2
        echo "         Set I2C_OVERLAY to the right name and re-run." >&2
        return
    fi

    if grep -q '^overlays=' "$env_file"; then
        edit_in_place "s/^overlays=\(.*\)$/overlays=\1 $overlay/" "$env_file"
        echo "Added $overlay to the existing overlays line."
    else
        echo "overlays=$overlay" >> "$env_file"
        echo "Added overlays=$overlay."
    fi
    show_overlay_lines "$env_file"
}

# armbian-config is known to write the SoC prefix into the overlay name, after
# which the overlay silently does not load. Show the lines so a mangled value
# is visible now rather than as three dead sensors later.
show_overlay_lines() {
    echo "Check this reads as a bare overlay name, with no SoC prefix repeated in it:"
    grep -E '^(overlay_prefix|overlays)=' "$1" | sed 's/^/    /'
}

# Reading a device needs membership of its group; without it every sensor on
# that bus fails with a permission error that looks exactly like absent
# hardware.
ensure_group_member() {
    local group="$1" user="${SUDO_USER:-}"
    [ -n "$user" ] || return 0
    getent group "$group" > /dev/null 2>&1 || return 0
    if id -nG "$user" | tr ' ' '\n' | grep -qx "$group"; then
        echo "$user is already in the $group group."
    else
        usermod -aG "$group" "$user"
        echo "Added $user to the $group group (log out and back in for it to take)."
    fi
}

# Some vendor images ship the GPIO character device as root-only and have no
# gpio group at all. The effect is confusing: every I2C sensor works while the
# one-wire air sensor alone fails, which reads as a broken sensor rather than
# as a permissions problem. periph needs this to enumerate pins.
setup_gpio_access() {
    if ! getent group gpio > /dev/null 2>&1; then
        groupadd -r gpio
        echo "Created the gpio group."
    fi

    if [ -f "$GPIO_RULES" ]; then
        echo "$GPIO_RULES is already present."
    else
        cat > "$GPIO_RULES" <<'RULES'
# Installed by plantpi: let the gpio group use the GPIO character device and
# the older sysfs interface, so a one-wire sensor can be read without root.
#
# Exporting a pin creates its attributes under /sys/devices, and
# /sys/class/gpio/gpioN is only a symlink to them. chown -R does not follow
# symlinks, so fixing the class directory alone leaves value and direction
# owned by root -- which fails at the point of reading the sensor rather than
# at export, long after it looks like it worked. %p is the devpath of the
# device being added, so this fixes the real files.
SUBSYSTEM=="gpio", KERNEL=="gpiochip*", GROUP="gpio", MODE="0660"
SUBSYSTEM=="gpio", ACTION=="add", PROGRAM="/bin/sh -c 'chown -R root:gpio /sys%p /sys/class/gpio 2>/dev/null; chmod -R 770 /sys%p /sys/class/gpio 2>/dev/null'"
RULES
        echo "Wrote $GPIO_RULES."
    fi

    ensure_group_member gpio

    # Apply to the devices that already exist, so this does not need a reboot
    # of its own on top of the one the overlay needs.
    if command -v udevadm > /dev/null 2>&1; then
        udevadm control --reload-rules 2>/dev/null || true
        udevadm trigger --subsystem-match=gpio 2>/dev/null || true
    fi
    chgrp gpio /dev/gpiochip* 2>/dev/null || true
    chmod 660 /dev/gpiochip* 2>/dev/null || true

    # The udev rule above covers /sys/class/gpio at boot, when those nodes are
    # added. It cannot cover the ones already present, and periph registers a
    # pin from the deprecated sysfs interface that shadows the character
    # device's pin of the same name -- so leaving sysfs unreadable makes the
    # pin resolve to one that cannot be opened, while the usable one is hidden
    # behind it. Fix the live nodes too.
    if [ -d "$SYSFS_GPIO" ]; then
        chown -R root:gpio "$SYSFS_GPIO" 2>/dev/null || true
        chmod -R 770 "$SYSFS_GPIO" 2>/dev/null || true

        # Any pin already exported has its attributes elsewhere, reached
        # through a symlink that chown -R will not follow. Resolve each one
        # and fix the real directory, or a pin exported before this ran stays
        # unreadable until something re-exports it.
        for link in "$SYSFS_GPIO"/gpio[0-9]*; do
            [ -e "$link" ] || continue
            target="$(readlink -f "$link" 2>/dev/null)" || continue
            [ -n "$target" ] || continue
            chown -R root:gpio "$target" 2>/dev/null || true
            chmod -R 770 "$target" 2>/dev/null || true
            echo "Fixed already-exported $(basename "$link")."
        done
        echo "Granted the gpio group access to $SYSFS_GPIO."
    fi
}

if [ -f "$ARMBIAN_ENV" ]; then
    setup_uboot_env "$ARMBIAN_ENV"
elif [ -f "$ORANGEPI_ENV" ]; then
    setup_uboot_env "$ORANGEPI_ENV"
elif [ -f "$PI_CONFIG" ]; then
    setup_raspberry_pi
else
    echo "WARNING: none of $ARMBIAN_ENV, $ORANGEPI_ENV or $PI_CONFIG exists." >&2
    echo "         Enable the header I2C bus however this board does it," >&2
    echo "         then re-run to disable the unneeded services." >&2
fi

ensure_group_member i2c
setup_gpio_access

# Never boot into the desktop, even if a display manager is installed.
systemctl set-default multi-user.target
systemctl disable --now lightdm.service 2>/dev/null || true

# Headless-only system services. Not all of these exist on every board or
# distribution, which is what the || true is for.
systemctl disable --now bluetooth.service 2>/dev/null || true
systemctl disable --now hciuart.service 2>/dev/null || true
systemctl disable --now rpcbind.service rpcbind.socket 2>/dev/null || true
systemctl disable --now nfs-blkmap.service nfs-client.target 2>/dev/null || true
systemctl disable --now rpc-statd.service rpc-statd-notify.service 2>/dev/null || true
systemctl disable --now cups.service cups.socket cups.path cups-browsed.service 2>/dev/null || true
systemctl disable --now ModemManager.service 2>/dev/null || true

# Optional: cloud-init has already provisioned this card. Disabling it saves
# several seconds at boot, but leave it on if you re-provision with Imager.
# touch /etc/cloud/cloud-init.disabled

# Optional: reclaim disk space by removing the desktop packages too.
# apt purge --autoremove -y lightdm lightdm-gtk-greeter labwc \
#     xserver-xorg* raspberrypi-ui-mods lxde* firefox* chromium* vlc*

cat <<'NEXT'

Done. Reboot to apply the device-tree changes:
    sudo reboot

After the reboot, find which bus the sensors landed on. The /dev/i2c-N number
does not reliably match the overlay name, so check rather than assume:

    i2cdetect -l                 # which bus is which
    for b in $(ls /dev/i2c-* | sed 's|.*-||'); do echo "bus $b"; i2cdetect -y $b; done

plantpi's sensors answer at 0x10 (VEML7700), 0x39 (AS7343) and 0x48 (ADS1115);
an SHT4x air sensor answers at 0x44. Pass the bus that shows them as -i2c N.

Find the GPIO line for the one-wire air sensor the same way -- the name
depends on the board, and GPIO4 is a Raspberry Pi name that means nothing
elsewhere:

    gpioinfo | grep -i -A2 -B2 'line *269'   # PI13, header pin 7 on a Zero 2W

Packages you may still need:
    apt install i2c-tools        # i2cdetect, for the check above
    apt install gpiod            # gpioinfo, for the check above
    apt install ffmpeg           # only for -camera-backend usb
NEXT
