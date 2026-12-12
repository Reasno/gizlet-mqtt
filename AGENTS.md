# Gizlet MQTT

Gizlet MQTT is a Gizlet OS background service. The Go daemon handles device observation, MQTT and service settings. The Rust settings program provides the handheld UI.

- Run `./scripts/dev.sh test` and `./scripts/dev.sh package` before a release. `README.md` lists the toolchain and dependencies.
- Keep the package ID, MQTT topic and entity identities stable. Document changes to runtime behavior and configuration in `README.md`.
- Keep real broker credentials, private device details and local paths out of source files and packages.
- Publish only an ARM64 Gizlet OS service package. Include the settings executable, Store icon and dependency license notices.
