#!/usr/bin/env bash
# One-time system setup for the plantpi Pi. Run as root:
#   sudo bash ~/plantpi/setup-system.sh
#
# Enables the header I2C bus, gives the camera ISP enough GPU memory, and
# turns off services a headless plant monitor does not need.
set -euo pipefail

CONFIG=/boot/firmware/config.txt

# Header I2C. raspi-config also reloads the module config; fall back to the
# config.txt line if it is not installed.
if command -v raspi-config >/dev/null 2>&1; then
    raspi-config nonint do_i2c 0
else
    grep -q '^dtparam=i2c_arm=on' "$CONFIG" || echo 'dtparam=i2c_arm=on' >> "$CONFIG"
fi

# The camera ISP needs 128M on a 512M Zero 2 W; a fresh image defaults to 64M.
sed -i '/^gpu_mem=/d' "$CONFIG"
echo 'gpu_mem=128' >> "$CONFIG"

# Never boot into the desktop, even if a display manager is installed.
systemctl set-default multi-user.target
systemctl disable --now lightdm.service 2>/dev/null || true

# Headless-only system services.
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

echo
echo "Done. Reboot to apply the I2C and GPU-memory changes:"
echo "  sudo reboot"
