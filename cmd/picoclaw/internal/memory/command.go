// Package memory implements offline, scoped administration of cognitive memory.
package memory

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
	"github.com/sipeed/picoclaw/pkg/routing"
)

type options struct {
	scope                                 cognitive.Scope
	query                                 cognitive.Query
	json, dry, encrypted, private         bool
	n                                     int
	from, to, due, applicability, passEnv string
	newType                               string
	apply                                 bool
	days                                  int
	reminder                              reminderOptions
}

func NewMemoryCommand() *cobra.Command {
	o := &options{}
	root := &cobra.Command{Use: "memory", Short: "查看、维护和迁移本地记忆", Long: "按工作区、智能体、用户和群聊隔离管理记忆。使用 --json 获取单行 JSON。"}
	f := root.PersistentFlags()
	f.StringVar(&o.scope.Workspace, "workspace", "", "工作区路径，默认使用所选智能体的配置")
	f.StringVar(&o.scope.Agent, "agent", "main", "智能体 ID")
	f.StringVar(&o.scope.User, "user", "local", "本机用户 local 或完整的 channel:account:sender")
	f.StringVar(&o.scope.Group, "group", "", "群组或频道 ID，私聊留空")
	f.StringVar(&o.scope.Session, "session", "", "限定来源会话，不支持该限制的命令会报错")
	f.BoolVar(&o.scope.Sensitive, "sensitive", false, "授权本次操作访问敏感记忆")
	f.BoolVar(&o.json, "json", false, "输出单行 JSON")
	add := func(use, short string, n int) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(n), RunE: o.run}
		root.AddCommand(cmd)
		return cmd
	}
	add("status", "显示配置状态及授权范围内的条数", 0)
	add("style 消息", "在本机预览这句话适用的回答偏好，不保存输入，不调用模型", 1)
	add("prefer 偏好", "保存明确的长期回答偏好，如「以后技术问题请详细解答」", 1)
	for _, c := range []*cobra.Command{
		add("list", "按事件时间倒序查看记忆", 0), add("search 查询", "检索相关记忆", 1),
	} {
		f := c.Flags()
		f.StringVar(&o.query.Type, "type", "", "记忆类型")
		f.StringVar(&o.query.Status, "status", "active", "状态，如 active、candidate、all")
		f.StringVar(&o.query.Subject, "subject", "", "事实主题")
		f.StringVar(&o.query.Entity, "entity", "", "实体")
		f.StringVar(&o.query.Location, "location", "", "地点")
		f.StringVar(&o.query.Related, "related", "", "关联的记忆 ID")
		f.StringVar(&o.from, "from", "", "起始时刻，RFC3339")
		f.StringVar(&o.to, "to", "", "截止时刻，RFC3339")
		f.IntVar(&o.query.Limit, "limit", 0, "条数上限，0 使用默认值")
		f.IntVar(&o.query.Offset, "offset", 0, "跳过条数")
		if c.Name() == "search" {
			f.IntVar(&o.query.Budget, "budget", 0, "返回结果的 token 上限")
			f.Float64Var(&o.query.MinScore, "min-score", 0, "最低分，0 使用配置值")
		}
	}
	add("inspect ID", "查看详情", 1)
	history := add("history", "回看近期对话，按会话和时间倒序分页", 0)
	history.Flags().IntVar(&o.query.Limit, "limit", 0, "返回条数，默认 20")
	history.Flags().IntVar(&o.query.Offset, "offset", 0, "跳过条数")
	add("versions ID", "查看历史版本", 1)
	add("undo ID", "恢复上个版本", 1)
	create := add("add 内容", "添加已确认的记忆，内容为 - 时从标准输入读取", 1)
	create.Flags().StringVar(&o.newType, "type", "semantic", "记忆类型")
	create.Flags().StringVar(&o.query.Subject, "subject", "", "事实主题，如 nickname")
	create.Flags().StringVar(&o.applicability, "applicability", "", "行为经验适用范围")
	create.Flags().StringVar(&o.due, "due", "", "待办到期时刻，RFC3339")
	create.Flags().BoolVar(&o.private, "private", false, "标记为敏感，须同时传 --sensitive")
	add("update ID 内容", "修订内容，内容为 - 时从标准输入读取", 2)
	add("forget ID", "彻底删除记忆并阻止相同来源再次导入", 1)
	add("retry-erasures", "重试当前身份分区未完成的会话清理", 0)
	add("approve ID", "确认并启用候选记忆", 1)
	add("reject ID", "标为已拒绝，保留原始会话", 1)
	add("pin ID", "固定记忆", 1)
	add("unpin ID", "取消固定", 1)
	plan := add("plan ID complete|cancel|postpone", "完成、取消或延期一项待办", 2)
	plan.Flags().StringVar(&o.due, "due", "", "延期至指定的 RFC3339 时刻")
	for _, c := range []*cobra.Command{create, plan} {
		c.Flags().BoolVar(&o.reminder.requested, "schedule", false, "明确授权为待办设置一次性通知，需要先停止网关")
		c.Flags().StringVar(&o.reminder.channel, "channel", "", "授权投递的渠道")
		c.Flags().StringVar(&o.reminder.recipient, "to", "", "授权接收提醒的聊天 ID")
	}
	add("unschedule ID", "撤销待办提醒，保留待办本身", 1)
	add("consolidate", "巩固记忆", 0)
	add("reflect", "生成待审核的反思候选", 0)
	add("sleep", "执行一次闲时整理", 0)
	for _, c := range []*cobra.Command{add("export 文件", "备份至新文件，默认不加密", 1), add("import 文件", "导入同一身份分区的备份", 1)} {
		c.Flags().BoolVar(&o.encrypted, "encrypted", false, "使用口令加密的备份")
		c.Flags().StringVar(&o.passEnv, "passphrase-env", "PICOCLAW_MEMORY_PASSPHRASE", "提供口令的环境变量名")
	}
	add("migrate", "检测旧文件，备份后导入为待审核候选", 0).Flags().BoolVar(&o.dry, "dry-run", false, "只扫描原始文件，不创建数据库或备份")
	prune := add("prune-backups", "预演清理旧迁移 ZIP，显式传 --apply 才会删除", 0)
	prune.Flags().IntVar(&o.days, "days", 30, "仅匹配超过此天数的本分区迁移 ZIP")
	prune.Flags().BoolVar(&o.apply, "apply", false, "确认永久清理上述备份")
	add("doctor", "检查当前数据库及索引完整性", 0)
	bench := add("benchmark [查询]", "测量本机检索耗时，不调用模型", 0)
	bench.Args = cobra.MaximumNArgs(1)
	bench.Flags().IntVar(&o.n, "n", 100, "查询次数，1 至 10000")
	return root
}

