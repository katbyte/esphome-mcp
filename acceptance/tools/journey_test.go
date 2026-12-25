//go:build acceptance

package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// extra is what the journeys add to a configuration to change it.
const extra = "\nsensor:\n  - platform: template\n    name: Dust\n"

// versions is a configuration's saved versions, newest first.
func versions(t *testing.T, configuration string) []map[string]any {
	t.Helper()

	return acctest.Rows(t, call(t, "config_history", map[string]any{"configuration": configuration})["versions"], "versions")
}

// A configuration is made, checked, changed and put back: a dry run changes nothing, a change keeps an undo file that puts it back, and each
// saved version can be read, compared and restored.
func TestAConfigurationMadeChangedAndPutBack(t *testing.T) {
	attic, yaml := aDevice(t, "attic")

	if said := refused(t, "config_create", map[string]any{"configuration": attic, "content": yaml}); !strings.Contains(said, "already exists") {
		t.Errorf("config_create over one that is there said %q", said)
	}
	if said := refused(t, "config_create", map[string]any{"configuration": "secrets.yaml", "content": "wifi_password: x\n"}); !strings.Contains(said, "out of reach") {
		t.Errorf("config_create of secrets.yaml said %q", said)
	}
	if valid := call(t, "config_validate", map[string]any{"configuration": attic}); !acctest.IsBool(valid["valid"], true) {
		t.Errorf("the configuration made does not validate: %v", valid)
	}

	if _, said := changed(t, "config_write", map[string]any{"configuration": attic, "content": yaml + extra, "dry_run": true}); !strings.Contains(said, "would have written") || content(t, attic) != yaml {
		t.Errorf("a dry run of config_write said %q, and the configuration is now %q", said, content(t, attic))
	}

	wrote, said := changed(t, "config_write", map[string]any{"configuration": attic, "content": yaml + extra})
	files := acctest.Strs(t, wrote["undo"], "undo")
	if !strings.Contains(said, "wrote the configuration "+attic) || len(files) != 1 || content(t, attic) != yaml+extra {
		t.Fatalf("config_write said %q with undo files %v, and the configuration is now %q", said, files, content(t, attic))
	}

	saved := versions(t, attic)
	if len(saved) < 2 || acctest.Str(saved[0]["sha"]) == "" || acctest.Str(saved[0]["time"]) == "" {
		t.Fatalf("config_history after a change = %v, want the first version and the change", saved)
	}
	first, latest := acctest.Str(saved[len(saved)-1]["sha"]), acctest.Str(saved[0]["sha"])

	if then := call(t, "config_version", map[string]any{"configuration": attic, "sha": first}); acctest.Str(then["content"]) != yaml {
		t.Errorf("config_version of the first version = %v", then)
	}
	if diff := acctest.Str(call(t, "config_version", map[string]any{"configuration": attic, "sha": first, "diff": true})["diff"]); !strings.Contains(diff, "+    name: Dust") {
		t.Errorf("config_version's diff from the first version = %q, want the sensor added since", diff)
	}

	// the undo file puts back what the change changed, and a dry run of that changes nothing either
	if _, would := changed(t, "undo", map[string]any{"file": files[0], "dry_run": true}); !strings.Contains(would, "would have put back "+attic) || content(t, attic) != yaml+extra {
		t.Errorf("a dry run of undo said %q, and the configuration is now %q", would, content(t, attic))
	}
	if _, undid := changed(t, "undo", map[string]any{"file": files[0]}); !strings.Contains(undid, "put back "+attic) || content(t, attic) != yaml {
		t.Errorf("undo said %q, and the configuration is now %q", undid, content(t, attic))
	}

	// and a saved version puts the change back again
	restored, said := changed(t, "config_restore", map[string]any{"configuration": attic, "sha": latest})
	if !strings.Contains(said, "restored the configuration "+attic) || acctest.Str(restored["restored_from"]) != latest || content(t, attic) != yaml+extra {
		t.Errorf("config_restore said %q from %v, and the configuration is now %q", said, restored["restored_from"], content(t, attic))
	}
}

