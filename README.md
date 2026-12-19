# plantpi (Go demo)

A single Go binary for a Raspberry Pi Zero W / Zero 2 W that:

- reads an **AM2302/DHT22** (temperature + humidity) on **physical pin 7 /
  BCM GPIO4**, with a DHT11 or an I²C SHT4x selectable instead (`-air`),
- reads a **VEML7700** lux sensor, an **AS7343** 14-channel spectral sensor, and up
  to **4 named capacitive soil moisture probes** (AIN0–AIN3 on one ADS1115) over I²C,
- controls a **smart plug** (WeMo by SSDP discovery or host/IP, or a Tasmota
  plug by host) through a small driver interface,
- derives **VPD** (vapour pressure deficit) from the air readings and shows it
  against the range plants actually want, because relative humidity means
  nothing without the temperature beside it,
- captures stills from a **Raspberry Pi camera module** (Camera Module 3 / IMX708
  and anything else `rpicam-still` supports) or a **USB webcam** via ffmpeg, for
  a live view and a timelapse, skipping frames while the grow light is off,
- assembles those frames into an **MP4 or a GIF** on demand,
- serves a dashboard with manual overrides, a settings page holding the daily
  light window, every sampling interval and the log tail, and composite history
  charts you can annotate with **events** — repotted, fed, moved — so a step
  change still makes sense months later,
- exposes `GET /status` (current state as JSON), `GET /logs.txt` (plain-text log
  tail) and `GET /healthz`.

Live readings and manual overrides are in memory; settings and history persist in
SQLite; timelapse frames are JPEG files on disk. The repo does not include a service file; on the Pi it runs as a user
systemd service.

![The plantpi dashboard: climate with a VPD comfort gauge, light level, a
spectrum breakdown and four soil probes](docs/dashboard.png)

*Reproduce it without any hardware:
`go run . -demo -demo-faults=false -db ""`*

## Wiring

| Device | Pi Zero W pin | Notes |
| --- | --- | --- |
| AM2302 VCC | 1 (3V3) | Do **not** use 5 V on the GPIO. |
| AM2302 GND | 6 (GND) | |
| AM2302 DATA | 7 (GPIO4) | Needs a 4.7 kΩ pull-up to 3V3 unless your breakout has one. |
| VEML7700 / AS7343 SDA | 3 (GPIO2) | STEMMA QT / Qwiic cable. |
| VEML7700 / AS7343 SCL | 5 (GPIO3) | STEMMA QT / Qwiic cable. |
| VEML7700 / AS7343 / ADS1115 VCC | 1 (3V3) | |
| VEML7700 / AS7343 / ADS1115 GND | 6 or 9 (GND) | |
| ADS1115 AIN0–AIN3 | soil sensor analog outputs | The Pi has **no analog input**, so an ADC is required. Up to 4 probes. |
| Soil sensor VCC | 1 (3V3) | Its onboard regulator accepts 3.3–5.5 V; output is 0–3 V. |
| Soil sensor GND | 6 or 9 (GND) | |
| Camera module | CSI/MIPI ribbon connector | Not a GPIO device. The Zero's connector takes the **narrow 22-pin** cable, so a Camera Module 3 needs the Zero-style ribbon (or the adapter in the box). |

The I²C devices can share the bus (STEMMA QT cables where available). Their
addresses: VEML7700 = `0x10`, AS7343 = `0x39`, ADS1115 = `0x48` by default
(change with `-adc-addr` if its address pin is wired differently).

The header bus is SDA on physical pin 3 (GPIO2) and SCL on pin 5 (GPIO3).
GPIO3 is also the wake-from-halt pin, but it is **not** a boot-halt input:
the Zero 2 W has no GPIO boot-mode straps, and a device holding SCL low can
break I²C without stopping the board from booting. If the Pi intermittently
fails to boot even with the sensors disconnected, check the 5 V supply and
cable, the SD card (a failing card is the usual cause of failures before
Linux starts), and the camera ribbon.

Each probe is calibrated separately with measured dry/wet voltages:
`pct = (voltage - dry) / (wet - dry) * 100`, clamped to 0–100 %. The formula also
works if your probe reads *lower* when wet — just put the smaller voltage in `wet`.
Raw ADC counts and voltage are reported in `/status` alongside the percentage.

Each sensor (including the plug) has an explicit status: **ok**, **warning** (last
read failed but a previous good reading exists), **connecting** (started
recently and not read successfully yet), or **disconnected** (never read
successfully). **connecting** is not a fault and raises no warning: a restart
would otherwise report every device as disconnected before the first sampling
cycle finished. Sensors settle on a two-minute window from startup; the plug
settles on its first couple of discovery attempts, since discovery gives it a
clear per-attempt signal. The overall `status` is `ok` when everything reads,
`connecting` while nothing has failed yet, `warning` when something still
reads, and `disconnected` only when nothing does. Warnings and disconnects appear as colored badges and in a banner at
the top of the dashboard.

