package cognitive

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

func TestArchiveSnapshot(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	x := saveFixture(t, m, s, Item{Type: Semantic, Content: "喜欢山茶花", Sources: []string{"message-a"}, Vector: []float32{1, 0}})
	y := saveFixture(t, m, s, Item{Type: Episodic, Content: "看花展", Related: []string{x.ID}, Sources: []string{"memory:" + x.ID}})
	x, err := m.Pin(ctx, s, x.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	privileged := s
	privileged.Sensitive = true
	saveFixture(t, m, privileged, Item{Type: Emotional, Content: "未授权的敏感感受"})
	other := s
	other.User = "someone-else"
	saveFixture(t, m, other, Item{Type: Core, Content: "另一个人的记忆"})
	var b bytes.Buffer
	if err = m.Export(ctx, s, &b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b.Bytes(), []byte(x.Content)) || bytes.Contains(b.Bytes(), []byte("另一个人")) || bytes.Contains(b.Bytes(), []byte("未授权")) {
		t.Fatal("scope leak")
	}
	restored, _ := storageFixture(t)
	if _, err = restored.Import(ctx, other, bytes.NewReader(b.Bytes())); !errors.Is(err, ErrScope) {
		t.Fatal(err)
	}
	if _, err = restored.Import(ctx, s, bytes.NewReader(b.Bytes()[:b.Len()-7])); err == nil {
		t.Fatal("accepted truncated snapshot")
	}
	if n, e := restored.Count(ctx, s); e != nil || n != 0 {
		t.Fatal("partial restore", n, e)
	}
	if n, e := restored.Import(ctx, s, bytes.NewReader(b.Bytes())); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	if n, e := restored.Import(ctx, s, bytes.NewReader(b.Bytes())); e != nil || n != 0 {
		t.Fatal("reimport", n, e)
	}
	if versions, e := restored.Versions(ctx, s, x.ID); e != nil || len(versions) != 2 || !versions[0].Pinned || versions[1].Pinned {
		t.Fatal(versions, e)
	}
	if ys, e := restored.List(ctx, s, Query{Related: x.ID}); e != nil || len(ys) != 1 || ys[0].ID != y.ID {
		t.Fatal(ys, e)
	}
	if xs, e := restored.candidates(ctx, s, Query{Text: "山茶花", Vector: x.Vector}); e != nil || len(xs) != 1 || !slices.Equal(xs[0].Vector, x.Vector) {
		t.Fatal(xs, e)
	}
	if err = restored.Forget(ctx, s, x.ID); err != nil {
		t.Fatal(err)
	}
	if n, e := restored.Import(ctx, s, bytes.NewReader(b.Bytes())); e != nil || n != 0 {
		t.Fatal("old backup resurrected deleted data", n, e)
	}
	var newer bytes.Buffer
	if err = restored.Export(ctx, s, &newer); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(newer.Bytes(), []byte(x.Content)) || bytes.Contains(newer.Bytes(), []byte("message-a")) {
		t.Fatal("content in tombstone")
	}
	fresh, _ := storageFixture(t)
	if n, e := fresh.Import(ctx, s, &newer); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if n, e := fresh.Import(ctx, s, &b); e != nil || n != 0 {
		t.Fatal("missing propagated erasure", n, e)
	}
	if blocked, e := fresh.blocked(ctx, s, "message-a"); e != nil || !blocked {
		t.Fatal(blocked, e)
	}
}

func TestArchiveEncrypted(t *testing.T) {
	m, s := storageFixture(t)
	ctx := t.Context()
	x := saveFixture(t, m, s, Item{Type: Semantic, Content: "喜欢吃小馄饨"})
	const pass = "synthetic archive test passphrase"
	var buf bytes.Buffer
	if err := m.ExportEncrypted(ctx, s, &buf, pass); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(buf.Bytes(), []byte(x.Content)) || bytes.Contains(buf.Bytes(), []byte(pass)) {
		t.Fatal("plaintext in encrypted archive")
	}
	dest, _ := storageFixture(t)
	if _, err := dest.ImportEncrypted(ctx, s, bytes.NewReader(buf.Bytes()), "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}
	altered := bytes.Clone(buf.Bytes())
	altered[len(altered)-10] ^= 1
	if _, err := dest.ImportEncrypted(ctx, s, bytes.NewReader(altered), pass); err == nil {
		t.Fatal("tampering accepted")
	}
	if n, e := dest.Count(ctx, s); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if n, e := dest.ImportEncrypted(ctx, s, &buf, pass); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if restored, e := dest.Get(ctx, s, x.ID); e != nil || restored.Content != x.Content {
		t.Fatal(restored, e)
	}
}