// A device is labelled, copied, renamed, archived and deleted, and a deleted one is brought back from the versions the dashboard keeps.
func TestADeviceLabelledCopiedRenamedArchivedAndDeleted(t *testing.T) {
	cellar, _ := aDevice(t, "cellar")
	for _, later := range []string{"vault.yaml", "crypt.yaml"} {
		suite.DeleteLaterIfThere(t, "device_delete", map[string]any{"configuration": later}, "not found")
	}

	// labels: made, changed, put on a device, found by, and taken off
	suite.DeleteLaterIfThere(t, "label_delete", map[string]any{"label": "Below"}, "no label")
	made, _ := changed(t, "label_create", map[string]any{"name": "Downstairs", "color": "#ff8800"})
	if label := acctest.Object(t, made["label"], "label"); acctest.Str(label["id"]) == "" || acctest.Str(label["color"]) != "#ff8800" {
		t.Errorf("label_create = %v", made)
	}
	if _, said := changed(t, "label_update", map[string]any{"label": "Downstairs", "name": "Below"}); !strings.Contains(said, "it was named Downstairs") {
		t.Errorf("label_update said %q", said)
	}
	if _, said := changed(t, "device_set_labels", map[string]any{"configuration": cellar, "labels": []string{"Below"}}); !strings.Contains(said, "to Below") {
		t.Errorf("device_set_labels said %q", said)
	}
	if found := acctest.Rows(t, call(t, "device_list", map[string]any{"query": "below"})["devices"], "devices"); len(found) != 1 || acctest.Str(found[0]["configuration"]) != cellar || !slices.Equal(acctest.Strs(t, found[0]["labels"], "labels"), []string{"Below"}) {
		t.Errorf("device_list by the label = %v, want cellar alone, with it", found)
	}
	if label := row(acctest.Rows(t, call(t, "label_list", nil)["labels"], "labels"), "name", "Below"); acctest.Str(label["color"]) != "#ff8800" {
		t.Errorf("label_list has the label as %v", label)
	}
	changed(t, "device_set_labels", map[string]any{"configuration": cellar, "labels": []string{}})
	changed(t, "label_delete", map[string]any{"label": "Below"})
	if label := row(acctest.Rows(t, call(t, "label_list", nil)["labels"], "labels"), "name", "Below"); label != nil {
		t.Errorf("label_list still has the deleted label: %v", label)
	}

	// a copy, renamed twice: what it shows as, and what it is
	copied, _ := changed(t, "device_clone", map[string]any{"configuration": cellar, "name": "vault", "friendly_name": "Vault"})
	if acctest.Str(copied["configuration"]) != "vault.yaml" || !slices.Contains(configurations(t), "vault.yaml") {
		t.Fatalf("device_clone = %v, and the dashboard has %v", copied, configurations(t))
	}
	if _, said := changed(t, "device_rename", map[string]any{"configuration": "vault.yaml", "friendly_name": "The Vault"}); !strings.Contains(said, "The Vault") || !strings.Contains(content(t, "vault.yaml"), "friendly_name: The Vault") {
		t.Errorf("device_rename of the name shown said %q, and the configuration is %q", said, content(t, "vault.yaml"))
	}
	renamed, said := changed(t, "device_rename", map[string]any{"configuration": "vault.yaml", "name": "crypt", "config_only": true})
	if has := configurations(t); acctest.Str(renamed["configuration"]) != "crypt.yaml" || !strings.Contains(said, "without flashing") || !slices.Contains(has, "crypt.yaml") || slices.Contains(has, "vault.yaml") {
		t.Fatalf("device_rename said %q and answered %v, and the dashboard has %v", said, renamed["configuration"], has)
	}

	// put aside and brought back
	changed(t, "device_archive", map[string]any{"configuration": "crypt.yaml"})
	if archived := acctest.Strs(t, call(t, "device_archived", nil)["configurations"], "configurations"); !slices.Contains(archived, "crypt.yaml") || slices.Contains(configurations(t), "crypt.yaml") {
		t.Errorf("after device_archive the archive has %v and the dashboard %v", archived, configurations(t))
	}
	if _, said := changed(t, "device_archive", map[string]any{"configuration": "crypt.yaml", "unarchive": true}); !strings.Contains(said, "back from the archive") || !slices.Contains(configurations(t), "crypt.yaml") {
		t.Errorf("unarchiving said %q, and the dashboard has %v", said, configurations(t))
	}

	// deleted, which a dry run does not do, and the copy's original brought back from its saved versions
	if _, said := changed(t, "device_delete", map[string]any{"configuration": "crypt.yaml", "dry_run": true}); !strings.Contains(said, "would have deleted") || !slices.Contains(configurations(t), "crypt.yaml") {
		t.Errorf("a dry run of device_delete said %q, and the dashboard has %v", said, configurations(t))
	}
	changed(t, "device_delete", map[string]any{"configuration": "crypt.yaml"})
	changed(t, "device_delete", map[string]any{"configuration": cellar})
	if has := configurations(t); slices.Contains(has, "crypt.yaml") || slices.Contains(has, cellar) {
		t.Fatalf("after device_delete the dashboard has %v", has)
	}
	if said := refused(t, "device_delete", map[string]any{"configuration": cellar}); !strings.Contains(said, "not found") {
		t.Errorf("device_delete of one already deleted said %q", said)
	}
	if deleted := acctest.Strs(t, call(t, "config_deleted", nil)["configurations"], "configurations"); !slices.Contains(deleted, cellar) {
		t.Errorf("config_deleted = %v, want cellar, whose versions are kept", deleted)
	}
	if _, said := changed(t, "config_restore", map[string]any{"configuration": cellar}); !strings.Contains(said, cellar) || !slices.Contains(configurations(t), cellar) {
		t.Errorf("config_restore of a deleted configuration said %q, and the dashboard has %v", said, configurations(t))
	}
}

