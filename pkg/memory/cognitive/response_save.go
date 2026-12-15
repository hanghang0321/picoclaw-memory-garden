package cognitive

import (
	"context"
	"strings"
	"time"
)

// SetResponsePreferences is for a deliberate local request, not a model
// proposal. All dimensions in one statement commit or roll back together.
func (m *Manager) SetResponsePreferences(ctx context.Context, t Turn) ([]Item, error) {
	if !m.cfg.Enabled || m.cfg.Temporary || t.Source == "" || Sensitive(t.User) || NoRecord(t.User) {
		return nil, ErrInvalid
	}
	if EmotionSignal(t.User) {
		text, ok := neutralStyle(t.User)
		if !ok {
			return nil, ErrInvalid
		}
		t.User = text
	}
	if t.At.IsZero() {
		t.At = time.Now()
	}
	items, _ := responseRules(t)
	if len(items) == 0 {
		return nil, ErrInvalid
	}
	return m.savePreferences(ctx, t.Scope, items)
}

func (m *Manager) savePreferences(ctx context.Context, s Scope, items []Item) ([]Item, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for i, x := range items {
		if !responseRecord(x) || x.Feedback != "" {
			return nil, ErrInvalid
		}
		if items[i], err = m.saveTx(ctx, tx, s, x); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}

// SaveRequested handles the verbatim span chosen by the agent after consent
// checks. Classify from the user's own message, never a model-supplied subject.
// Otherwise "remember my style" would create a permanent global pin.
func (m *Manager) SaveRequested(ctx context.Context, t Turn, span string) (Item, error) {
	if !m.cfg.Enabled || t.Source == "" || span == "" || !strings.Contains(t.User, span) || !m.permitted(t) || !certain(t.User) || quotedSpeech.MatchString(t.User) {
		return Item{}, ErrInvalid
	}
	if t.At.IsZero() {
		t.At = time.Now()
	}
	if prefs, matched := responseRules(t); matched {
		if len(prefs) == 0 {
			return Item{}, ErrInvalid
		}
		for _, p := range prefs {
			if !strings.Contains(span, p.Content) && !strings.Contains(p.Content, span) {
				return Item{}, ErrInvalid
			}
		}
		items, err := m.savePreferences(ctx, t.Scope, prefs)
		if err != nil {
			return Item{}, err
		}
		return items[0], nil
	}
	for _, x := range m.rules(t) {
		if (x.Type == Prospective || x.Subject == "user.name") && strings.Contains(x.Content, span) {
			return m.Save(ctx, t.Scope, x)
		}
	}
	if anyOf(t.User, "提醒我", "待办", "明天要", "下周要", "记得问我", "约好了") {
		return Item{}, ErrInvalid
	}
	return m.Save(ctx, t.Scope, Item{Type: Core, Content: span, Confirmed: true, Pinned: true, Importance: 1, Confidence: 1, Sources: []string{t.Source}, Session: t.Scope.Session, EventTime: t.At})
}
