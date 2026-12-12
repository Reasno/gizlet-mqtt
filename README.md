# Gizlet MQTT

A Gizlet OS background service that reports the current app or game, active profile, battery and device diagnostics over MQTT, and accepts remote sleep requests. Home Assistant discovery is optional and enabled by default.

Package ID: `io.gizlet.ha-mqtt`. Target: ARM64 Gizlet OS, tier `lite`. Configure it from the Launcher using its controller-friendly settings page.

## Install and configure

Copy the `.gzl` package to the handheld and install it as root. Substitute the downloaded filename:

```sh
gizlet install ./ha-mqtt.gzl
```

Open **Services → Gizlet MQTT → Open settings**. Enter the MQTT hostname or IP first, then review the port and TLS setting. Default ports are 1883 for plain MQTT and 8883 for TLS. Enter the username and password if required, set a device name and choose Home Assistant auto discovery. Fields save automatically; the page shows saving and saved states independently from MQTT connection status. Invalid input stays in the editor with an error.

The password row shows whether a password is configured. Choose **Replace password** to enter a new one, or **Clear password** and confirm to remove it. Cancel keeps the saved password. The page never displays the saved password.

**Advanced settings** contains the device ID, topic prefixes, CA certificate path, full broker URL and state topic. **Test connection** restarts the service with the saved configuration and waits for a fresh connection result. Choose **Start service** if it is stopped. Use **Running** and **Start at boot** on the Launcher’s service page to manage the background service.

The service captures the current Gizlet profile's language when you open its settings. Open that page once per profile and again after changing the Launcher language. The background service uses the package's default name until it has received a language.

Installation starts the service and enables it at boot for the current profile. The service waits for a broker URL before connecting.

Configuration is stored in `$GIZLET_STATE_DIR/config.json` (mode 0600). On Gizlet OS this is `/run/gizlet/profile/services/io.gizlet.ha-mqtt/config.json`, in the active profile's persistent state. Configure and enable the service in every profile you want to observe, using the same device ID, broker, discovery prefix and topic prefix.

For file-based setup, copy `config.example.json` to the service's state directory as `config.json`, replace the example values and make the file readable only by the service user. Use `tcp://HOST:1883` for plain MQTT or `ssl://HOST:8883` for TLS with certificate verification. Set `ca_file` for a private broker CA. Enter credentials in the `username` and `password` fields. Optional `profile_names` maps profile IDs to labels.

The default device ID derives from the board serial, machine ID or hostname. Set an explicit unique ID for each handheld, and keep it consistent across profiles, especially for cloned cards. Changing the device ID or topic prefixes creates new HA discovery identities; remove the old entities manually.

## MQTT and Home Assistant

**HA auto discovery** (`ha_auto_discovery` in `config.json`) defaults to `true`. With the HA MQTT integration connected to the same broker, it creates 当前App, Playing, Profile and a Sleep button. The setting also shows the discovery prefix field. Turning it off retracts discovery messages registered for the configured broker, prefix and device ID. The state, availability and sleep command topics still work with any MQTT client.

It also creates Battery, Battery state and External power entities. Diagnostic sensors report boot time, CPU temperature, data partition free space, operating system, kernel, Launcher and MQTT service versions. Each entity becomes unavailable independently when its measurement cannot be read.

With the default prefixes:

| Topic | Content |
| --- | --- |
| `gizlet/<device_id>/state` | JSON observation, retained, QoS 1, refreshed about every 2 seconds |
| `gizlet/<device_id>/availability` | `online` or `offline`, retained; offline is also the MQTT last will |
| `homeassistant/binary_sensor/<device_id>/playing/config` | Playing entity discovery |
| `homeassistant/sensor/<device_id>/profile/config` | Profile entity discovery |
| `homeassistant/sensor/<device_id>/foreground_app/config` | 当前App entity discovery |
| `homeassistant/button/<device_id>/sleep/config` | Sleep button discovery |
| `gizlet/<device_id>/command/sleep` | One-shot `SLEEP` command, QoS 1, not retained |

Example state:

```json
{
  "profile_id": "0123456789abcdef",
  "profile_name": "Example profile",
  "profile_available": true,
  "playing": true,
  "app_id": "io.gizlet.retroarch",
  "app_name": "RetroArch",
  "observation_available": true,
  "detection": "scope_estimate",
  "observed_at": "2000-01-01T00:00:00Z"
}
```

With auto discovery enabled, the service publishes discovery on every broker connection and on HA's `online` birth message at `<discovery_prefix>/status`. Service exit publishes offline. HA expires observations after 30 seconds; a timestamp check rejects stale retained observations replayed at HA startup. Keep the handheld and HA clocks synchronized.

Playing is `on` while a regular app or game is detected in the foreground, and `off` at the idle Launcher. The 当前App sensor shows `app_name`, or `Idle` at the Launcher. The service uses the manifest's name for the synchronized Gizlet language, then its default name, then the package ID. The `app_id` attribute identifies the package independently of the displayed name.

Profile shows the OS profile name, or `Default` for an unnamed profile. The stable ID remains in `profile_id`. A `profile_names` entry overrides the displayed name; unreadable profile metadata falls back to the ID.

