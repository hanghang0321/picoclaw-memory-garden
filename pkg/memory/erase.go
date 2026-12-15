package memory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

// An erase changes two files. During a crash the old meta and new JSONL
// may coexist. Only apply the new skip/count to the exact replacement file.
type eraseCheckpoint struct {
	Hash  string `json:"hash"`
	Skip  int    `json:"skip"`
	Count int    `json:"count"`
}

func (s *JSONLStore) recoverErasure(key string, meta *SessionMeta) error {
	f, err := os.Open(s.jsonlPath(key))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) == meta.PendingErase.Hash {
		meta.Skip, meta.Count = meta.PendingErase.Skip, meta.PendingErase.Count
	}
	meta.PendingErase = nil
	return nil
}

func eraseHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// EraseTurn removes one exact user message and the assistant/tool exchange
// it started. Both the timestamp and the digest of the original content must
// match. A repeated phrase, a filename collision or a malformed file must
// never cause an unrelated turn to be dropped.
func (s *JSONLStore) EraseTurn(ctx context.Context, key, hash string, at time.Time) error {
	b, err := hex.DecodeString(hash)
	if err != nil || len(b) != sha256.Size || at.IsZero() || strings.TrimSpace(key) == "" {
		return errors.New("memory: invalid turn locator")
	}
	lock := s.sessionLock(key)
	lock.Lock()
	defer lock.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	for _, path := range []string{s.jsonlPath(key), s.metaPath(key)} {
		info, e := os.Lstat(path)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil && !info.Mode().IsRegular() {
			return errors.New("memory: unexpected session file type")
		}
	}
	meta, err := s.readMeta(key)
	if err != nil {
		return err
	}
	if meta.Key != key {
		return errors.New("memory: session metadata key mismatch")
	}
	f, err := os.Open(s.jsonlPath(key))
	if os.IsNotExist(err) {
		if meta.Summary == "" {
			return nil
		}
		meta.Summary = ""
		return s.writeMeta(key, meta)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, maxLineSize)
	var kept bytes.Buffer
	calls := map[string]bool{}
	var first time.Time
	var total, count, skip int
	var drop, matched bool
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return err
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		total++
		var msg struct {
			Role      string    `json:"role"`
			Content   string    `json:"content"`
			CreatedAt time.Time `json:"created_at"`
			ToolCalls []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
			ToolCallID string `json:"tool_call_id"`
		}
		if json.Unmarshal(line, &msg) != nil || msg.Role == "" {
			return errors.New("memory: cannot safely erase a malformed session")
		}
		switch msg.Role {
		case "user":
			if first.IsZero() {
				first = msg.CreatedAt
			}
			drop = msg.CreatedAt.Equal(at) && eraseHash([]byte(msg.Content)) == hash
			if drop && matched {
				return errors.New("memory: ambiguous turn locator")
			}
			matched = matched || drop
		case "system":
			drop = false
		case "assistant":
			if drop {
				for _, call := range msg.ToolCalls {
					if call.ID != "" {
						calls[call.ID] = true
					}
				}
			}
		case "tool":
			if calls[msg.ToolCallID] {
				delete(calls, msg.ToolCallID)
				continue
			}
		}
		if drop {
			continue
		}
		count++
		if total <= meta.Skip {
			skip++
		}
		kept.Write(line)
		kept.WriteByte('\n')
	}
	if err = scanner.Err(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if !matched {
		// The original may have been compacted into the summary already.
		if meta.Summary != "" && (first.IsZero() || at.Before(first)) {
			meta.Summary = ""
			return s.writeMeta(key, meta)
		}
		return nil
	}
	meta.Summary = ""
	meta.UpdatedAt = time.Now()
	meta.PendingErase = &eraseCheckpoint{Hash: eraseHash(kept.Bytes()), Count: count, Skip: skip}
	if err = s.writeMeta(key, meta); err != nil {
		return err
	}
	if err = fileutil.WriteFileAtomic(s.jsonlPath(key), kept.Bytes(), 0o600); err != nil {
		return err
	}
	meta.PendingErase = nil
	meta.Count, meta.Skip = count, skip
	return s.writeMeta(key, meta)
}