// LoadConfig may migrate and rewrite old installations. Management commands
// only need the workspace and memory settings, never provider credentials.
func (o *options) settings() (cognitive.Scope, cognitive.Config, error) {
	s := o.scope
	cfg := cognitive.Defaults("balanced")
	for _, id := range []string{s.Agent, s.User, s.Group, s.Session} {
		if strings.TrimSpace(id) != id || strings.ContainsAny(id, "\x00\r\n") || len(id) > 4096 {
			return s, cfg, cognitive.ErrScope
		}
	}
	if s.User == "" || s.Agent == "" || s.Agent != routing.NormalizeAgentID(s.Agent) {
		return s, cfg, cognitive.ErrScope
	}
	var settings struct {
		Agents config.AgentsConfig
		Memory *cognitive.Config
		Tools  struct{ Cron config.CronToolsConfig }
	}
	defaults := config.DefaultConfig()
	settings.Tools.Cron = defaults.Tools.Cron
	data, err := os.ReadFile(internal.GetConfigPath())
	if err == nil {
		if err = json.Unmarshal(data, &settings); err != nil {
			return s, cfg, fmt.Errorf("读取工作区和记忆配置失败: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return s, cfg, err
	}
	if settings.Memory != nil {
		cfg = *settings.Memory
	}
	if w := settings.Agents.Defaults.Workspace; w != "" {
		defaults.Agents.Defaults.Workspace = w
	}
	if v := os.Getenv("PICOCLAW_AGENTS_DEFAULTS_WORKSPACE"); v != "" {
		defaults.Agents.Defaults.Workspace = v
	}
	o.reminder.workspace, err = filepath.Abs(defaults.WorkspacePath())
	if err != nil {
		return s, cfg, err
	}
	o.reminder.enabled = settings.Tools.Cron.Enabled && cfg.Enabled && cfg.ProspectiveMemory && !cfg.Temporary
	if s.Workspace == "" {
		w := o.reminder.workspace
		named := s.Agent != "main"
		for _, a := range settings.Agents.List {
			if routing.NormalizeAgentID(a.ID) == s.Agent {
				if strings.TrimSpace(a.Workspace) != "" {
					w = strings.TrimSpace(a.Workspace)
					named = false
				} else if a.Default {
					named = false
				}
				break
			}
		}
		if named {
			w = filepath.Join(w, "..", "workspace-"+s.Agent)
		}
		s.Workspace = w
	}
	if strings.TrimSpace(s.Workspace) == "" {
		return s, cfg, cognitive.ErrScope
	}
	if s.Workspace == "~" || strings.HasPrefix(s.Workspace, "~/") {
		home, e := os.UserHomeDir()
		if e != nil {
			return s, cfg, e
		}
		s.Workspace = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(s.Workspace, "~"), "/"))
	}
	s.Workspace, err = filepath.Abs(s.Workspace)
	if err != nil {
		return s, cfg, err
	}
	return s, cfg, cfg.Validate()
}