The same state message contains these device fields. Missing readings are JSON `null`, never zero or false:

| Field | Meaning |
| --- | --- |
| `battery.percent` | Battery charge, 0–100% |
| `battery.state` | `charging`, `discharging`, `full` or `plugged` (external power without active charging) |
| `battery.external_power` | Whether the handheld is externally powered |
| `diagnostics.boot_time` | Kernel boot time as an RFC 3339 UTC timestamp |
| `diagnostics.cpu_temperature_c` | Highest readable CPU/SoC thermal zone temperature in °C |
| `diagnostics.data_free_bytes`, `diagnostics.data_total_bytes` | Available and total data partition bytes |
| `diagnostics.os_name` | Operating system display name from `os-release` |
| `diagnostics.kernel_version` | Running kernel version |
| `diagnostics.launcher_version` | Running Launcher version from its published release marker, when present |
| `diagnostics.service_version` | Running MQTT service version |

Battery readings exclude peripheral batteries. Charging detection accounts for RK817's `Not charging` status while current flows into the battery. Device readings refresh with the state message, about every 2 seconds, and remain independent of foreground app detection. Drivers without the relevant interfaces leave the corresponding sensors unavailable. Device diagnostics are read-only.

Boot time comes from the kernel's `btime` entry in `/proc/stat`. Home Assistant receives a timestamp sensor and can calculate elapsed time from it.

The Playing entity carries the profile ID as an attribute. `home-assistant.example.yaml` creates a per-child binary sensor and a `history_stats` sensor for today's combined app and game time. Replace its example entity/profile IDs with the actual ones from HA and `gizlet profile list`. Enable HA Recorder for these entities. HA cannot reconstruct activity while HA or MQTT was offline.

## Observation boundary

The service reads `/run/gizlet/profile.id`, the mounted profile metadata, installed app manifests and processes in `gizlet-app-<id>.scope`. Apps and games use the same observer; service settings programs and Store services are outside its scope.

It excludes an app recorded in the system UI's background marker and selects the remaining package with the latest scope start time to estimate the innermost foreground app. An inaccessible scope, unknown live package or ambiguous start time makes the activity entities unavailable. A missing profile ID makes the profile and Playing entities unavailable.

Scope presence measures a running app or game, including menus and pauses. Display-off behavior, processes remaining after leaving the screen, and unusual nested launches can differ from actual use. RetroArch and PPSSPP are identified as installed apps; individual ROM titles are not reported.

The service reports no time counters. It does not change profiles or app permissions.

## Sleep button

Publish `SLEEP` to `<topic_prefix>/<device_id>/command/sleep`, with QoS 1 and retain disabled. The discovered **Sleep** button does this in Home Assistant. The service submits the request to the Gizlet power daemon without additional privileges. The button uses the MQTT online status and a fresh observation timestamp.

Retained command replays, unknown payloads and duplicate QoS 1 messages are ignored. Rapid requests are limited to one every five seconds. Commands are not stored for a future connection. Allow only trusted MQTT publishers to write to the command topic.

The OS power protocol has no acknowledgement of actual sleep. It may wait for buttons to be released; a media `playing` lease makes it turn the screen off instead. System updates, wakeup events or hardware limitations can prevent suspend. The service logs `Sleep requested` after submitting the socket request, or an error if it cannot submit it.

Actual suspend pauses the service and networking. MQTT eventually times out and HA marks the device unavailable; after waking and network recovery, the service reconnects and republishes discovery and current state. The MQTT button cannot wake a suspended device. Turning off the screen without suspend leaves MQTT running.

## Development

Requirements: Go 1.24+, Rust/Cargo with rustfmt and the `aarch64-unknown-linux-gnu` target, Python 3.11+, Zig 0.13.0, libclang and `unsquashfs`. Native settings tests also need CMake and desktop graphics development libraries. Install Mosquitto to run the real-broker integration test. Set `ZIG` to an absolute binary path if it is not on PATH.

```sh
./scripts/dev.sh test
./scripts/dev.sh package
go run ./cmd/ha-mqtt --config /path/to/config.json --sample
```

Build intermediates default to the OS temporary directory; `GIZLET_BUILD_CACHE` and `CARGO_TARGET_DIR` can override it. Packaging links against a SHA-256-verified Gizlet Runtime library and collects dependency licenses. Each build verifies the manifest, icon, checksums, ARM64 executables and license files. To check an existing archive, run `python3 scripts/pack.py verify FILE.gzl`. The GitHub workflow validates pull requests, publishes development releases from `main`, and publishes stable releases from matching version tags.

For a local settings preview, build the host helper, set `GIZLET_SERVICE_DIR` to a folder containing it at `bin/ha-mqtt`, set `GIZLET_STATE_DIR` to a test state folder and run `cargo run --manifest-path settings/Cargo.toml`. The UI uses the device's language, input mapping and A/B setting. `RAYUI_SCRIPT` supports automated navigation and screenshots.

Settings UI scaffolding is adapted from `gizlet/tailscale` under BSD-3-Clause, retained in `licenses/tailscale-BSD-3-Clause.txt`. This project is MIT-licensed. Packaged dependencies retain their own notices.
