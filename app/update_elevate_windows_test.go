//go:build windows

package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunUpdateHelperIgnoresRegularArgs(t *testing.T) {
	cases := [][]string{
		{"rockpload.exe"},
		{"rockpload.exe", "--other"},
		{"rockpload.exe", updateHelperFlag, "file"},
		{"rockpload.exe", "--other", "file", "checksum"},
	}

	for _, args := range cases {
		if handled, _ := RunUpdateHelper(args); handled {
			t.Errorf("RunUpdateHelper(%q) handled, want ignored", args)
		}
	}
}

func TestRunUpdateHelperRejectsChecksumMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update.exe")
	if err := os.WriteFile(path, []byte("not the expected binary"), 0644); err != nil {
		t.Fatal(err)
	}

	handled, code := RunUpdateHelper([]string{"rockpload.exe", updateHelperFlag, path, "00"})
	if !handled || code == 0 {
		t.Fatalf("RunUpdateHelper = (%v, %d), want handled with non-zero exit code", handled, code)
	}

	msg, err := os.ReadFile(path + ".err")
	if err != nil {
		t.Fatalf("error file not written: %v", err)
	}
	if string(msg) != "invalid checksum" {
		t.Errorf("error file = %q, want %q", msg, "invalid checksum")
	}
}

func TestApplyUpdateFileRequiresChecksum(t *testing.T) {
	if err := applyUpdateFile(filepath.Join(t.TempDir(), "missing.exe"), ""); err == nil {
		t.Fatal("applyUpdateFile without checksum succeeded, want error")
	}
}
