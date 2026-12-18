package nativeui

import "testing"

// The page carries the object's own operations beside its tabs, and the
// drawer under its title; both open the same confirmations.
func TestVeleroPageActionsBesideTheTabs(t *testing.T) {
	h := vlObjHarness(t)
	h.vlObjPage(veleroScheduleItem, "nightly", tabOverview)
	h.wantTexts("the page", "nightly", "Last run failed", "Overview", "Runs", "Back up now", "Pause")
	h.click("Back up now")
	if dl := h.app.veleroOps.dl; dl == nil || dl.verb != vlOpBackup {
		t.Fatalf("Back up now on the page opened %+v", dl)
	}
	h.app.veleroOps.dl = nil
	h.settle()
	h.click("Pause")
	if dl := h.app.veleroOps.dl; dl == nil || dl.verb != vlOpPause {
		t.Fatalf("Pause on the page opened %+v", dl)
	}
	h.app.veleroOps.dl = nil
	h.settle()

	h.vlObjPage(veleroBackupItem, "b1", tabOverview)
	h.wantTexts("the backup's page", "Partially failed", "Delete backup", "Restores")
	h.app.setFull(false)
	h.settle()
	h.wantTexts("the drawer", "Delete backup", "Partially failed")
}