// A device found on the network that is somebody else's is hidden, and listed again when asked.
func TestAFoundDeviceIgnored(t *testing.T) {
	const neighbours = "a-neighbours-plug"

	suite.PutBack(t, "device_ignore", map[string]any{"name": neighbours, "unignore": true})
	if _, said := changed(t, "device_ignore", map[string]any{"name": neighbours, "dry_run": true}); !strings.Contains(said, "would have ignored") {
		t.Errorf("a dry run of device_ignore said %q", said)
	}
	if _, said := changed(t, "device_ignore", map[string]any{"name": neighbours}); !strings.Contains(said, "ignored "+neighbours) {
		t.Errorf("device_ignore said %q", said)
	}
}

// jobs is the dashboard's jobs for a configuration, newest first.
func jobs(t *testing.T, configuration string) []map[string]any {
	t.Helper()

	return acctest.Rows(t, call(t, "firmware_jobs", map[string]any{"configuration": configuration})["jobs"], "jobs")
}

// ended waits for a job to end, and answers how.
func ended(t *testing.T, configuration, job string) string {
	t.Helper()

	var status string
	if !acctest.EventuallyWithin(longBuild, func() bool {
		status = acctest.Str(row(jobs(t, configuration), "job_id", job)["status"])

		return status != "queued" && status != "running" && status != ""
	}) {
		t.Fatalf("the job %s of %s never ended: %q", job, configuration, status)
	}

	return status
}

