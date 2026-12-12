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

mkdir -p "$SANDBOX/bin"
for cmd in systemctl raspi-config; do
    printf '#!/bin/sh\nexit 0\n' > "$SANDBOX/bin/$cmd"
    chmod +x "$SANDBOX/bin/$cmd"
done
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
    ARMBIAN_ENV="$SANDBOX/$dir/armbianEnv.txt" PI_CONFIG="$SANDBOX/$dir/config.txt" \
        bash "$SCRIPT" 2>&1
}

echo "Armbian: appends to an existing overlays line"
mkdir -p "$SANDBOX/c1"
printf 'verbosity=1\noverlay_prefix=sun50i-h616\noverlays=uart5\n' > "$SANDBOX/c1/armbianEnv.txt"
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
echo "Unknown board: writes no boot file at all"
mkdir -p "$SANDBOX/c6"
out="$(run_case c6)"
check "nothing created" "$(ls "$SANDBOX/c6" | wc -l | tr -d ' ')" "0"
check "warning printed" "$(echo "$out" | grep -c 'neither')" "1"

echo
if [ "$failures" -eq 0 ]; then
    echo "All setup-system.sh cases pass."
else
    echo "$failures check(s) failed."
    exit 1
fi
