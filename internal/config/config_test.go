package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidate(t *testing.T) {
	for key, bad := range map[string][]string{
		"gateway": {"192.168.1.5/evil", "a b", "host:99999", "user@host"}, "port": {"0", "http", "70000"},
		"poll-interval": {"1"}, "record-interval": {"5"}, "raw-days": {"0"}, "import-sd": {"perhaps"},
		"timezone": {"Mars/Base"}, "listen": {"everywhere"}, "nonsense": {"1"},
	} {
		for _, v := range bad {
			c := Default()
			if err := c.Set(key, v); err == nil && c.Validate() == nil {
				t.Errorf("%s=%q was accepted", key, v)
			}
		}
	}
	for _, v := range []string{"192.168.1.5", "gw3000.lan", "http://192.168.1.5/", "10.0.0.2:8080", "[fd00::5]:80", "fd00::5"} {
		c := Default()
		if err := c.Set("gateway", v); err != nil || c.Validate() != nil {
			t.Errorf("gateway=%q was refused: %v", v, c.Validate())
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	c := Default()
	c.Gateway, c.ImportSD = "192.168.1.5", false
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	t.Setenv("HWS_RAW_DAYS", "30")
	got, err := Load(p)
	if err != nil || got.Gateway != "192.168.1.5" || got.ImportSD || got.RawDays != 30 || got.Port != 8099 {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none.json")); err != nil {
		t.Errorf("a missing file should mean defaults: %v", err)
	}
}
