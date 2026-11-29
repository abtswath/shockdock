package vigembus

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallOwnerRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".shockdock", "vigembus-owner.json")
	owner, err := createInstallOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := readInstallOwner(path); err != nil || saved != owner {
		t.Fatalf("ownership record did not round trip: %v", err)
	}
	if again, err := createInstallOwner(path); err != nil || again != owner {
		t.Fatalf("ownership record was replaced on retry: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"token":"bad value"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readInstallOwner(path); err == nil {
		t.Fatal("invalid ownership token was accepted")
	}
}
