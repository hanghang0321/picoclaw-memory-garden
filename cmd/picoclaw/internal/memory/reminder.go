package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	"github.com/sipeed/picoclaw/pkg/cron"
	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/memory/cognitive"
	"github.com/sipeed/picoclaw/pkg/tools"
)

type reminderOptions struct {
	requested, enabled            bool
	workspace, channel, recipient string
}

func reminderID(s cognitive.Scope, id string) string {
	raw, _ := json.Marshal([5]string{s.Workspace, s.Agent, s.User, s.Group, id})
	return fmt.Sprintf("%s%x", tools.MemoryReminderPrefix, sha256.Sum256(raw))
}

func (o reminderOptions) validate(s cognitive.Scope, x cognitive.Item) error {
	enabled := o.enabled
	if env := os.Getenv("PICOCLAW_TOOLS_CRON_ENABLED"); env != "" {
		allow, err := strconv.ParseBool(env)
		enabled = enabled && err == nil && allow
	}
	if !enabled {
		return errors.New("提醒需要启用 memory.enabled、memory.prospective_memory 和 tools.cron.enabled")
	}
	if s.Workspace != o.workspace {
		return errors.New("仅网关默认工作区支持主动提醒")
	}
	if !tools.ValidMemoryReminderTarget(o.channel, o.recipient) {
		return errors.New("请明确指定有效的 --channel 和 --to，不支持内部通道或通配符")
	}
	if x.Type != cognitive.Prospective || !x.Confirmed || x.Inferred || x.DueAt.UnixMilli() <= time.Now().UnixMilli() {
		return errors.New("提醒需要已确认的待办和未来的 --due 到期时间")
	}
	return nil
}

// The gateway owns an in-memory store while running. Never patch its file
// behind its back, nor invoke the PID helper that may delete stale files.
func checkGatewayStopped() error {
	_, err := os.Lstat(filepath.Join(internal.GetPicoclawHome(), ".picoclaw.pid"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("检测到网关 PID 文件。请先停止网关，修改提醒后再手动启动")
}

func readCronFile(path string) ([]byte, error) {
	for _, name := range []string{filepath.Dir(path), path} {
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (name == path && !info.Mode().IsRegular()) ||
			(name != path && !info.IsDir()) {
			return nil, errors.New("拒绝读写链接或非常规 Cron 文件")
		}
	}
	return os.ReadFile(path)
}

func readCron(path string) (cron.CronStore, []byte, error) {
	raw, err := readCronFile(path)
	if raw == nil || err != nil {
		return cron.CronStore{Version: 1}, nil, err
	}
	var store cron.CronStore
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !json.Valid(raw) || d.Decode(&store) != nil || store.Version != 1 {
		return store, nil, errors.New("无法安全更新现有 Cron 文件，请检查格式和版本")
	}
	return store, raw, nil
}

// AddJob first writes an agent_turn. Instead, persist the typed CronStore
// once with the restricted kind from the very first write.
func writeCron(path string, raw []byte, store cron.CronStore) error {
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	if err = checkGatewayStopped(); err != nil {
		return err
	}
	current, err := readCronFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, current) {
		return errors.New("Cron 文件已被其他进程修改，请重试")
	}
	return fileutil.WriteFileAtomic(path, data, 0600)
}

func findReminder(jobs []cron.CronJob, id string) (int, error) {
	found := -1
	for i, j := range jobs {
		if j.ID != id {
			continue
		}
		if found >= 0 || j.Payload.Kind != tools.MemoryReminderKind {
			return -1, errors.New("Cron 任务 ID 冲突，请检查已有计划")
		}
		found = i
	}
	return found, nil
}

func (o reminderOptions) change(s cognitive.Scope, x cognitive.Item, remove bool, mutate func() (cognitive.Item, error)) (cognitive.Item, error) {
	if o.requested {
		if err := o.validate(s, x); err != nil {
			return cognitive.Item{}, err
		}
	}
	path := filepath.Join(s.Workspace, "cron", "jobs.json")
	store, raw, err := readCron(path)
	if err != nil {
		return cognitive.Item{}, err
	}
	if !o.requested {
		i, err := findReminder(store.Jobs, reminderID(s, x.ID))
		if err != nil {
			return cognitive.Item{}, err
		}
		if i < 0 {
			if mutate != nil {
				return mutate()
			}
			return x, nil
		}
	}
	if err = checkGatewayStopped(); err != nil {
		return cognitive.Item{}, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return cognitive.Item{}, err
	}
	lock, err := os.OpenFile(path+".memory.lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return cognitive.Item{}, fmt.Errorf("无法取得 Cron 写锁: %w", err)
	}
	defer func() { _ = lock.Close(); _ = os.Remove(lock.Name()) }()
	if mutate != nil {
		x, err = mutate()
		if err != nil {
			return cognitive.Item{}, err
		}
	}
	err = o.sync(s, x, remove, &store)
	if err == nil {
		err = writeCron(path, raw, store)
	}
	if err != nil && mutate != nil {
		return cognitive.Item{}, fmt.Errorf("记忆 %s 已保存，提醒未同步，请核对并重试: %w", x.ID, err)
	}
	return x, err
}

func (o reminderOptions) sync(s cognitive.Scope, x cognitive.Item, remove bool, store *cron.CronStore) error {
	id := reminderID(s, x.ID)
	i, err := findReminder(store.Jobs, id)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	at := x.DueAt.UnixMilli()
	if remove || x.Status != "active" || !x.Confirmed || x.Inferred || x.DueAt.IsZero() || at <= now {
		if o.requested {
			return errors.New("待办已失效，请重新检查到期时间")
		}
		if i >= 0 {
			store.Jobs = append(store.Jobs[:i], store.Jobs[i+1:]...)
		}
		return nil
	}
	enabled, created := true, now
	if i >= 0 {
		old := store.Jobs[i]
		created = old.CreatedAtMS
		if !o.requested {
			o.channel, o.recipient = old.Payload.Channel, old.Payload.To
			enabled = old.Enabled
			if !tools.ValidMemoryReminderTarget(o.channel, o.recipient) {
				return errors.New("原提醒地址无效，请明确重新授权或撤销提醒")
			}
		}
	} else if !o.requested {
		return nil
	}
	job := cron.CronJob{
		ID: id, Name: "待办提醒", Enabled: enabled,
		Schedule:    cron.CronSchedule{Kind: "at", AtMS: &at},
		Payload:     cron.CronPayload{Kind: tools.MemoryReminderKind, Channel: o.channel, To: o.recipient},
		CreatedAtMS: created, UpdatedAtMS: now, DeleteAfterRun: true,
	}
	if enabled {
		job.State.NextRunAtMS = &at
	}
	if i < 0 {
		store.Jobs = append(store.Jobs, job)
	} else {
		store.Jobs[i] = job
	}
	return nil
}
