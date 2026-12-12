# Gizlet MQTT

Publish the handheld's foreground app, active profile and online status to an MQTT broker, and request sleep remotely. Home Assistant auto discovery is on by default and creates Playing, Profile and 当前App entities, plus a Sleep button. It can be turned off in the settings.

Open Services → Gizlet MQTT → Open settings to enter the broker address and credentials. This page also synchronizes the Gizlet language for localized package names. Reopen it after changing the Launcher language. The service runs in the background while games use the screen.

Activity is estimated from running Gizlet app scopes. The package reports installed app IDs, including an emulator's ID; it does not identify individual ROMs. Offline or expired observations become unavailable in Home Assistant. Use Home Assistant history statistics to measure time for each child.

Press Sleep in Home Assistant to request sleep through the device's power service. Media playback may turn the screen off instead of suspending. A suspended handheld is unavailable until it wakes and reconnects.