func (o *options) run(cmd *cobra.Command, args []string) error {
	s, cfg, err := o.settings()
	if err != nil {
		return err
	}
	if s.Session != "" {
		switch cmd.Name() {
		case "list", "search", "add", "prefer", "inspect", "versions", "update", "forget", "pin", "unpin", "approve", "reject", "undo", "migrate", "history", "plan", "unschedule":
		default:
			return errors.New("该命令操作整个分区，无法限定 --session")
		}
	}
	if (cmd.Name() == "add" || cmd.Name() == "plan") && !o.reminder.requested &&
		(cmd.Flags().Changed("channel") || cmd.Flags().Changed("to")) {
		return errors.New("授权通知时必须同时指定 --schedule、--channel 和 --to")
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := json.NewEncoder(cmd.OutOrStdout())
	if !o.json {
		out.SetIndent("", "  ")
	}
	if cmd.Name() == "migrate" && o.dry {
		report, err := cognitive.PreviewLegacy(ctx, s)
		if err != nil {
			return err
		}
		return out.Encode(report)
	}
	if cmd.Name() == "prune-backups" {
		count, err := cognitive.PruneLegacyBackups(ctx, s, o.days, o.apply)
		if err != nil {
			return err
		}
		return out.Encode(map[string]any{"dry_run": !o.apply, "days": o.days, "count": count})
	}
	db := cognitive.DBPath(s.Workspace)
	if cmd.Name() == "style" {
		if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
			return out.Encode([]cognitive.ResponsePreference{})
		}
	}
	if cmd.Name() == "status" {
		if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
			return out.Encode(status(cfg, false, 0))
		}
	}
	if cfg.Temporary {
		return errors.New("临时对话模式下无法操作持久记忆")
	}
	m, err := cognitive.OpenAdmin(db, cfg)
	if err != nil {
		return err
	}
	defer m.Close()
	result, err := o.execute(ctx, m, s, cfg, cmd, args)
	if err != nil {
		return err
	}
	return out.Encode(result)
}

func status(cfg cognitive.Config, exists bool, count int) map[string]any {
	return map[string]any{"enabled": cfg.Enabled, "profile": cfg.Profile, "backend": cfg.Backend, "exists": exists, "count": count}
}

func parseTime(text string) (time.Time, error) {
	if text == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, text)
}