### Air temperature and humidity

Three parts are supported, selected with `-air`:

| `-air` | Part | Bus | Notes |
|---|---|---|---|
| `am2302` (default) | AM2302 / DHT22 | one-wire GPIO | aliases: `dht22` |
| `dht11` | DHT11 | one-wire GPIO | whole units only, ±2 °C |
| `sht4x` | Sensirion SHT40/41/45 | I²C `0x44` | aliases: `sht40`, `sht41`, `sht45` |

A sensor is named here for **the frame it puts on the wire**, not for what is
printed on its case, and that distinction is load-bearing. The AM2302 sends
humidity and temperature as 16-bit counts of tenths, so 30.2% arrives as
`0x012E`. A DHT11 sends whole units in the integer bytes. Decode one as the
other and you do not get an error: you get plausible-looking numbers that are
wrong, which is the worst way for a sensor to fail. The checksum passes either
way -- it is computed over the same bytes -- so the only backstop is the range
check, and a mis-decode has to land outside 0-100% or -40..80 °C to be caught.

`-air dht12` is **rejected on purpose**. A DHT12 puts an integer byte and a
decimal byte on the wire, which is neither format above, and this project has
no decoder for it that has been checked against real hardware. Refusing at
startup is better than reporting numbers nobody has reason to trust. (If you
have a DHT12 and want it supported, its I²C mode at `0x5C` is the easier and
more reliable half to implement -- but note that it needs SCL wired to the bus
clock rather than tied to ground, which is what selects one-wire mode.)

`-dht` still works as an alias for `-air`, so existing unit files keep running.
It is deprecated because the air sensor may now be an I²C part that is not a
DHT at all.

#### Which to fit

On a Raspberry Pi, the AM2302 is fine and it is what this project was built
around.

**On any other board, prefer the SHT4x.** Bit-banging the one-wire protocol
means telling 26 µs and 70 µs pulses apart from userspace, which works on a Pi
because periph memory-maps the GPIO registers. periph only does that for a
handful of SoCs -- `bcm283x`, `allwinner` A20/A64/R8, `am335x` -- and on
anything else it falls back to a syscall per sample through the GPIO character
device, which is roughly 1-3 µs per read before any scheduler jitter. That is
not hopeless, but it is not something to rely on. The SHT4x has no timing
requirement at all, is more accurate than any DHT, and CRC-checks every
reading, so a marginal bus fails loudly instead of returning a plausible wrong
number.

Adding another part means implementing `sensors.AirSensor` (three methods) and
adding a line to `airKinds`. Nothing outside `internal/sensors` knows which
sensor is fitted.

#### Orange Pi Zero 2W header

The 40-pin header is physically Raspberry Pi compatible for power, ground and
I²C, so the same wiring positions work; only the line names change.

| Signal | Physical pin | H618 line | Linux number |
|---|---|---|---|
| 3V3 | 1 | — | — |
| I²C SDA | 3 | PI8 | 264 |
| I²C SCL | 5 | PI7 | 263 |
| GND | 6 | — | — |
| One-wire data | 7 | PI13 | 269 |

