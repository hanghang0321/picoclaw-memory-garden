package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCognitiveConfigV3(t *testing.T) {
	if c := DefaultConfig(); c.Memory != nil && c.Memory.Enabled {
		t.Fatal("legacy installations must opt in")
	}
	data, err := os.ReadFile("../../config/memory.example.json")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Memory
	if m == nil || !m.Enabled || m.AllowCloud || m.Embedding.Enabled || m.Extraction.Enabled || m.Validate() != nil || m.Retrieval.TopK != 8 {
		t.Fatal("invalid defaults in memory example")
	}
	for _, profile := range []string{"lite", "balanced", "full"} {
		var cfg Config
		raw := []byte(`{"version":3,"memory":{"enabled":true,"profile":"` + profile + `","auto_extract":false}}`)
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.Memory == nil || cfg.Memory.Validate() != nil || cfg.Memory.AutoExtract || cfg.Memory.Profile != profile || cfg.Memory.RecentDays != 7 {
			t.Errorf("bad profile defaults for %s", profile)
		}
	}
}
