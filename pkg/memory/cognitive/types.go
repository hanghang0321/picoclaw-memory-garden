// Package cognitive coordinates scoped memory. It does not import agent,
// providers or tools. Identity and authorization belong to the trusted caller.
package cognitive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrScope     = errors.New("memory: missing or disabled identity")
	ErrSensitive = errors.New("memory: private content is not authorized")
	ErrDeleted   = errors.New("memory: source was forgotten")
	ErrInvalid   = errors.New("memory: invalid request")
	ErrNotFound  = errors.New("memory: not found")
)

// Scope is assembled from authenticated transport metadata, never model arguments.
// Session is a provenance field. Set Query.Session for a session-only read.
type Scope struct {
	Workspace, Agent, User, Group, Session string
	Sensitive, Temporary, Disabled         bool
}

func (s Scope) key() (string, error) {
	if s.Temporary || s.Disabled || strings.TrimSpace(s.Workspace) == "" || strings.TrimSpace(s.User) == "" || strings.TrimSpace(s.Agent) == "" {
		return "", ErrScope
	}
	b, _ := json.Marshal([4]string{s.Workspace, s.Agent, s.User, s.Group})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

const (
	Recent      = "recent"
	Semantic    = "semantic"
	Episodic    = "episodic"
	Emotional   = "emotional"
	Relational  = "relational"
	Procedural  = "procedural"
	Prospective = "prospective"
	Core        = "core"
)

type Item struct {
	ID             string    `json:"id,omitzero"`
	Type           string    `json:"type,omitzero"`
	Content        string    `json:"content,omitzero"`
	Subject        string    `json:"subject,omitzero"`
	Session        string    `json:"session,omitzero"`
	Sources        []string  `json:"sources,omitzero"`
	Entities       []string  `json:"entities,omitzero"`
	Related        []string  `json:"related,omitzero"`
	Keywords       []string  `json:"keywords,omitzero"`
	Participants   []string  `json:"participants,omitzero"`
	Location       string    `json:"location,omitzero"`
	Emotion        string    `json:"emotion,omitzero"`
	Valence        float64   `json:"valence,omitzero"`
	Arousal        float64   `json:"arousal,omitzero"`
	Intensity      float64   `json:"intensity,omitzero"`
	Trigger        string    `json:"trigger,omitzero"`
	Feedback       string    `json:"feedback,omitzero"`
	Inferred       bool      `json:"inferred,omitzero"`
	Applicability  string    `json:"applicability,omitzero"`
	Importance     float64   `json:"importance,omitzero"`
	Confidence     float64   `json:"confidence,omitzero"`
	Sensitivity    string    `json:"sensitivity,omitzero"`
	Confirmed      bool      `json:"confirmed,omitzero"`
	Pinned         bool      `json:"pinned,omitzero"`
	Status         string    `json:"status,omitzero"`
	Supersedes     string    `json:"supersedes,omitzero"`
	Change         string    `json:"change,omitzero"`
	Version        int       `json:"version,omitzero"`
	Reinforcements int       `json:"reinforcements,omitzero"`
	Recalls        int       `json:"recalls,omitzero"`
	CreatedAt      time.Time `json:"created_at,omitzero"`
	UpdatedAt      time.Time `json:"updated_at,omitzero"`
	EventTime      time.Time `json:"event_time,omitzero"`
	ExpiresAt      time.Time `json:"expires_at,omitzero"`
	DueAt          time.Time `json:"due_at,omitzero"`
	ValidUntil     time.Time `json:"valid_until,omitzero"`
	LastAccess     time.Time `json:"last_access,omitzero"`
	Vector         []float32 `json:"vector,omitzero"`
	Score          float64   `json:"score,omitzero"`
}

type Query struct {
	Vector                                                          []float32
	Text, Type, Subject, Entity, Location, Related, Session, Status string
	From, To                                                        time.Time
	Limit, Offset, Budget                                           int
	MinScore                                                        float64
}

type TurnEraser interface {
	EraseTurn(ctx context.Context, session, hash string, at time.Time) error
}

type Manager struct {
	background   bool
	workerErr    error
	eraser       TurnEraser
	embedMu      sync.RWMutex
	embedder     EmbeddingProvider
	db           *sql.DB
	life         context.Context
	pending      chan Turn
	active       map[string]*volatile
	awake        chan struct{}
	last         time.Time
	workerCancel context.CancelFunc
	cfg          Config
	mu           sync.Mutex
	cancel       context.CancelFunc
	wg           sync.WaitGroup
}
