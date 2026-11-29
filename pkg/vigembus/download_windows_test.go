package vigembus

import "testing"

func TestDownloadOfficialInstaller(t *testing.T) {
	path := downloadOfficialInstaller(t)
	if err := verifyInstaller(path); err != nil {
		t.Fatal(err)
	}
}
