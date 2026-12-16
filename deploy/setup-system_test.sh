#!/usr/bin/env bash
# Tests for setup-system.sh. Run from anywhere:
#   bash deploy/setup-system_test.sh
#
# The script edits boot configuration as root on a board we may not have, so
# it is exercised against temporary files instead: PI_CONFIG and ARMBIAN_ENV
# are overridable for exactly this, and the system-changing commands are
# stubbed out on PATH. That covers the part worth testing -- which file it
# decides to edit, and what it writes -- on a laptop.
set -uo pipefail

SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/setup-system.sh"
SANDBOX="$(mktemp -d)"
trap 'rm -rf "$SANDBOX"' EXIT

# Stub everything that would change this machine. getent reports "no such
# group" so the group-creating path is the one exercised; the rest succeed
# silently. Without these the script would try to add real groups and write
# real udev rules on whatever machine runs the tests.
mkdir -p "$SANDBOX/bin"
for cmd in systemctl raspi-config groupadd usermod udevadm chgrp chmod; do
    printf '#!/bin/sh\nexit 0\n' > "$SANDBOX/bin/$cmd"
    chmod +x "$SANDBOX/bin/$cmd"
done
# chown records what it was asked to change, so the symlink resolution below
# can be asserted rather than assumed.
printf '#!/bin/sh\necho "$@" >> "%s/chown.log"\nexit 0\n' "$SANDBOX" > "$SANDBOX/bin/chown"
chmod +x "$SANDBOX/bin/chown"
printf '#!/bin/sh\nexit 2\n' > "$SANDBOX/bin/getent"
chmod +x "$SANDBOX/bin/getent"
export PATH="$SANDBOX/bin:$PATH"

failures=0
check() {
    if [ "$2" = "$3" ]; then
        echo "  PASS $1"
    else
        echo "  FAIL $1"
        echo "    got:  $2"
        echo "    want: $3"
        failures=$((failures + 1))
    fi
}

# Run the script against a case directory, with neither real boot file in reach.
run_case() {
    local dir="$1"
    mkdir -p "$SANDBOX/$dir"
    ARMBIAN_ENV="$SANDBOX/$dir/armbianEnv.txt" \
    ORANGEPI_ENV="$SANDBOX/$dir/orangepiEnv.txt" \
    PI_CONFIG="$SANDBOX/$dir/config.txt" \
    OVERLAY_DIRS="$SANDBOX/$dir/overlay" \
    GPIO_RULES="$SANDBOX/$dir/60-plantpi-gpio.rules" \
    SYSFS_GPIO="$SANDBOX/$dir/sysfs-gpio" \
        bash "$SCRIPT" 2>&1
}

# Install a fake compiled overlay so the name-discovery path has something to
# find, the way a real image ships them.
fake_overlay() {
    mkdir -p "$SANDBOX/$1/overlay"
    touch "$SANDBOX/$1/overlay/$2.dtbo"
}

echo "Armbian: appends to an existing overlays line"
mkdir -p "$SANDBOX/c1"
printf 'verbosity=1\noverlay_prefix=sun50i-h616\noverlays=uart5\n' > "$SANDBOX/c1/armbianEnv.txt"
fake_overlay c1 sun50i-h616-i2c1-pi
out="$(run_case c1)"
check "overlay added" "$(grep '^overlays=' "$SANDBOX/c1/armbianEnv.txt")" "overlays=uart5 i2c1-pi"
check "existing overlay kept" "$(grep -c 'uart5' "$SANDBOX/c1/armbianEnv.txt")" "1"
check "prefix untouched" "$(grep -c '^overlay_prefix=sun50i-h616$' "$SANDBOX/c1/armbianEnv.txt")" "1"
# sed -i means different things to GNU and BSD sed; this catches a regression
# back to it, which would silently edit nothing on one of the two.
check "no sed or redirect errors" "$(echo "$out" | grep -ci 'no such file\|undefined label')" "0"

echo "Armbian: creates the overlays line when there is none"
mkdir -p "$SANDBOX/c2"
printf 'verbosity=1\noverlay_prefix=sun50i-h616\n' > "$SANDBOX/c2/armbianEnv.txt"
fake_overlay c2 sun50i-h616-i2c1-pi
run_case c2 > /dev/null
check "overlays line written" "$(grep '^overlays=' "$SANDBOX/c2/armbianEnv.txt")" "overlays=i2c1-pi"

