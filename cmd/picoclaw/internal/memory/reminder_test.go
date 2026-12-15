package memory

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/cron"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
	"github.com/sipeed/picoclaw/pkg/tools"
)

func setupReminders(t *testing.T) (string, string) {
	t.Helper()
	workspace := setupCLI(t)
	t.Setenv("PICOCLAW_TOOLS_CRON_ENABLED", "")
	if err := os.WriteFile(os.Getenv(config.EnvConfig), []byte(`{"memory":{"enabled":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	return workspace, filepath.Join(workspace, "cron", "jobs.json")
}

func TestMemoryCLIReminderLifecycle(t *testing.T) {
	_, path := setupReminders(t)
	unrelated, err := cron.NewCronService(path, nil).AddJob("fixture", cron.CronSchedule{Kind: "cron", Expr: "0 * * * *"}, "other task", "telegram", "other")
	if err != nil {
		t.Fatal(err)
	}
	due := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	text := "整理实验样本并记录结果"
	args := []string{"add", text, "--type", "prospective", "--due", due.Format(time.RFC3339), "--schedule", "--channel", "telegram", "--to", "test"}
	x := decodeCLI[cognitive.Item](t, args...)
	if again := decodeCLI[cognitive.Item](t, args...); again.ID != x.ID {
		t.Fatal("repeated add did not merge")
	}
	check := func(when time.Time, to string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte(text)) || bytes.Contains(data, []byte(x.ID)) {
			t.Fatal("cron must never contain memory contents or raw IDs")
		}
		jobs := cron.NewCronService(path, nil).ListJobs(true)
		if len(jobs) < 1 || jobs[0].ID != unrelated.ID || jobs[0].Payload != unrelated.Payload {
			t.Fatal("unrelated cron overwritten")
		}
		if when.IsZero() {
			if len(jobs) != 1 {
				t.Fatal("stale reminder")
			}
			return
		}
		if len(jobs) != 2 {
			t.Fatal("unexpected reminder count")
		}
		j := jobs[1]
		if !j.Enabled || !j.DeleteAfterRun || j.Schedule.Kind != "at" || j.Schedule.AtMS == nil || *j.Schedule.AtMS != when.UnixMilli() ||
			j.State.NextRunAtMS == nil || *j.State.NextRunAtMS != when.UnixMilli() ||
			j.Payload != (cron.CronPayload{Kind: tools.MemoryReminderKind, Channel: "telegram", To: to}) {
			t.Fatal("not a limited, one-shot notification")
		}
	}
	check(due, "test")
	later := due.Add(time.Hour)
	runCLI(t, false, "plan", x.ID, "postpone", "--due", later.Format(time.RFC3339))
	check(later, "test")
	runCLI(t, false, "undo", x.ID)
	check(due, "test")
	runCLI(t, true, "plan", x.ID, "complete", "--user", "another")
	check(due, "test")
	runCLI(t, false, "plan", x.ID, "complete")
	check(time.Time{}, "")
	runCLI(t, false, "undo", x.ID)
	check(time.Time{}, "")
	reschedule := []string{"plan", x.ID, "postpone", "--due", later.Format(time.RFC3339), "--schedule", "--channel", "telegram", "--to", "test2"}
	runCLI(t, false, reschedule...)
	check(later, "test2")
	runCLI(t, false, "plan", x.ID, "cancel")
	check(time.Time{}, "")
	runCLI(t, false, reschedule...)
	runCLI(t, false, "unschedule", x.ID)
	runCLI(t, false, "unschedule", x.ID)
	check(time.Time{}, "")
	if decodeCLI[cognitive.Item](t, "inspect", x.ID).Status != "active" {
		t.Fatal("unschedule should retain active item")
	}
	runCLI(t, false, reschedule...)
	runCLI(t, false, "forget", x.ID)
	check(time.Time{}, "")
}

func TestMemoryCLIReminderRequiresAuthorization(t *testing.T) {
	workspace, path := setupReminders(t)
	due := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	target := []string{"--schedule", "--channel", "telegram", "--to", "test"}
	plan := []string{"add", "小组讨论", "--type", "prospective", "--due", due}
	for _, flags := range [][]string{
		{"--schedule"}, {"--schedule", "--channel", "telegram"}, {"--channel", "telegram", "--to", "test"},
		{"--schedule", "--channel", "cli", "--to", "direct"}, {"--schedule", "--channel", "telegram", "--to", "*"},
		{"--schedule", "--channel", "telegram", "--to", " \n"},
		{"--schedule", "--channel", "telegram", "--to", "test", "--workspace", t.TempDir()},
	} {
		runCLI(t, true, append(plan, flags...)...)
	}
	for _, args := range [][]string{
		{"add", "测试", "--due", due},
		{"add", "测试", "--type", "prospective"},
		{"add", "测试", "--type", "prospective", "--due", "2000-01-01T00:00:00Z"},
	} {
		runCLI(t, true, append(args, target...)...)
	}
	t.Setenv("PICOCLAW_TOOLS_CRON_ENABLED", "false")
	runCLI(t, true, append(plan, target...)...)
	t.Setenv("PICOCLAW_TOOLS_CRON_ENABLED", "")
	pid := filepath.Join(filepath.Dir(workspace), ".picoclaw.pid")
	if err := os.WriteFile(pid, []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	runCLI(t, true, append(plan, target...)...)
	if err := os.Remove(pid); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []string{`{}`, `{"memory":{"enabled":true,"prospective_memory":false}}`, `{"memory":{"enabled":true},"tools":{"cron":{"enabled":false}}}`} {
		if err := os.WriteFile(os.Getenv(config.EnvConfig), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		runCLI(t, true, append(plan, target...)...)
	}
	if len(decodeCLI[[]cognitive.Item](t, "list", "--status", "all")) != 0 {
		t.Fatal("failed authorization wrote a memory")
	}
	x := decodeCLI[cognitive.Item](t, plan...)
	runCLI(t, false, "plan", x.ID, "postpone", "--due", due)
	runCLI(t, true, append([]string{"plan", x.ID, "complete"}, target...)...)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unexpected cron file")
	}
}

func TestMemoryCLIReminderProtectsStore(t *testing.T) {
	workspace, path := setupReminders(t)
	due := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	args := []string{"add", "整理文件", "--type", "prospective", "--due", due, "--schedule", "--channel", "telegram", "--to", "test"}
	x := decodeCLI[cognitive.Item](t, args...)
	pid := filepath.Join(filepath.Dir(workspace), ".picoclaw.pid")
	if err := os.WriteFile(pid, []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	runCLI(t, true, "plan", x.ID, "cancel")
	runCLI(t, true, "forget", x.ID)
	if err := os.Remove(pid); err != nil {
		t.Fatal(err)
	}
	bad := []byte(`{"version":20,"jobs":[]}`)
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	runCLI(t, true, "plan", x.ID, "complete")
	runCLI(t, true, args...)
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, bad) {
		t.Fatal("damaged existing store")
	}
	if decodeCLI[cognitive.Item](t, "inspect", x.ID).Status != "active" {
		t.Fatal("memory changed while cron update blocked")
	}
}