func readText(cmd *cobra.Command, arg string) (string, error) {
	if arg == "-" {
		b, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 65537))
		if err != nil {
			return "", err
		}
		arg = string(b)
	}
	if len(arg) > 65536 || strings.TrimSpace(arg) == "" {
		return "", cognitive.ErrInvalid
	}
	return strings.TrimSpace(arg), nil
}

func (o *options) execute(ctx context.Context, m *cognitive.Manager, s cognitive.Scope, cfg cognitive.Config, cmd *cobra.Command, args []string) (any, error) {
	action := cmd.Name()
	switch action {
	case "style":
		return m.ResponsePreferences(ctx, s, args[0])
	case "prefer":
		if !cfg.Enabled {
			return nil, errors.New("请先在配置中启用 memory.enabled")
		}
		text, err := readText(cmd, args[0])
		if err != nil {
			return nil, err
		}
		rows, err := m.SetResponsePreferences(ctx, cognitive.Turn{Scope: s, User: text, Source: "cli:" + rand.Text()})
		if errors.Is(err, cognitive.ErrInvalid) {
			return nil, errors.New("未识别到可以保存的明确偏好，请尝试「以后技术问题请详细解答」")
		}
		return rows, err
	case "status":
		n, err := m.Count(ctx, s)
		return status(cfg, true, n), err
	case "history":
		limit := o.query.Limit
		if limit == 0 {
			limit = 20
		}
		if limit < 1 || limit > 512 || o.query.Offset < 0 {
			return nil, cognitive.ErrInvalid
		}
		turns, err := m.History(ctx, s, limit, o.query.Offset)
		if err != nil {
			return nil, err
		}
		rows := make([]map[string]any, 0, len(turns))
		for _, turn := range turns {
			rows = append(rows, map[string]any{
				"session": turn.Scope.Session, "at": turn.At, "user": turn.User, "reply": turn.Reply,
			})
		}
		return rows, nil
	case "retry-erasures":
		return map[string]bool{"ok": true}, erase(ctx, m, s, "")
	case "list", "search":
		q := o.query
		q.Session = s.Session
		var err error
		if q.From, err = parseTime(o.from); err != nil {
			return nil, err
		}
		if q.To, err = parseTime(o.to); err != nil {
			return nil, err
		}
		if (!q.To.IsZero() && q.From.After(q.To)) || q.Limit > 1000 || q.Limit < 0 || q.Offset < 0 {
			return nil, cognitive.ErrInvalid
		}
		if action == "list" {
			return m.List(ctx, s, q)
		}
		if q.Text, err = readText(cmd, args[0]); err != nil {
			return nil, err
		}
		return m.Search(ctx, s, q)
	case "add":
		text, err := readText(cmd, args[0])
		if err != nil {
			return nil, err
		}
		due, err := parseTime(o.due)
		if err != nil {
			return nil, err
		}
		x := cognitive.Item{Type: o.newType, Subject: o.query.Subject, Applicability: o.applicability, Content: text, DueAt: due,
			Confirmed: true, Confidence: 1, Importance: .8, Session: s.Session, Sources: []string{"cli:" + rand.Text()}}
		if o.private {
			x.Sensitivity = "sensitive"
		}
		if !o.reminder.requested {
			return m.Save(ctx, s, x)
		}
		return o.reminder.change(s, x, false, func() (cognitive.Item, error) {
			saved, err := m.Save(ctx, s, x)
			// Equal items merge. Apply the administrator's requested date even
			// when the stored item had another due time.
			if err == nil && !saved.DueAt.Equal(due) {
				return m.Plan(ctx, s, saved.ID, "postpone", due)
			}
			return saved, err
		})
	case "consolidate", "reflect", "sleep":
		return m.Maintain(ctx, s, action)
	case "doctor":
		return map[string]bool{"ok": true}, m.Doctor(ctx)
	case "benchmark":
		query := "近期项目"
		if len(args) > 0 {
			query = args[0]
		}
		return m.Benchmark(ctx, s, query, o.n)
	case "migrate":
		report, err := m.MigrateLegacy(ctx, s)
		if err != nil && report.Backup != "" {
			return nil, fmt.Errorf("迁移失败，源文件备份保留在 %q: %w", report.Backup, err)
		}
		return report, err
	case "export", "import":
		return o.archive(ctx, m, s, action, args[0])
	}
	id := args[0]
	x, err := m.Get(ctx, s, id)
	if err != nil {
		return nil, err
	}
	if s.Session != "" && x.Session != s.Session {
		return nil, cognitive.ErrNotFound
	}
	if (action == "approve" || action == "reject") && x.Status != "candidate" {
		return nil, errors.New("只能审核 candidate 状态的记忆")
	}
	switch action {
	case "inspect":
		return x, nil
	case "versions":
		return m.Versions(ctx, s, id)
	case "undo":
		if x.Type != cognitive.Prospective {
			return m.Undo(ctx, s, id)
		}
		return o.reminder.change(s, x, false, func() (cognitive.Item, error) { return m.Undo(ctx, s, id) })
	case "plan":
		if x.Type != cognitive.Prospective || x.Status == "candidate" || x.Status == "rejected" ||
			(args[1] != "postpone" && (o.reminder.requested || o.due != "")) {
			return nil, cognitive.ErrInvalid
		}
		when, err := parseTime(o.due)
		if err != nil {
			return nil, err
		}
		x.DueAt = when
		return o.reminder.change(s, x, args[1] != "postpone", func() (cognitive.Item, error) {
			return m.Plan(ctx, s, id, args[1], when)
		})
	case "unschedule":
		if x.Type != cognitive.Prospective {
			return nil, cognitive.ErrInvalid
		}
		return o.reminder.change(s, x, true, nil)
	case "reject":
		x.Status = "rejected"
		return m.Save(ctx, s, x)
	case "forget":
		if x.Type == cognitive.Prospective {
			if _, err := o.reminder.change(s, x, true, nil); err != nil {
				return nil, err
			}
		}
		return map[string]string{"forgotten": id}, erase(ctx, m, s, id)
	case "pin", "unpin":
		return m.Pin(ctx, s, id, action == "pin")
	case "approve":
		x.Inferred = false
		x.Confirmed = true
		x.Confidence = 1
		x.Status = "active"
		return m.Save(ctx, s, x)
	case "update":
		if x.Content, err = readText(cmd, args[1]); err != nil {
			return nil, err
		}
		x.Inferred = false
		x.Confirmed = true
		x.Confidence = 1
		x.Change = "correction"
		return m.Save(ctx, s, x)
	}
	return nil, cognitive.ErrInvalid
}

