package store

import (
	"testing"

	"clawbench-fleet/internal/domain"
)

// The automatic rollout remembers the version it last handled in the settings
// table. These two helpers are the only access to it, so both the "no row yet"
// and the "clear it again" paths have to work.
func TestSettingValueRoundTrip(t *testing.T) {
	st := openTestStore(t)

	// Nothing recorded yet reads as an empty string, not as an error.
	got, err := st.GetSettingValue("auto_upgrade_last_version")
	if err != nil || got != "" {
		t.Fatalf("missing key = %q %v, want an empty value", got, err)
	}
	if err := st.SetSettingValue("auto_upgrade_last_version", "0.143.0"); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetSettingValue("auto_upgrade_last_version")
	if err != nil || got != "0.143.0" {
		t.Fatalf("after write = %q %v", got, err)
	}
	// Writing again replaces the old value instead of adding a second row.
	if err := st.SetSettingValue("auto_upgrade_last_version", "0.144.0"); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.GetSettingValue("auto_upgrade_last_version"); got != "0.144.0" {
		t.Fatalf("after overwrite = %q", got)
	}
	// An empty value clears the row, so the next read looks like a fresh start.
	if err := st.SetSettingValue("auto_upgrade_last_version", ""); err != nil {
		t.Fatal(err)
	}
	if got, err = st.GetSettingValue("auto_upgrade_last_version"); err != nil || got != "" {
		t.Fatalf("after clear = %q %v", got, err)
	}
}

// The bookkeeping rows must not disturb the platform settings blob: they share
// one table, and a careless query would overwrite the wrong row.
func TestSettingValueLeavesPlatformSettingsAlone(t *testing.T) {
	st := openTestStore(t)
	if err := st.SetSettingValue("auto_upgrade_last_version", "0.143.0"); err != nil {
		t.Fatal(err)
	}
	want := domain.Settings{PortStart: 21000, PortEnd: 21010, BackupHour: 3}
	if err := st.SaveSettings(want); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSettingValue("auto_upgrade_last_version", "0.144.0"); err != nil {
		t.Fatal(err)
	}
	got, err := st.LoadSettings(want)
	if err != nil {
		t.Fatal(err)
	}
	if got.PortStart != want.PortStart || got.BackupHour != want.BackupHour {
		t.Fatalf("platform settings changed: %+v", got)
	}
	if value, _ := st.GetSettingValue("auto_upgrade_last_version"); value != "0.144.0" {
		t.Fatalf("bookkeeping value = %q", value)
	}
}

// A closed database has to report an error rather than look like an empty row.
func TestSettingValueReportsStoreErrors(t *testing.T) {
	st := openTestStore(t)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetSettingValue("auto_upgrade_last_version"); err == nil {
		t.Fatal("a closed store must fail the read")
	}
	if err := st.SetSettingValue("auto_upgrade_last_version", "1.0.0"); err == nil {
		t.Fatal("a closed store must fail the write")
	}
	if err := st.SetSettingValue("auto_upgrade_last_version", ""); err == nil {
		t.Fatal("a closed store must fail the clear")
	}
}