Allwinner numbers GPIO lines as `bank × 32 + offset` with PA as bank 0, so PI
(bank 8) pin 13 is `8 × 32 + 13 = 269`. That arithmetic agrees with the
[Orange Pi wiki](http://www.orangepi.org/orangepiwiki/index.php/Orange_Pi_Zero_2W)
numbers for pins 3 and 5, which is the cross-check worth doing before
trusting any pinout diagram.

#### A note on `-pin`

`GPIO4` is a Broadcom name, and only means anything on a Pi. Elsewhere periph
registers pins as `GPIO<n>`, where n is the kernel's global line number. On an
Orange Pi Zero 2W, header pin 7 is PI13, and Allwinner numbers lines as
`bank × 32 + offset` with PA as bank 0, so that is `8 × 32 + 13 = 269`:

```sh
./plantpi -pin gpiochip0:269 ...
```

Do not go looking for a name like `PI13`; periph does not register one. Many
device trees, this board's included, supply no `gpio-line-names` at all, so
every line comes back `unnamed` from `gpioinfo` and only the number is usable.

**On an Orange Pi, use the `chip:line` form instead**, which addresses the
line through the kernel's GPIO character device:

```sh
./plantpi -pin gpiochip0:269 ...
```

`GPIO269` also resolves, but to the wrong thing. periph registers a pin under
that name from *both* the character device and the deprecated sysfs
interface, and the registry keeps whichever registered last -- sysfs. They
need different permissions, and only one of them is obtainable here:

| | character device | sysfs |
|---|---|---|
| needs | access to `/dev/gpiochipN` | every exported pin's attributes chowned |
| granted by | a udev rule, once, surviving reboots | a udev event on export |
| works on the H618? | yes | **no** -- that event never fires |

So on this board the sysfs pin's `value` file stays root-owned no matter how
the udev rule is written, and the usable pin sits hidden behind it in the
registry. `gpiochip0:269` skips the registry and takes the character device
directly. The character device cannot just be preferred automatically: with
no line names there is nothing to look a pin up *by*, and periph offers no
way to map a registry name onto a chip and offset. Naming the chip is what
makes it unambiguous.

`cmd/pinprobe` answers this directly rather than by inference -- it prints
which periph drivers loaded, which failed and why, and every pin name actually
registered:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/pinprobe ./cmd/pinprobe
scp /tmp/pinprobe orangepi@zero.local:/tmp/ && ssh orangepi@zero.local /tmp/pinprobe
```

It is worth running on any new board before guessing at `-pin`. Note that
periph registers a pin for both the GPIO character device and the deprecated
sysfs interface under the *same* name, and the sysfs one shadows the other --
so if `/sys/class/gpio` is not readable you get `sysfs gpio is not
initialized` for a pin that would otherwise work. `deploy/setup-system.sh`
grants the `gpio` group access to both.

### Camera module

The camera is not on the I²C bus; it connects to the Pi's CSI ribbon connector.
With `camera_auto_detect=1` in `/boot/firmware/config.txt` (the default on a
current Raspberry Pi OS) the firmware loads the right overlay by itself. Check
what the firmware sees:

```sh
rpicam-hello --list-cameras
```

A healthy Camera Module 3 shows up as `imx708`. `No cameras available!` means the
ribbon is not seated, is in backwards, or the overlay did not load. plantpi
reports exactly that message in the UI and keeps running; nothing else is
affected. Until the module is fitted, run with `-camera=false` so the missing
camera is not reported as a fault.

The camera also needs GPU memory. `gpu_mem=16` is a reasonable setting for a
headless board and a tempting one on a 512MB Zero 2 W, but the VideoCore
firmware cannot start its VCHI services that low, so `bcm2835-isp` registers no
device nodes and libcamera has no ISP to attach the sensor to. Set
`gpu_mem=128` in `/boot/firmware/config.txt` and reboot. The symptom is easy to
misread: `rpicam-still` reports either `No cameras available!` or the
bewildering `rpicam-apps currently only supports the Raspberry Pi platforms`,
neither of which points at memory. Confirm it from the boot log rather than
from the error:

```sh
vcgencmd get_mem gpu                     # want 128M, not 16M
dmesg | grep -E 'vc_sm|mmal|isp'         # want "installed successfully"
ls /dev/video*                           # want video10-16, not just video0/1
```

A working stack registers `/dev/video13`-`/dev/video16` for the ISP. If all you
have is `video0` and `video1`, the sensor is found but the ISP is not, and the
GPU split is the first thing to check. Note that the kernel module bound to the
CSI port is `bcm2835_unicam_legacy` on a current Raspberry Pi OS, and that is
correct — "legacy" names the older source location, not a deprecated mode.
Blacklisting it leaves the port with no driver at all.

Captures shell out to `rpicam-still` (the older `libcamera-still` is used if that
is what is installed). There is no cgo camera binding here on purpose: the binary
is cross-compiled with `CGO_ENABLED=0`, and the command-line tools come with
Raspberry Pi OS.

### USB webcam, on a board that is not a Pi

The Camera Module 3 is effectively Raspberry Pi hardware. Its sensor driver is
in mainline, but the capture path needs Broadcom's ISP pipeline (`rpi/vc4`),
and without that libcamera finds no usable camera -- which `rpicam-apps`
reports, confusingly, as "currently only supports the Raspberry Pi platforms".
No adapter fixes this, and a CSI connector on a non-Pi board does not either.

So on anything other than a Pi, use a USB (UVC) webcam:

```sh
plantpi -camera-backend usb -camera-device /dev/video0
```

`-camera-backend auto`, the default, prefers the Pi stack and falls back to the
webcam when `rpicam-still` is not installed, so the same binary serves both
boards without being told which it is on.

Captures go through `ffmpeg` (`apt install ffmpeg`), reading MJPEG straight off
the camera: UVC devices compress on-camera, and the uncompressed alternative
saturates USB 2.0 well before 1080p. A webcam with no MJPEG mode needs
`InputFormat: "auto"` in `camera.Options`, which lets ffmpeg negotiate.

Two differences from the Pi camera are worth knowing. `-camera-focus` does
nothing here, because a UVC camera runs autofocus in its own firmware --
`-camera-warmup` is what gives that firmware time to settle, and it matters
more than on a Pi, since the first frame off a webcam is reliably dark and out
of focus. And a webcam usually claims more than one node: `/dev/video0` and
`/dev/video1` are often the same camera, one for video and one for metadata, so
if captures fail on the first try the other one.

Check what the kernel found with `ls /dev/video*` and
`cat /sys/class/video4linux/video0/name`. plantpi reads that same name and
shows it on the dashboard, so a working webcam appears as something like
"HD Pro Webcam C920 (/dev/video0)" rather than as the name of the tool.

Enable I²C before running. On Raspberry Pi OS:

```sh
sudo raspi-config nonint do_i2c 0
sudo reboot
```

On an Orange Pi there is no `config.txt` and no `raspi-config`. The device
tree is configured in a u-boot environment file instead, which needs the SoC
prefix and the overlay named separately:

```text
overlay_prefix=sun50i-h616
overlays=pi-i2c1
```

Two things differ by image, and both are easy to get wrong:

| | Armbian | Orange Pi's own Ubuntu/Debian image |
|---|---|---|
| env file | `/boot/armbianEnv.txt` | `/boot/orangepiEnv.txt` |
| overlay name | `i2c1-pi` | `pi-i2c1` |

Same SoC, same bus, same header pins -- the two images just spell the overlay
differently, and u-boot ignores a name that resolves to no file **without
saying anything**. Check which one your image actually ships:

```sh
ls /boot/dtb/allwinner/overlay/ | grep i2c
```

`deploy/setup-system.sh` does this for you: it finds the installed overlay and
writes whichever spelling is present, into whichever env file the image uses.
Check the line by hand after using `armbian-config`, which is
[known to write the SoC prefix into the overlay name](https://forum.armbian.com/topic/41365-orange-pi-zero-2w-overlay-i2c-spi-help/) --
after which the overlay silently does not load and every I²C sensor is simply
absent.

Then confirm with `i2cdetect` (from `i2c-tools`) that `10`, `39`, and `48` show
up. **Check which bus they are on rather than assuming**: the `/dev/i2c-N`
number [does not reliably follow the overlay name](https://forum.armbian.com/topic/50954-i2c-overlays-for-armbian-v2523/),
and a wrong guess looks exactly like three dead sensors.

```sh
i2cdetect -l
for b in $(ls /dev/i2c-* | sed 's|.*-||'); do echo "bus $b"; i2cdetect -y $b; done
```

Pass whichever bus shows them as `-i2c N`.

The bus number matters more than it looks. These sensors sit on bus 1, the GPIO
header's bus, and that is what `-i2c` defaults to. Attaching a camera brings up
`/dev/i2c-0` for the sensor's own mux, so anything that opens "the first
available bus" lands on an empty one and reports an I/O error from every device
at once, with the wiring untouched. A sudden, total sensor failure right after
the camera starts working is this, not a loose wire — check `ls /dev/i2c-*`
before re-seating anything.
If the Go process reports permission errors on `/dev/gpiochip0` or `/dev/i2c-1`,
add its user to the `gpio` and `i2c` groups (then log out/in), or run it with `sudo`.

## Build and deploy

The Pi Zero W is ARMv6, so cross-compile from this machine with CGO disabled:

```sh
make build
# equivalent for the Pi Zero 2 W (64-bit OS):
# CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/plantpi .
# For a 32-bit Pi Zero W: make deploy GOARCH=arm GOARM=6
```

Deploy it with:

```sh
make deploy                 # build, scp to queso@zero.local, restart the service
```

The binary, database, logs and timelapse frames all live together under
`~/plantpi` (override with `make deploy APP_DIR=/some/other/path`):

```text
~/plantpi/
├── bin/plantpi
├── data/plantpi.db
├── logs/plantpi.log*
└── frames/
```

`deploy` copies alongside the running binary and renames over it (a direct scp
fails with `ETXTBSY` while the old one is executing), then restarts the user
service. The unit is `~/.config/systemd/user/plantpi.service`; it sets
`WorkingDirectory` and passes `-db`, `-log-file` and `-camera-dir` into that
folder, so nothing is written to the home directory itself. Enable lingering
once so it starts at boot without a login:

```sh
loginctl enable-linger "$USER"
```

The one-time headless setup (header I²C, `gpu_mem=128` on a Pi, no desktop/
Bluetooth/rpcbind/cups) is in `deploy/setup-system.sh`. It detects Raspberry Pi
OS and Armbian and edits whichever of `config.txt` / `armbianEnv.txt` the board
actually uses; on an unrecognised board it says so rather than writing a file
the bootloader will ignore. Run it with `sudo` once after flashing, then
reboot; it prints the bus-scanning commands above when it finishes.

Its file-editing logic is covered by `deploy/setup-system_test.sh`, which runs
it against temporary files with the system-changing commands stubbed out, so
the Armbian and Raspberry Pi branches can both be checked without either board.
`make test` runs it alongside the Go tests. To run the binary by hand instead:

```sh
ssh queso@zero.local
~/plantpi/bin/plantpi -addr :8080
```

Run `./plantpi --help` for grouped help on every flag. A quick reference:

```text
-addr      listen address (default :8080)
-plug      plug name: a WeMo friendly name to discover, or a label
-plug-kind wemo (default) or tasmota
-plug-host plug host/IP; required for every kind except wemo
-pin       one-wire data pin name for a DHT-family sensor (default GPIO4)
-air       air sensor: am2302 (default, aka dht22), dht11, or sht4x
-dht       deprecated alias for -air
-i2c       I2C bus name/number (default 1, the Pi's GPIO header bus; find
           the right number on another board with i2cdetect -l)
-adc-addr  ADS1115 I2C address for the soil probes (default 0x48)
-soil-names  comma-separated probe names for AIN0..AIN3 (default soil1..soil4)
-soil-dry    comma voltages measured in dry soil, one per probe (default 0.0)
-soil-wet    comma voltages measured in wet soil, one per probe (default 3.0)

A capacitive probe reads **high when dry**, so `-soil-dry` is normally the
larger number. Measure both rather than copying these: they are a property of
the probe and its wiring. On this build, in air 2.693 V and submerged
1.004 V. Run plantpi, read the voltage off `/status` or the dashboard in each
state, and pass what you see. A reading outside the calibrated span is
clamped and marked `pegged`, which is how an unconnected channel shows up as
obviously wrong rather than as a healthy 100 %.
-dht-interval      air temperature/humidity interval (default 1m)
-light-interval    light level interval (default 1m)
-spectrum-interval spectrum interval (default 5m)
-soil-interval     soil moisture interval (default 5m)
-history-interval  history row interval (default 5m)
-camera            capture stills from the Pi camera module (default true)
-camera-dir        directory holding the timelapse JPEGs (default frames)
-camera-interval   time between timelapse frames, while the grow light is on (default 4h)
-camera-keep       maximum frames to keep (default 2000; 0 = unlimited)
-camera-max-age    discard frames older than this (default 8760h = 1 year; 0 = never)
-camera-width      capture width in pixels (default 1280)
-camera-height     capture height in pixels (default 720)
-camera-quality    JPEG quality 1..100 (default 85)
-camera-warmup     warm-up before the shutter, for autofocus/exposure (default 2s)
-camera-focus      autofocus mode: auto (default), manual or continuous
-camera-rotation   rotate captures by 0 (default) or 180 degrees
-camera-live-interval  shortest gap between live-view stills (default 5s)
-camera-backend    capture backend: auto (default), rpicam or usb
-camera-device     V4L2 device node for the usb backend (default /dev/video0)
-db          SQLite settings/history file (default plantpi.db; empty disables both)
-log-file    app log file (default plantpi.log; empty disables file logging)
-log-max-mb  rotate the log file at this size (default 1)
-log-keep    rotated log files to keep (default 3)
-demo        simulate all sensors and the plug (no hardware/network calls)
-demo-faults in demo mode, show an example disconnected and stale probe (default true)
```

For example, with two calibrated probes:

```sh
./plantpi -soil-names "Plant A,Plant B" -soil-dry "0.60,0.55" -soil-wet "2.80,2.90"
```

A half-hourly timelapse kept for a month, stored outside the home directory:

```sh
./plantpi -camera-interval 30m -camera-max-age 720h -camera-dir /var/lib/plantpi/frames
```

### Preview the dashboard locally

To see the UI with realistic, changing data — but no hardware and no real WeMo
calls — run:

```sh
go run . -demo -addr 127.0.0.1:8080 -db ""
```

Then open <http://127.0.0.1:8080/>. Demo mode also simulates the camera: the
Camera tab shows a drawn scene whose plant grows, so the live view and the
timelapse player can be used with no hardware. Demo mode includes two
intentionally broken probes so you can see the warning/disconnected states; pass `-demo-faults=false`
to show all probes healthy. Without `-demo`, running `go run .` here still works,
but missing GPIO/I²C/WeMo devices are reported in the UI and JSON instead of
crashing the server.

## Project layout

The root package is `main`: wiring, shared snapshot/settings types, the HTTP
layer, and the sampling loop. Self-contained pieces live under `internal/`,
which Go restricts to this module. Subfolders are ordinary Go packages — there
is still just one `go.mod`, and they are imported as `plantpi/internal/...`.

| Package | Responsibility |
| --- | --- |
| `main` (root) | flags/config, sensor loop and snapshots, timer, WeMo plug, settings, HTTP handlers |
| `internal/sensors` | hardware drivers: the `AirSensor` seam (AM2302/DHT11, SHT4x), VEML7700, AS7343, ADS1115, and the I²C register helper |
| `internal/camera` | camera capture (`rpicam-still`), the on-disk frame archive and its retention policy, and the synthetic demo camera |
| `internal/store` | SQLite persistence: raw readings, hourly rollups, settings blob, history queries |
| `internal/logging` | in-memory log tail for the Settings tab and the size-capped `plantpi.log` writer |

### Adding a smart plug

`PlugDriver` in `plug.go` is the whole seam: `Kind`, `Open`, `State`, `Set`.
Retrying, locking, the connecting/warning/disconnected status and the snapshot
the dashboard and `/status` read are shared by `PlugController`, so a new brand
is one file plus a line in `plugKinds` and `newPlugDriver`. `plug_wemo.go`
(SSDP discovery) and `plug_tasmota.go` (plain HTTP) are the two worked
examples, and `demoPlugDriver` in `demo.go` is the no-hardware one.

A plug that has never answered reports **connecting** rather than
disconnected for its first couple of attempts: discovery takes seconds and
often misses just after boot, and calling it disconnected immediately made the
dashboard look broken for the first minute of every restart.

HTML templates stay in `templates/` and are embedded into the binary with
`//go:embed`. Browser assets live in `static/` and are embedded the same way;
`static/chart.umd.min.js` is a vendored Chart.js build (MIT), so the Pi needs no
CDN or JavaScript build step. `static/app.css` is the shared shell for every
page, so the tabs keep identical metrics and do not shift as you switch between
them, and `static/camera.js` is a few dozen lines of plain browser JavaScript
that refreshes the live still and plays the stored frames back. Assets are
served with a long `max-age` and referenced through the `asset` template
function, which appends a fingerprint of the embedded files so an upgraded Pi
never hands a browser yesterday's cached JavaScript.

Two boundaries are deliberate:

- `internal/sensors` knows nothing about the dashboard. It returns plain
  readings; `sampler_real.go` translates them into a `SensorSnapshot`.
- `internal/camera` knows nothing about the dashboard either. It exposes a
  `Device` interface with one `Capture` method, so the real camera, the demo
  camera and the tests are interchangeable, and `camera_setup.go` picks one.
- `internal/store` has its own `Reading`/`Soil`/`Point` types and stores
  settings as an opaque JSON blob. `persistence.go` converts between those and
  the app's live types, so the database layer does not depend on the web or
  sensor snapshot types.

If the root keeps growing, the next natural boundary is `internal/web`, but it
currently depends on the live `Sensor`, `Timer`, and `Settings` types, so it
needs interfaces or a shared model first. There is no need to create a new Go
module per folder; one module with a few `internal` packages is the normal shape
for an application this size.

## Using the UI

Open `http://zero.local:8080/`.

- The dashboard shows current conditions and the grow light, with **Force on /
  Force off** and **Resume schedule** buttons. Force on/off pauses the daily
  schedule until you resume. The pause is indefinite and survives restarts of
  your browser, so it gets a red banner at the top of the page naming what it
  is holding and for how long; it also counts as a warning in `/status`.

> **Set the board's time zone before trusting the schedule.** The window is
> read in the machine's local time, and a fresh Armbian or Orange Pi image is
> `Etc/UTC`. On a UTC board a `05:00` start fires at midnight Eastern. Fix it
> once with `sudo timedatectl set-timezone America/New_York`, then **restart
> the service** -- Go caches the zone at first use, so a running process stays
> on the old one. `timedatectl` on its own shows the current setting.
- **Settings** (`/settings`) holds the daily light window, every sampling
  interval and the log tail. `22:00` → `06:00` correctly means overnight. Values
  are saved to SQLite and applied without a restart; the log below the form is
  where you watch the sampler pick a change up, which is why the two are one
  page rather than two tabs. The old `/config` and `/logs` addresses redirect
  here. Intervals are entered in **minutes**, minimum 1 and maximum 1440, and
  anything an hour or longer carries its own gloss -- `240 min (4 hours)` --
  because nobody reads 14400 seconds as four hours. They are still stored and
  served as seconds, so `/status` and the flags are unchanged; only the form
  speaks minutes. The flags stay durations (`-camera-interval 4h`) and are
  clamped up to the one-minute floor, except in `-demo`, which samples faster
  on purpose to keep the preview moving.
- The **Light spectrum** card groups the sensor's 12 wavelength channels into five
  human/plant bands: blue, green, red, far-red, and NIR. Each band is tagged with
  what people see and what plants use, and the raw channels (plus the broadband
  white count) stay under "Raw spectral channels and broadband total".
- **Camera** (`/camera`) has a live view and the timelapse. The live view is a
  still re-taken every few seconds rather than a video stream: on a Zero 2 W a
  continuous MJPEG stream holds the camera pipeline and a core for as long as a
  browser tab is open, which is the same CPU the sampling loop needs, so the
  page polls a single JPEG endpoint that the server throttles
  (`-camera-live-interval`). Below it, the stored frames play back with
  play/pause, a scrubber and a speed selector, and **Capture a timelapse frame
  now** adds one by hand. The camera gets the same ok/warning/disconnected
  treatment as the sensors, and appears in `/status` and in the dashboard's
  "Needs attention" list.
- **History** is organized by view — **Climate** (temperature + humidity),
  **Light** (lux + broadband), **Spectrum** (the five bands), **Moisture** (all
  probes), and **Grow light** — with ranges from 24 hours to a year. Each series
  has hover tooltips, and a server-rendered summary shows latest/min/max/avg.

### Timelapse frames on disk

Frames are JPEG files in `-camera-dir` (`frames/` next to the binary by
default), named `frame-YYYYMMDD-HHMMSS.jpg` so lexical order is chronological.
They are deliberately not SQLite rows: the readings database lives on the same
SD card, and a day of stills would dwarf it and slow every history query. A
capture is written to a temporary file and renamed into place, so a half-written
JPEG is never served and a failed capture leaves nothing behind.

Retention runs after each capture: frames older than `-camera-max-age` go first,
then the oldest frames above `-camera-keep`. At the defaults (4 h, 1 year, 2000
frames) a plant under a 16-hour light window yields about 4 frames a day, so the
archive settles near 1460 frames — a few hundred MB at 1280x720, and about four
minutes of timelapse at 6 fps. The defaults are sized for a plant rather than a
weather station: a seedling does nothing worth seeing in fifteen minutes, and a
fortnight of retention would throw away the growth you were filming.

**Frames are skipped while the grow light is off.** A still taken in the dark is
a black rectangle that costs a capture, a few hundred KB of SD card and a slot
in the archive, and it makes the finished timelapse flicker. The gate reads the
schedule's desired state, not the plug's actual one, so an unreachable plug
cannot stall the timelapse; with no schedule enabled and no manual override,
plantpi has no opinion about the light and every frame is taken. Two things are
never gated: the live view and the **Capture a timelapse frame now** button, as
both are someone asking to see the plant right now. Neither is the first frame
after a restart — it doubles as the check that the ribbon cable is seated, and
it keeps the camera from looking dead while it idles through the night.

The Camera tab shows the frame count and the size on disk.

Only the timelapse interval is editable on `/settings`; resolution, retention and
the live-view throttle stay startup flags, like log rotation.

### History and logs

SQLite holds both settings and readings in `plantpi.db` in the working directory.
One row per history interval goes into `readings`; rows older than **1 day** are
pruned. The current hour is averaged into an `hourly` table, which is kept for
**1 year**. At the default one-minute interval that is about 1,440 raw rows and
8,760 hourly rows — a few MB at most. Open it directly with `sqlite3 ~/plantpi.db`:

```sql
SELECT datetime(ts, 'unixepoch'), temp_f, humidity, lux
FROM readings ORDER BY ts DESC LIMIT 10;
SELECT datetime(ts, 'unixepoch'), temp_f, samples
FROM hourly ORDER BY ts DESC LIMIT 10;
```

`GET /history?view=climate&range=24h` renders a composite chart. Views are
`climate`, `light`, `spectrum`, `moisture`, and `grow-light`; ranges are `24h`
(default), `7d`, `30d`, `90d`, and `1y`. The chart reads raw data for the last
day and hourly averages beyond that, then buckets to a fixed grid (one minute
for 24h through one day for a year). Empty buckets stay empty, so a sensor
outage breaks the line instead of drawing through it. Old per-metric links such
as `?metric=temp` still work and map to the matching view. The chart is drawn by
a locally embedded Chart.js; the latest/min/max/avg table is rendered by the
server and works without JavaScript.

The Settings tab renders the last log lines under the form (`?lines=` picks how
many); `GET /logs.txt?lines=200` returns the same tail as plain text for scripts and
agents (up to 1000 lines buffered in memory). The app writes `plantpi.log` itself
and rotates it at 1 MiB, keeping three backups (`plantpi.log.1` … `.3`);
configure with `-log-file`, `-log-max-mb` and `-log-keep`. There is no unbounded
shell redirect. **`GET /status` is current state only** — historical text belongs
in the Settings tab's log or `/logs.txt`, and historical readings in SQLite.

### JSON for remote debugging

The **Conditions** card groups readings into Light, Climate, and Moisture. Every
configured plant gets a moisture tile; voltage/raw/calibration details are under
"Probe details".

### Background work and update cadence

This is one process with a handful of goroutines (Go's lightweight threads,
multiplexed by the Go runtime):

- The HTTP server runs on the main goroutine; `net/http` starts a goroutine per
  request. Handlers only read cached snapshots and never touch hardware.
- One `sensor.Run` goroutine samples the air sensor, VEML7700, AS7343, and ADS1115
  **sequentially** — not one thread per sensor. That keeps the shared I²C bus
  access serialized and respects the DHT's timing. It wakes at the shortest
  configured interval but only refreshes devices whose own interval is due.
  Every sample writes a new snapshot behind an `RWMutex`; readers get a copy.
- One `plug.Connect` goroutine does SSDP discovery at startup. Failed calls
  re-open the plug on demand rather than blocking startup.
- One `timer.Run` goroutine wakes every 10 s, plus an immediate check after each
  UI action. It only sends a WeMo command when the desired state changes.
- One `camera.Run` goroutine takes a timelapse frame on the camera interval and
  prunes the archive afterwards. Captures are serialized with the live view:
  the camera stack allows one user at a time.

Cadence defaults: air sensor 1 min, light level 1 min, spectrum 5 min, soil
5 min, history row 1 min, timelapse frame 4 h (skipped while the grow light is
off); scheduler every 10 s; web pages on each request. Demo
mode uses 2 s for everything. All intervals are editable on `/settings`. A DHT
retry burst can stretch one sensor cycle beyond the nominal interval. I²C
devices are initialized once at startup, so a missing device needs a restart to
be picked up later. Live readings and manual overrides reset on restart;
settings and history do not.

`GET /status` returns everything the dashboard shows, so another computer on the
LAN can debug the setup with just `curl http://zero.local:8080/status | jq .`:

```json
{
  "time": "2026-11-22T10:45:00-05:00",
  "host": "zero",
  "demo": false,
  "status": "warning",
  "warnings": ["Plant C: disconnected — ..."],
  "sensor": {
    "temperature_f": 71.8,
    "humidity_pct": 54,
    "air_ok": true, "air_status": "ok",
    "lux": 8400, "veml7700_ok": true, "veml7700_status": "ok",
    "as7343_channels": [ ... ],
    "as7343_ok": true, "as7343_status": "ok",
    "soil_sensors": [
      { "name": "Plant A", "channel": 0, "voltage": 1.28, "pct": 31.0,
        "ok": true, "status": "ok", "dry_v": 0.6, "wet_v": 2.8 }
    ],
    "spectrum": [
      { "name": "F1 405nm", "channel": 12, "wavelength_nm": 405,
        "color": "#7b2ff7", "counts": 612, "relative_pct": 36.4, "visible": true }
    ],
    "spectrum_bands": [
      { "key": "blue", "label": "Blue", "range": "405–475 nm", "color": "#2f6bff",
        "counts": 400, "relative_pct": 66.7, "share_pct": 33.9,
        "human": "visible", "role": "chlorophyll", "human_visible": true, "par": true }
    ],
    "updated_at": "...", "age_seconds": 3, "ok": true, "status": "ok"
  },
  "plug": { "name": "WeMo Switch", "on": true, "ok": true, "status": "ok" },
  "schedule": { "enabled": true, "on": "06:00", "off": "22:00", "desired_on": true }
}
```

- `spectrum` contains the same wavelength-ordered bands drawn on the dashboard;
  `channel` indexes into `as7343_channels` and `relative_pct` is the bar height.
- `spectrum_bands` groups those channels into the five human/plant bands shown
  on the dashboard; `share_pct` is the portion of total measured counts and
  `par` marks 400–700 nm photosynthesis light.
- `warnings` is the same "Needs attention" list as the UI; `status` is the worst
  of `ok`, `warning`, `disconnected`.
- `host` and `demo` make it obvious whether you're looking at the Pi or a local
  preview.
- The flat `soil_moisture_*` fields remain as an alias for probe 0.

The service binds to all interfaces and has no authentication, so keep it on a
trusted LAN.

## Notes

- The Pi Zero W has no battery-backed clock. Make sure NTP/network time is correct
  after a reboot before relying on the schedule.
- The AM2302 reads tenths of a degree/percent (DHT11 reads whole units), with a
  2 s minimum between reads. The sampler retries failed frames and caches the
  last good value. Temperature is reported in °F on the dashboard and in
  `/status` as `temperature_f`.
- WeMo discovery uses SSDP and can take a few seconds. If your plug changes
  addresses or discovery is unreliable across VLANs, use `-plug-host <ip>`.
