package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/cron"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
)

func TestCronToolMemoryReminder(t *testing.T) {
	cfg := config.DefaultConfig()
	settings := cognitive.Defaults("lite")
	settings.Enabled = true
	cfg.Memory = &settings
	cfg.Tools.Exec.Enabled = false
	executor := &stubJobExecutor{}
	tool := newTestCronToolWithExecutorAndConfig(t, executor, cfg)
	at := time.Now().UnixMilli()
	job := cron.CronJob{
		ID: MemoryReminderPrefix + "example", Enabled: true, DeleteAfterRun: true,
		Schedule: cron.CronSchedule{Kind: "at", AtMS: &at},
		Payload:  cron.CronPayload{Kind: MemoryReminderKind, Channel: "telegram", To: "fixture"},
	}
	if tool.canAccessJob(WithToolContext(t.Context(), "cli", "direct"), &job) ||
		tool.canAccessJob(WithToolContext(t.Context(), "telegram", "fixture"), &job) {
		t.Fatal("agent tools must not control administrator reminders")
	}
	if got := tool.ExecuteJob(t.Context(), &job); got != "ok" {
		t.Fatal(got)
	}
	select {
	case msg := <-tool.msgBus.OutboundChan():
		if msg.Context.Channel != "telegram" || msg.Context.ChatID != "fixture" ||
			msg.Content != "有一项待办到期，请在记忆列表中查看。" {
			t.Fatal("unexpected outbound notice")
		}
	case <-time.After(time.Second):
		t.Fatal("missing reminder")
	}
	for _, change := range []func(*cron.CronJob){
		func(j *cron.CronJob) { j.Payload.Command = "untrusted text" },
		func(j *cron.CronJob) { j.Payload.Message = "untrusted instructions" },
		func(j *cron.CronJob) { j.Payload.Kind = "agent_turn" },
		func(j *cron.CronJob) { j.ID = "unrelated" },
		func(j *cron.CronJob) { j.Payload.To = "" },
		func(j *cron.CronJob) { j.Payload.Channel = "system" },
		func(j *cron.CronJob) { j.Payload.Channel = "" },
		func(j *cron.CronJob) { j.Enabled = false },
		func(j *cron.CronJob) { j.Schedule.Kind = "every" },
		func(j *cron.CronJob) { j.DeleteAfterRun = false },
	} {
		bad := job
		change(&bad)
		if !strings.HasPrefix(tool.ExecuteJob(t.Context(), &bad), "Error:") {
			t.Fatal("accepted malformed reminder")
		}
	}
	if executor.lastKey != "" || len(tool.msgBus.OutboundChan()) != 0 {
		t.Fatal("bad reminder reached the model or message bus")
	}
	settings.ProspectiveMemory = false
	disabled := newTestCronToolWithExecutorAndConfig(t, executor, cfg)
	if !strings.HasPrefix(disabled.ExecuteJob(t.Context(), &job), "Error:") ||
		len(disabled.msgBus.OutboundChan()) != 0 {
		t.Fatal("disabled feature still delivered a notice")
	}
}