// Firmware is built for a pretend device, measured, cleaned and its jobs listed and stopped. Flashing is tried and fails at the upload, as a
// program takes no firmware over the air: the build before it is what this holds.
func TestFirmware(t *testing.T) {
	garret, _ := aDevice(t, "garret")

	if _, said := changed(t, "firmware_install", map[string]any{"configuration": garret, "dry_run": true}); !strings.Contains(said, "would have built the firmware for "+garret) || len(jobs(t, garret)) != 0 {
		t.Errorf("a dry run of firmware_install said %q, and the jobs are %v", said, jobs(t, garret))
	}

	measured, _ := changed(t, "firmware_analyze_memory", map[string]any{"configuration": garret})
	if analysis := strings.Join(acctest.Strs(t, measured["output"], "output"), "\n"); acctest.Str(measured["status"]) != "completed" || !strings.Contains(analysis, "Component Memory Analysis") {
		t.Errorf("firmware_analyze_memory ended %q with %q", acctest.Str(measured["status"]), analysis)
	}

	said := refused(t, "firmware_install", map[string]any{"configuration": garret})
	if !strings.Contains(said, "Successfully compiled") || !strings.Contains(said, "ended failed") {
		t.Errorf("firmware_install of a program said %q, want it built and the upload failed", said)
	}
	listed := jobs(t, garret)
	upload := row(listed, "type", "upload")
	if acctest.Str(upload["status"]) != "failed" || acctest.Str(row(listed, "job_id", acctest.Str(upload["depends_on"]))["type"]) != "compile" {
		t.Errorf("firmware_jobs after the install = %v, want a failed upload that waited on a compile", listed)
	}
	for _, job := range acctest.Rows(t, call(t, "firmware_jobs", map[string]any{"status": "failed"})["jobs"], "jobs") {
		if acctest.Str(job["status"]) != "failed" {
			t.Errorf("firmware_jobs for failed jobs answered %v", job)
		}
	}

	if _, said := changed(t, "firmware_clean", map[string]any{"configuration": garret, "dry_run": true}); !strings.Contains(said, "would have cleaned") {
		t.Errorf("a dry run of firmware_clean said %q", said)
	}
	cleaned, _ := changed(t, "firmware_clean", map[string]any{"configuration": garret})
	if how := ended(t, garret, acctest.Str(cleaned["job_id"])); how != "completed" {
		t.Errorf("firmware_clean's job ended %q", how)
	}

	// a build from nothing takes long enough to stop: the install is started, and its first job that has not ended is cancelled
	installing := make(chan error, 1)
	go func() {
		_, err := suite.Invoke("firmware_install", map[string]any{"configuration": garret})
		installing <- err
	}()
	var running string
	if !acctest.EventuallyWithin(longBuild, func() bool {
		for _, job := range acctest.RowsOf(mustInvoke(t, "firmware_jobs", map[string]any{"configuration": garret})["jobs"]) {
			if status := acctest.Str(job["status"]); status == "queued" || status == "running" {
				running = acctest.Str(job["job_id"])
			}
		}

		return running != ""
	}) {
		t.Fatal("the install never showed a job that was queued or running")
	}
	if _, said := changed(t, "firmware_cancel", map[string]any{"job_id": running}); !strings.Contains(said, running) {
		t.Errorf("firmware_cancel said %q", said)
	}
	if err := <-installing; err == nil {
		t.Error("an install whose job was stopped said it flashed the device")
	}
	if how := ended(t, garret, running); how != "cancelled" {
		t.Errorf("the stopped job ended %q", how)
	}
	if said := refused(t, "firmware_cancel", map[string]any{"job_id": "no-such-job"}); !strings.Contains(said, "not found") {
		t.Errorf("firmware_cancel of a job there is not said %q", said)
	}

	// last, as every build after it starts from nothing
	if _, said := changed(t, "firmware_reset_build_env", map[string]any{"dry_run": true}); !strings.Contains(said, "would have reset") {
		t.Errorf("a dry run of firmware_reset_build_env said %q", said)
	}
	reset, _ := changed(t, "firmware_reset_build_env", nil)
	var how string
	if !acctest.EventuallyWithin(longBuild, func() bool {
		how = acctest.Str(row(acctest.RowsOf(mustInvoke(t, "firmware_jobs", nil)["jobs"]), "job_id", acctest.Str(reset["job_id"]))["status"])

		return how == "completed" || how == "failed"
	}) || how != "completed" {
		t.Errorf("firmware_reset_build_env's job ended %q", how)
	}
}
