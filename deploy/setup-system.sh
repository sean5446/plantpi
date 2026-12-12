#!/usr/bin/env bash
# One-time system setup for the board plantpi runs on. Run as root:
#   sudo bash ~/plantpi/deploy/setup-system.sh
#
# Enables the header I2C bus, gives the camera ISP enough GPU memory on a
# Raspberry Pi, and turns off services a headless plant monitor does not need.
#
# Raspberry Pi OS and Armbian configure the device tree in completely different
# files, so this detects which it is on. It will not write a Raspberry Pi
# config.txt onto a board that has none: an empty /boot/firmware/config.txt is
# ignored by every bootloader that is not the Pi's, so creating one would look
# like it worked and change nothing.
set -euo pipefail

PI_CONFIG="${PI_CONFIG:-/boot/firmware/config.txt}"
ARMBIAN_ENV="${ARMBIAN_ENV:-/boot/armbianEnv.txt}"

# The overlay that puts I2C on header pins 3 and 5. Correct for the Allwinner
# H616/H618 boards (Orange Pi Zero 2W and relatives); override for another SoC.
I2C_OVERLAY="${I2C_OVERLAY:-i2c1-pi}"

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

setup_armbian() {
    echo "Armbian detected: $(model)"

    # Armbian needs the SoC prefix and the overlay named separately. A missing
    # prefix means the overlay cannot be resolved, so say so rather than
    # guessing at the SoC.
    if ! grep -q '^overlay_prefix=' "$ARMBIAN_ENV"; then
        echo "WARNING: no overlay_prefix in $ARMBIAN_ENV; add one for your SoC" >&2
        echo "         (for example overlay_prefix=sun50i-h616) and re-run." >&2
        return
    fi

    if grep -qE '^overlays=.*\bi2c' "$ARMBIAN_ENV"; then
        echo "An I2C overlay is already enabled; leaving $ARMBIAN_ENV alone."
    elif grep -q '^overlays=' "$ARMBIAN_ENV"; then
        edit_in_place "s/^overlays=\(.*\)$/overlays=\1 $I2C_OVERLAY/" "$ARMBIAN_ENV"
        echo "Added $I2C_OVERLAY to the existing overlays line."
    else
        echo "overlays=$I2C_OVERLAY" >> "$ARMBIAN_ENV"
        echo "Added overlays=$I2C_OVERLAY."
    fi

    # armbian-config is known to write the SoC prefix into the overlay name,
    # after which the overlay silently does not load. Show the line so a
    # mangled value is visible now rather than as three dead sensors later.
    echo "Check this reads as a bare overlay name, with no SoC prefix repeated in it:"
    grep -E '^(overlay_prefix|overlays)=' "$ARMBIAN_ENV" | sed 's/^/    /'
}

if [ -f "$ARMBIAN_ENV" ]; then
    setup_armbian
elif [ -f "$PI_CONFIG" ]; then
    setup_raspberry_pi
else
    echo "WARNING: neither $ARMBIAN_ENV nor $PI_CONFIG exists." >&2
    echo "         Enable the header I2C bus however this board does it," >&2
    echo "         then re-run to disable the unneeded services." >&2
fi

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

Packages you may still need:
    apt install i2c-tools        # i2cdetect, for the check above
    apt install ffmpeg           # only for -camera-backend usb
NEXT
