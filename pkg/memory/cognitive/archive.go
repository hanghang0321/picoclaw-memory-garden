package cognitive

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Archives are JSON Lines in a single SQLite read snapshot. The checksum
// detects incomplete writes. Only encrypted archives authenticate the sender.
type archiveLine struct {
	Kind   string `json:"kind"`
	Format int    `json:"format,omitempty"`
	Scope  string `json:"scope,omitempty"`
	Digest string `json:"digest,omitempty"`
	Item   *Item  `json:"item,omitempty"`
}

const encryptedPrefix = "picoclaw-memory-1:"
const archiveMaxLine = 2 << 20

func archiveCipher(password string, salt []byte) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Each export has an independent, random 128-bit salt and key. Numbering the
// records also detects reordering, splicing, duplication and dropped records.
func recordNonce(index uint64) []byte {
	var b [12]byte
	binary.BigEndian.PutUint64(b[4:], index)
	return b[:]
}

func (m *Manager) Export(ctx context.Context, s Scope, w io.Writer) error {
	return m.exportArchive(ctx, s, w, "")
}

func (m *Manager) ExportEncrypted(ctx context.Context, s Scope, w io.Writer, passphrase string) error {
	if passphrase == "" {
		return ErrInvalid
	}
	return m.exportArchive(ctx, s, w, passphrase)
}