echo "Armbian: re-running does not duplicate the overlay"
mkdir -p "$SANDBOX/c3"
printf 'overlay_prefix=sun50i-h616\noverlays=i2c1-pi spi-spidev\n' > "$SANDBOX/c3/armbianEnv.txt"
before="$(cat "$SANDBOX/c3/armbianEnv.txt")"
run_case c3 > /dev/null
check "file unchanged" "$(cat "$SANDBOX/c3/armbianEnv.txt")" "$before"

echo "Armbian: warns rather than guessing a missing SoC prefix"
mkdir -p "$SANDBOX/c4"
printf 'verbosity=1\n' > "$SANDBOX/c4/armbianEnv.txt"
out="$(run_case c4)"
check "file unchanged" "$(cat "$SANDBOX/c4/armbianEnv.txt")" "verbosity=1"
check "warning printed" "$(echo "$out" | grep -c 'no overlay_prefix')" "1"

# gpu_mem below ~128 is what stopped the camera ISP from starting on the
# Zero 2 W, and a second gpu_mem line would leave the old value winning.
echo "Raspberry Pi: replaces gpu_mem instead of stacking a second line"
mkdir -p "$SANDBOX/c5"
printf 'dtparam=audio=on\ngpu_mem=16\n' > "$SANDBOX/c5/config.txt"
run_case c5 > /dev/null
check "exactly one gpu_mem" "$(grep -c '^gpu_mem=' "$SANDBOX/c5/config.txt")" "1"
check "value raised" "$(grep '^gpu_mem=' "$SANDBOX/c5/config.txt")" "gpu_mem=128"
check "unrelated lines kept" "$(grep -c '^dtparam=audio=on$' "$SANDBOX/c5/config.txt")" "1"

# An empty config.txt on a non-Pi board is ignored by the bootloader, so
# creating one would look like success and change nothing.
# The Orange Pi Ubuntu image uses orangepiEnv.txt and ships the same bus under
# a differently-spelled overlay. Hardcoding Armbian's name writes one that
# resolves to no file, and u-boot ignores that silently.
echo "Vendor image: edits orangepiEnv.txt with the name that is installed"
mkdir -p "$SANDBOX/c7"
printf 'verbosity=1\noverlay_prefix=sun50i-h616\n' > "$SANDBOX/c7/orangepiEnv.txt"
fake_overlay c7 sun50i-h616-pi-i2c1
out="$(run_case c7)"
check "vendor spelling used" "$(grep '^overlays=' "$SANDBOX/c7/orangepiEnv.txt")" "overlays=pi-i2c1"
check "named the file it found" "$(echo "$out" | grep -c 'sun50i-h616-pi-i2c1.dtbo')" "1"

echo "Vendor image: an already-enabled overlay is left alone"
mkdir -p "$SANDBOX/c8"
printf 'overlay_prefix=sun50i-h616\noverlays=pi-i2c1\n' > "$SANDBOX/c8/orangepiEnv.txt"
fake_overlay c8 sun50i-h616-pi-i2c1
before="$(cat "$SANDBOX/c8/orangepiEnv.txt")"
run_case c8 > /dev/null
check "file unchanged" "$(cat "$SANDBOX/c8/orangepiEnv.txt")" "$before"

echo "No overlay installed: warns instead of writing a name that resolves to nothing"
mkdir -p "$SANDBOX/c9/overlay"
printf 'overlay_prefix=sun50i-h616\n' > "$SANDBOX/c9/orangepiEnv.txt"
out="$(run_case c9)"
check "no overlays line written" "$(grep -c '^overlays=' "$SANDBOX/c9/orangepiEnv.txt" || true)" "0"
check "warning printed" "$(echo "$out" | grep -c 'no I2C overlay found')" "1"

echo "Armbian wins when both env files somehow exist"
mkdir -p "$SANDBOX/c10"
printf 'overlay_prefix=sun50i-h616\n' > "$SANDBOX/c10/armbianEnv.txt"
printf 'overlay_prefix=sun50i-h616\n' > "$SANDBOX/c10/orangepiEnv.txt"
fake_overlay c10 sun50i-h616-i2c1-pi
run_case c10 > /dev/null
check "armbian file edited" "$(grep '^overlays=' "$SANDBOX/c10/armbianEnv.txt")" "overlays=i2c1-pi"
check "vendor file untouched" "$(grep -c '^overlays=' "$SANDBOX/c10/orangepiEnv.txt" || true)" "0"

