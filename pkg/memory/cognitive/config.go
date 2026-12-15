package cognitive

import (
	"encoding/json"
	"fmt"
	"time"
)

type Config struct {
	Enabled           bool            `json:"enabled"`
	Profile           string          `json:"profile"`
	Backend           string          `json:"backend"`
	RecentDays        int             `json:"recent_days"`
	MaxContextTokens  int             `json:"max_context_tokens"`
	MaxMB             int             `json:"max_mb"`
	AutoExtract       bool            `json:"auto_extract"`
	AutoConsolidate   bool            `json:"auto_consolidate"`
	Reflection        bool            `json:"reflection"`
	EmotionalMemory   bool            `json:"emotional_memory"`
	RelationalMemory  bool            `json:"relational_memory"`
	ProspectiveMemory bool            `json:"prospective_memory"`
	DynamicForgetting bool            `json:"dynamic_forgetting"`
	AllowCloud        bool            `json:"allow_cloud"`
	Temporary         bool            `json:"temporary"`
	Retrieval         RetrievalConfig `json:"retrieval"`
	Embedding         ProviderConfig  `json:"embedding"`
	Extraction        ProviderConfig  `json:"extraction"`
	SleepCycle        SleepConfig     `json:"sleep_cycle"`
	MaxDailyCalls     int             `json:"max_daily_calls"`
	MaxDailyTokens    int             `json:"max_daily_tokens"`
	SensitiveDays     int             `json:"sensitive_days"`
}
type RetrievalConfig struct {
	TopK         int       `json:"top_k"`
	MinScore     float64   `json:"min_score"`
	HybridSearch bool      `json:"hybrid_search"`
	MMR          bool      `json:"mmr"`
	Weights      []float64 `json:"weights"`
}
type ProviderConfig struct {
	Enabled   bool   `json:"enabled"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	BaseURL   string `json:"base_url"`
	KeyEnv    string `json:"key_env"`
	TimeoutMS int    `json:"timeout_ms"`
}
type SleepConfig struct {
	Enabled     bool   `json:"enabled"`
	IdleMinutes int    `json:"idle_minutes"`
	Schedule    string `json:"schedule"`
}

func Defaults(profile string) Config {
	if profile == "" {
		profile = "balanced"
	}
	c := Config{Profile: profile, Backend: "sqlite", RecentDays: 7, MaxContextTokens: 4500, MaxMB: 512,
		AutoExtract: true, AutoConsolidate: true, Reflection: true, RelationalMemory: true, ProspectiveMemory: true,
		DynamicForgetting: true, Retrieval: RetrievalConfig{TopK: 8, MinScore: .35, HybridSearch: true, MMR: true},
		SleepCycle: SleepConfig{Enabled: true, IdleMinutes: 30, Schedule: "0 3 * * *"}, MaxDailyCalls: 12, MaxDailyTokens: 24000, SensitiveDays: 30,
		Extraction: ProviderConfig{Provider: "rules", TimeoutMS: 8000}, Embedding: ProviderConfig{Provider: "openai-compatible", TimeoutMS: 120}}
	switch profile {
	case "lite":
		c.Reflection = false
		c.Retrieval.HybridSearch = false
		c.Retrieval.TopK = 4
		c.MaxContextTokens = 1200
		c.MaxMB = 128
	case "full":
		c.MaxMB = 2048
		c.Retrieval.TopK = 16
		c.MaxDailyCalls = 48
		c.MaxDailyTokens = 96000
	}
	return c
}

func (c *Config) UnmarshalJSON(b []byte) error {
	type raw Config
	var head struct {
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return err
	}
	*c = Defaults(head.Profile)
	return json.Unmarshal(b, (*raw)(c))
}
func (c Config) Validate() error {
	if c.Profile != "lite" && c.Profile != "balanced" && c.Profile != "full" || c.Backend != "sqlite" || c.RecentDays < 1 || c.RecentDays > 90 || c.MaxMB < 4 || c.MaxMB > 16384 || c.MaxContextTokens < 1 || c.MaxContextTokens > 64000 || c.Retrieval.TopK < 1 || c.Retrieval.TopK > 100 || c.Retrieval.MinScore < 0 || c.Retrieval.MinScore > 1 || c.SensitiveDays < 1 || c.SensitiveDays > 365 || c.SleepCycle.IdleMinutes < 1 || c.SleepCycle.IdleMinutes > 1440 {
		return fmt.Errorf("invalid memory configuration for profile %q", c.Profile)
	}
	if c.Embedding.TimeoutMS < 1 || time.Duration(c.Embedding.TimeoutMS)*time.Millisecond > 2*time.Second {
		return fmt.Errorf("embedding timeout must be 1..2000 ms")
	}
	return nil
}