func (m *Manager) exportArchive(ctx context.Context, s Scope, w io.Writer, password string) error {
	if m.cfg.Temporary {
		return ErrScope
	}
	key, err := s.key()
	if err != nil {
		return err
	}
	if w == nil {
		return ErrInvalid
	}
	bw := bufio.NewWriterSize(w, 32768)
	var aead cipher.AEAD
	if password != "" {
		var salt [16]byte
		if _, err = rand.Read(salt[:]); err != nil {
			return err
		}
		if aead, err = archiveCipher(password, salt[:]); err != nil {
			return err
		}
		if _, err = fmt.Fprintln(bw, encryptedPrefix+hex.EncodeToString(salt[:])); err != nil {
			return err
		}
	}
	var seq uint64
	checksum := sha256.New()
	emit := func(line archiveLine) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := json.Marshal(line)
		if err != nil {
			return err
		}
		if line.Kind != "end" {
			checksum.Write(data)
			checksum.Write([]byte{'\n'})
		}
		if aead != nil {
			sealed := aead.Seal(nil, recordNonce(seq), data, nil)
			data = base64.RawStdEncoding.AppendEncode(nil, sealed)
		}
		if len(data) >= archiveMaxLine {
			return ErrInvalid
		}
		seq++
		if _, err = bw.Write(data); err != nil {
			return err
		}
		return bw.WriteByte('\n')
	}
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = emit(archiveLine{Kind: "header", Format: 1, Scope: key}); err != nil {
		return err
	}
	where, args := m.visible(s, key)
	queries := []struct{ kind, query string }{
		{"tombstone", "SELECT digest FROM memory_tombstones WHERE scope=? ORDER BY digest"},
		{"item", "SELECT " + itemColumns + " FROM memories m WHERE " + where + " ORDER BY m.rowid"},
		{"version", `SELECT v.body FROM memory_versions v JOIN memories m ON m.rowid=v.owner WHERE ` + where + " ORDER BY v.owner,v.version"},
	}
	for _, q := range queries {
		rows, e := tx.QueryContext(ctx, q.query, args...)
		if e != nil {
			return e
		}
		for rows.Next() {
			line := archiveLine{Kind: q.kind}
			switch q.kind {
			case "tombstone":
				var digest []byte
				err = rows.Scan(&digest)
				line.Digest = hex.EncodeToString(digest)
			case "item":
				var x Item
				x, err = scanMemory(rows)
				line.Item = &x
			case "version":
				var b []byte
				if err = rows.Scan(&b); err == nil {
					err = json.Unmarshal(b, &line.Item)
				}
			}
			if err == nil {
				err = emit(line)
			}
			if err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = emit(archiveLine{Kind: "end", Digest: hex.EncodeToString(checksum.Sum(nil))}); err != nil {
		return err
	}
	return bw.Flush()
}

// Import restores missing records in the same identity partition. It never
// overwrites newer local edits and never resurrects a locally erased source.
func (m *Manager) Import(ctx context.Context, s Scope, r io.Reader) (int, error) {
	return m.importArchive(ctx, s, r, "")
}

func (m *Manager) ImportEncrypted(ctx context.Context, s Scope, r io.Reader, passphrase string) (int, error) {
	if passphrase == "" {
		return 0, ErrInvalid
	}
	return m.importArchive(ctx, s, r, passphrase)
}

func (m *Manager) importArchive(ctx context.Context, s Scope, r io.Reader, password string) (int, error) {
	if m.cfg.Temporary {
		return 0, ErrScope
	}
	key, err := s.key()
	if err != nil {
		return 0, err
	}
	if r == nil {
		return 0, ErrInvalid
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 32768), archiveMaxLine)
	var aead cipher.AEAD
	if password != "" {
		if !scanner.Scan() {
			return 0, ErrInvalid
		}
		h, ok := strings.CutPrefix(scanner.Text(), encryptedPrefix)
		salt, e := hex.DecodeString(h)
		if !ok || e != nil || len(salt) != 16 {
			return 0, ErrInvalid
		}
		if aead, err = archiveCipher(password, salt); err != nil {
			return 0, err
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// TEMP and transactional: both success and rollback release the state.
	if _, err = tx.ExecContext(ctx, "CREATE TEMP TABLE restoring(id TEXT PRIMARY KEY,owner INTEGER,version INTEGER) WITHOUT ROWID"); err != nil {
		return 0, err
	}
	checksum := sha256.New()
	var seq uint64
	imported := 0
	done := false
	stage := "header"
	for scanner.Scan() {
		if err = ctx.Err(); err != nil {
			return 0, err
		}
		if done {
			return 0, ErrInvalid
		}
		data := scanner.Bytes()
		if aead != nil {
			b, e := base64.RawStdEncoding.DecodeString(string(data))
			if e != nil {
				return 0, ErrInvalid
			}
			data, e = aead.Open(nil, recordNonce(seq), b, nil)
			if e != nil {
				return 0, errors.New("memory: archive authentication failed")
			}
		}
		var line archiveLine
		if json.Unmarshal(data, &line) != nil {
			return 0, ErrInvalid
		}
		if line.Kind != "end" {
			checksum.Write(data)
			checksum.Write([]byte{'\n'})
		}
		if seq == 0 && line.Kind != "header" {
			return 0, ErrInvalid
		}
		seq++
		switch line.Kind {
		case "header":
			if seq != 1 || line.Format != 1 {
				return 0, ErrInvalid
			}
			if line.Scope != key {
				return 0, ErrScope
			}
			stage = "tombstone"
		case "tombstone":
			hash, e := hex.DecodeString(line.Digest)
			if stage != "tombstone" || len(hash) != sha256.Size || e != nil {
				return 0, ErrInvalid
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO memory_tombstones VALUES(?,?)", key, hash); err != nil {
				return 0, err
			}
		case "item", "version":
			if stage == "version" && line.Kind == "item" {
				return 0, ErrInvalid
			}
			stage = line.Kind
			if line.Item == nil {
				return 0, ErrInvalid
			}
			ok, e := m.restoreRecord(ctx, tx, s, key, *line.Item, line.Kind == "version")
			if e != nil {
				return 0, e
			}
			if ok {
				imported++
			}
		case "end":
			if line.Digest != hex.EncodeToString(checksum.Sum(nil)) {
				return 0, ErrInvalid
			}
			done = true
		default:
			return 0, ErrInvalid
		}
	}
	if err = scanner.Err(); err != nil {
		return 0, err
	}
	if !done {
		return 0, ErrInvalid
	}
	if _, err = tx.ExecContext(ctx, "DROP TABLE temp.restoring"); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return imported, nil
}

func (m *Manager) restoreRecord(ctx context.Context, tx *sql.Tx, s Scope, key string, x Item, historical bool) (bool, error) {
	if x.ID == "" || x.Version < 1 || x.Status == "" || x.CreatedAt.IsZero() || x.EventTime.IsZero() {
		return false, ErrInvalid
	}
	if err := m.validateItem(s, x); err != nil {
		return false, err
	}
	for _, source := range append(x.Sources, "memory:"+x.ID) {
		if strings.HasPrefix(source, "memory:") {
			if blocked, err := isBlocked(ctx, tx, key, derivationKey(x, source)); err != nil || blocked {
				return false, err
			}
		}
		blocked, err := isBlocked(ctx, tx, key, source)
		if err != nil || blocked {
			return false, err
		}
	}
	if historical {
		var owner int64
		var current int
		err := tx.QueryRowContext(ctx, "SELECT owner,version FROM temp.restoring WHERE id=?", x.ID).Scan(&owner, &current)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if x.Version >= current {
			return false, ErrInvalid
		}
		if err = versionTx(ctx, tx, key, x); err != nil {
			return false, err
		}
		return false, indexSources(ctx, tx, key, owner, x.Sources)
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM memories WHERE scope=? AND id=?)", key, x.ID).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	if err := put(ctx, tx, key, x); err != nil {
		return false, err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO temp.restoring SELECT id,rowid,version FROM memories WHERE scope=? AND id=?`, key, x.ID)
	return true, err
}