func erase(ctx context.Context, m *cognitive.Manager, s cognitive.Scope, id string) error {
	dir := filepath.Join(s.Workspace, "sessions")
	info, err := os.Lstat(dir)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("拒绝访问非目录或链接形式的会话存储")
		}
		store, err := memory.NewJSONLStore(dir)
		if err != nil {
			return err
		}
		defer store.Close()
		m.SetTurnEraser(store)
	} else if !errors.Is(err, os.ErrNotExist) || id == "" {
		return err
	}
	if id == "" {
		return m.RetryErasures(ctx, s)
	}
	return m.Forget(ctx, s, id)
}

func (o *options) archive(ctx context.Context, m *cognitive.Manager, s cognitive.Scope, action, name string) (any, error) {
	password := ""
	if o.encrypted {
		password = os.Getenv(o.passEnv)
		if strings.TrimSpace(password) == "" {
			return nil, errors.New("加密备份需要通过指定环境变量提供口令")
		}
	}
	if action == "import" {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var n int
		if o.encrypted {
			n, err = m.ImportEncrypted(ctx, s, f, password)
		} else {
			n, err = m.Import(ctx, s, f)
		}
		return map[string]int{"imported": n}, err
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if o.encrypted {
		err = m.ExportEncrypted(ctx, s, f, password)
	} else {
		err = m.Export(ctx, s, f)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(name)
		return nil, err
	}
	return map[string]any{"file": name, "encrypted": o.encrypted}, nil
}