echo "Unknown board: writes no boot file at all"
mkdir -p "$SANDBOX/c6"
out="$(run_case c6)"
# Name the boot files explicitly rather than counting the directory: the
# gpio udev rule legitimately lands here too under test.
check "no armbianEnv.txt" "$([ -e "$SANDBOX/c6/armbianEnv.txt" ] && echo yes || echo no)" "no"
check "no orangepiEnv.txt" "$([ -e "$SANDBOX/c6/orangepiEnv.txt" ] && echo yes || echo no)" "no"
check "no config.txt" "$([ -e "$SANDBOX/c6/config.txt" ] && echo yes || echo no)" "no"
check "warning printed" "$(echo "$out" | grep -c 'none of')" "1"

# A root-only GPIO character device makes the one-wire sensor alone fail while
# every I2C sensor works, which reads as broken hardware rather than as
# permissions.
echo "GPIO access: writes a udev rule granting the gpio group access"
mkdir -p "$SANDBOX/c11"
printf 'overlay_prefix=sun50i-h616\n' > "$SANDBOX/c11/orangepiEnv.txt"
fake_overlay c11 sun50i-h616-pi-i2c1
mkdir -p "$SANDBOX/c11/sysfs-gpio"
run_case c11 > /dev/null
check "rule file written" "$([ -f "$SANDBOX/c11/60-plantpi-gpio.rules" ] && echo yes)" "yes"
check "covers the chardev" "$(grep -c 'KERNEL=="gpiochip\*"' "$SANDBOX/c11/60-plantpi-gpio.rules")" "1"
# Match the rule line itself: the explanatory comment above it also names
# the path, and grep -c counts lines rather than occurrences.
check "covers sysfs too" "$(grep -c '^SUBSYSTEM.*PROGRAM=.*/sys/class/gpio' "$SANDBOX/c11/60-plantpi-gpio.rules")" "1"
# The rule only fires for nodes added after it exists, so the live ones have
# to be fixed directly or the pin resolves to an unopenable sysfs pin.
check "fixes live sysfs nodes" "$(grep -c 'Granted the gpio group access' <<< "$(run_case c11)")" "1"

# chown -R does not follow symlinks, and /sys/class/gpio/gpioN is always one,
# so resolving it is the difference between fixing the attributes that matter
# and only fixing the directory that links to them.
echo "GPIO access: resolves exported-pin symlinks to the real attributes"
mkdir -p "$SANDBOX/c13/sysfs-gpio" "$SANDBOX/c13/devices/gpio269"
printf 'overlay_prefix=sun50i-h616\n' > "$SANDBOX/c13/orangepiEnv.txt"
fake_overlay c13 sun50i-h616-pi-i2c1
touch "$SANDBOX/c13/devices/gpio269/value"
ln -sf "$SANDBOX/c13/devices/gpio269" "$SANDBOX/c13/sysfs-gpio/gpio269"
: > "$SANDBOX/chown.log"
out="$(run_case c13)"
check "named the exported pin" "$(echo "$out" | grep -c 'Fixed already-exported gpio269')" "1"
check "chowned the real dir" "$(grep -c "$SANDBOX/c13/devices/gpio269" "$SANDBOX/chown.log")" "1"

echo "GPIO rule: targets the device path, not just the class directory"
check "rule uses devpath" "$(grep -c '/sys%p' "$SANDBOX/c11/60-plantpi-gpio.rules")" "1"

echo "GPIO access: an existing rule is not overwritten"
mkdir -p "$SANDBOX/c12"
printf 'overlay_prefix=sun50i-h616\n' > "$SANDBOX/c12/orangepiEnv.txt"
fake_overlay c12 sun50i-h616-pi-i2c1
printf '# hand-written, do not clobber\n' > "$SANDBOX/c12/60-plantpi-gpio.rules"
out="$(run_case c12)"
check "left alone" "$(cat "$SANDBOX/c12/60-plantpi-gpio.rules")" "# hand-written, do not clobber"
check "said so" "$(echo "$out" | grep -c 'already present')" "1"

echo
if [ "$failures" -eq 0 ]; then
    echo "All setup-system.sh cases pass."
else
    echo "$failures check(s) failed."
    exit 1
fi
