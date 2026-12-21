package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsSurvivePublicUpdate(t *testing.T) {
	original := embeddedSettings
	t.Cleanup(func() { embeddedSettings = original })
	for _, source := range []string{"embedded", "file"} {
		t.Run(source, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("LOCALAPPDATA", t.TempDir())
			data := []byte(`{"apps_api_login":"test","apps_api_password":"example"}`)
			embeddedSettings = nil
			if source == "embedded" {
				embeddedSettings = data
			} else if err := os.WriteFile("settings.json", data, 0600); err != nil {
				t.Fatal(err)
			}
			first, _, err := loadSettings()
			if err != nil {
				t.Fatal(err)
			}
			embeddedSettings = nil
			if source == "file" {
				if err := os.Remove("settings.json"); err != nil {
					t.Fatal(err)
				}
			}
			got, _, err := loadSettings()
			if err != nil || got != first {
				t.Fatalf("settings after update: equal=%t, err=%v", got == first, err)
			}
			t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "empty"))
			if _, _, err := loadSettings(); err == nil {
				t.Fatal("expected a first-run error for a public build without saved settings")
			}
		})
	}
}
