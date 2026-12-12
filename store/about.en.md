# Gizlet MQTT

Monitor your Gizlet handheld's apps, profile, battery and device status over MQTT, and request sleep remotely. Home Assistant auto discovery is enabled by default and can be turned off in the settings.

## Features

- **Home Assistant auto discovery:** connect to the same MQTT broker to discover app activity, profile, battery and diagnostic entities, plus a Sleep button.
- **Apps and profiles:** report the foreground app, whether an app is active and the current profile. Unnamed profiles display as Default; app names follow the synchronized Gizlet language.
- **Battery and power:** report charge percentage, charging, discharging, full or externally powered without charging, and external power availability.
- **Boot time and diagnostics:** report the boot timestamp, CPU temperature, data partition free space, operating system, kernel, Launcher and MQTT service versions. Home Assistant can calculate elapsed time from the boot timestamp. Unsupported measurements are unavailable.
- **Remote sleep:** request sleep with MQTT or the Home Assistant button. Media playback may turn the screen off instead of suspending. A suspended handheld goes offline and reconnects after waking and network recovery.
- **Connection and settings:** MQTT username, password and TLS support. The basic page groups host, port, TLS and essential options. Ports use a numeric keyboard and range validation. Fields save automatically, with separate save and connection feedback; failed saves preserve the input. Password replacement and confirmed removal are explicit actions. Test connection reconnects using the saved configuration.
- **Advanced settings:** configure the device ID, state and discovery topic prefixes, CA certificate path and full broker URL, and view the state topic.
- **Background operation:** keep reporting while games use the screen. Manage running and start-at-boot switches in the Launcher. Home Assistant marks offline or expired observations unavailable.

## Getting started

Open Services → Gizlet MQTT → Open settings. Enter the MQTT host first, review the port and TLS, and enter credentials if required. Connect Home Assistant's MQTT integration to the same broker to discover the device.

Opening settings synchronizes the current Gizlet language; reopen it after changing the Launcher language. Each profile keeps its own configuration.

## Observation and control boundaries

Activity is estimated from running Gizlet app processes. It identifies installed applications, including emulators, rather than individual ROMs. Home Assistant history statistics can measure usage time for each profile.

Sleep submits a request to the handheld's power service; that service determines whether the device suspends. MQTT cannot wake a suspended handheld.
