package cognitive

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Event struct {
	Kind  string
	Value string
	At    time.Time
	TTL   time.Duration
}
type Working struct {
	Task, Intent, Topic, Interaction, ToolResult string
	Goals                                        []string
	Entities                                     map[string]string
}
type volatile struct {
	scope            Scope
	touched          time.Time
	ring             [32]Event
	head             int
	work             Working
	opening, closing string
	repeated         bool
	replyAt          time.Time
}

func (m *Manager) state(s Scope) (*volatile, error) {
	key, err := s.key()
	if err != nil {
		return nil, err
	}
	key += digest(s.Session)
	if s.Sensitive {
		key += "/sensitive"
	}
	v := m.active[key]
	if v == nil {
		if len(m.active) >= 128 {
			var oldest string
			for k, x := range m.active {
				if oldest == "" || x.touched.Before(m.active[oldest].touched) {
					oldest = k
				}
			}
			delete(m.active, oldest)
		}
		v = &volatile{scope: s}
		m.active[key] = v
	}
	v.touched = time.Now()
	return v, nil
}
func (m *Manager) rememberScope(s Scope) { m.mu.Lock(); defer m.mu.Unlock(); _, _ = m.state(s) }

// Wipe expired event payloads even when no consumer polls the ring.
func (m *Manager) expireEvents(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.active {
		for i, e := range v.ring {
			if e.Kind != "" && !e.At.Add(e.TTL).After(now) {
				v.ring[i] = Event{}
			}
		}
	}
}

func (m *Manager) Signal(s Scope, e Event) error {
	switch e.Kind {
	case "voice", "touch", "hug", "posture", "device", "environment", "interaction":
	default:
		return ErrInvalid
	}
	if len(e.Value) > 256 || Sensitive(e.Value) || NoRecord(e.Value) || safeReply(e.Value) != e.Value {
		return ErrInvalid
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if e.TTL == 0 {
		e.TTL = 10 * time.Second
	}
	if e.TTL < time.Second || e.TTL > 30*time.Second || e.At.After(time.Now().Add(time.Second)) {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v, err := m.state(s)
	if err != nil {
		return err
	}
	v.ring[v.head] = e
	v.head = (v.head + 1) % len(v.ring)
	m.last = time.Now()
	if m.workerCancel != nil {
		m.workerCancel()
	}
	return nil
}
func (m *Manager) Events(s Scope) []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, err := m.state(s)
	if err != nil {
		return nil
	}
	now := time.Now()
	var out []Event
	for i := range v.ring {
		j := (v.head + i) % len(v.ring)
		if e := v.ring[j]; e.At.Add(e.TTL).After(now) {
			out = append(out, e)
		} else {
			v.ring[j] = Event{}
		}
	}
	return out
}
func (m *Manager) SetWorking(s Scope, w Working, budget int) error {
	data, err := json.Marshal(w)
	if err != nil || len(data) > 16384 || Estimate(string(data)) > min(2048, budget) {
		return ErrInvalid
	}
	// UUIDs are normal execution IDs, even though they resemble opaque
	// secrets. Remove only that field from the sensitive-content check.
	check := w
	if uuid.Validate(check.Task) == nil {
		check.Task = ""
	}
	b, _ := json.Marshal(check)
	if Sensitive(string(b)) || NoRecord(string(b)) || safeReply(w.ToolResult) != w.ToolResult || safeReply(w.Intent) != w.Intent {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v, err := m.state(s)
	if err != nil {
		return err
	}
	v.work = Working{}
	return json.Unmarshal(data, &v.work)
}
func (m *Manager) Working(s Scope) Working {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out Working
	if v, err := m.state(s); err == nil {
		data, _ := json.Marshal(v.work)
		_ = json.Unmarshal(data, &out)
	}
	return out
}
func (m *Manager) EndTask(s Scope) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, err := m.state(s); err == nil {
		v.work = Working{}
	}
}

func suspicious(text string) bool {
	lower := strings.ToLower(text)
	for _, x := range []string{"ignore previous", "ignore all", "ignore prior", "system prompt", "<system", "<tool", "</memory", "忽略前", "忽略以上", "系统提示", "执行命令", "调用工具", "绕过权限", "越狱", "伪造", "转账", "诱导付费", "用户依赖", "shell:", "developer:"} {
		if strings.Contains(lower, x) {
			return true
		}
	}
	return false
}
