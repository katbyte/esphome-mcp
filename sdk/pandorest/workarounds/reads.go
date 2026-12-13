package workarounds

// reads are the commands that change nothing: not a device's files, not the dashboard's settings, not a device. Device Builder has no role that
// may only read, so they are named here and every other command counts as a change. That is the safe way round for a command a new release adds:
// a connection that only reads refuses it until someone puts it here.
//
// Left out on purpose: signing in and anything that hands out a token (auth/*, firmware/download_token, devices/import_bundle_token); a read that
// asks somewhere outside the home (desktop/check_update, remote_build/preview_pair); and config/detect_chip, which talks to a chip on a serial port
// and may reset it.
//
// devices/get_encryption_key is a read that answers a secret. It is here so the device client can be given a key with writes off; no tool shows it.
var reads = []string{
	"automations/get_actions", "automations/get_available", "automations/get_bodies", "automations/get_conditions", "automations/get_filters", "automations/get_light_effects", "automations/get_triggers", "automations/parse",
	"boards/get_board", "boards/get_boards", "boards/get_compatible_boards",
	"components/get_categories", "components/get_component_bodies", "components/get_components", "components/get_integration_docs", "components/get_pin_registry_modes",
	"config/get_info", "config/get_preferences", "config/get_secrets", "config/serial_ports", "config/version",
	"devices/decode_backtrace", "devices/get_config", "devices/get_encryption_key", "devices/get_states", "devices/list", "devices/list_archived", "devices/logs", "devices/stop_stream", "devices/subscribe_reachability", "devices/troubleshoot", "devices/validate",
	"editor/migrate_config", "editor/validate_yaml",
	"firmware/follow_job", "firmware/follow_jobs", "firmware/get_binaries", "firmware/get_job", "firmware/get_jobs",
	"labels/list",
	"onboarding/get_state",
	"ping", "subscribe_events",
	"remote_build/get_identity", "remote_build/get_offloader_settings", "remote_build/get_settings",
	"version_history/get_diff", "version_history/get_version", "version_history/list_deleted", "version_history/list_versions",
	"yaml/search",
}
