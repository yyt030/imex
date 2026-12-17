// Package catalog captures a database's object inventory as a portable,
// offline snapshot and compares two snapshots to surface what changed between
// them. It is the producer/consumer pair used for database version upgrades:
//   - `catalog snapshot` dials one database and writes a JSONL snapshot;
//   - `compare catalog` reads two snapshots as files and reports added,
//     removed, definition-drifted and attribute-changed objects.
//
// The snapshot deliberately records what the server reports verbatim where it
// can: object definitions come from the same `show.Run` path `imex show` uses,
// and attributes come from the same `list` metadata queries `imex list` uses.
// Both are re-used rather than re-implemented, so a snapshot cannot disagree
// with the two commands it is built from.
package catalog

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/pkg/errors"
)

// Meta is the snapshot header: one JSON object on the first line describing the
// capture. It records the engine and the default schema so a reader knows what
// produced the file, but neither field participates in comparison — a snapshot
// is compared against another taken on the same server after an upgrade.
type Meta struct {
	Engine string `json:"engine"`
	Schema string `json:"schema,omitempty"`
	// Source is a free-form label (host/database or an operator note); advisory.
	Source string `json:"source,omitempty"`
	// Kinds lists the object kinds captured, in stable order.
	Kinds []string `json:"kinds"`
}

// Object is one line of a snapshot after the header: a single schema object
// with its attributes and its server definition.
type Object struct {
	Kind       string            `json:"kind"`
	Schema     string            `json:"schema,omitempty"`
	Name       string            `json:"name"`
	Attrs      map[string]string `json:"attrs,omitempty"`
	Definition string            `json:"definition,omitempty"`
	DefSHA256  string            `json:"def_sha256,omitempty"`
}

// Key is the identity of an object within and across snapshots. Definitions
// and attributes are compared only between objects with the same key.
func (o Object) Key() string {
	return o.Kind + "\x00" + o.Schema + "\x00" + o.Name
}

// Snapshot is the in-memory form of one catalog file.
type Snapshot struct {
	Meta    Meta
	Objects []Object
}

// DefHash returns the sha256 of a definition's exact bytes.
func DefHash(definition string) string {
	sum := sha256.Sum256([]byte(definition))
	return hex.EncodeToString(sum[:])
}

// Write writes a snapshot as JSONL: the Meta header first, then one object per
// line in sorted key order so two captures of an unchanged database are
// byte-for-byte identical. Objects are sorted by Key which embeds kind/schema/
// name with NUL separators — stable and independent of map iteration.
func Write(path string, snap *Snapshot) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := WriteTo(f, snap); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// WriteTo serialises a snapshot as JSONL to any writer. The command layer uses
// it to write through the shared result sink (which decides stdout vs --output
// and enforces --no-overwrite), while library callers can write to a file.
func WriteTo(dst io.Writer, snap *Snapshot) error {
	w := bufio.NewWriter(dst)
	if err := writeLine(w, struct {
		Type string `json:"type"`
		Meta Meta   `json:"meta"`
	}{Type: "meta", Meta: snap.Meta}); err != nil {
		return err
	}
	objs := append([]Object(nil), snap.Objects...)
	sort.Slice(objs, func(i, j int) bool { return objs[i].Key() < objs[j].Key() })
	for _, o := range objs {
		o.DefSHA256 = DefHash(o.Definition)
		if err := writeLine(w, struct {
			Type   string `json:"type"`
			Object Object `json:"object"`
		}{Type: "object", Object: o}); err != nil {
			return err
		}
	}
	return w.Flush()
}

func writeLine(w *bufio.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	return w.WriteByte('\n')
}

// Read loads a snapshot JSONL written by Write. It accepts unknown "type" lines
// by ignoring them so a future producer can add record kinds without breaking
// an older consumer. A file with no meta line is still readable (Meta zero),
// which keeps hand-written snapshots useful in tests.
func Read(path string) (*Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	snap := &Snapshot{}
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var env struct {
			Type   string  `json:"type"`
			Meta   Meta    `json:"meta"`
			Object *Object `json:"object"`
		}
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			return nil, errors.Wrapf(err, "snapshot %s line %d", path, lineNo)
		}
		switch env.Type {
		case "meta":
			snap.Meta = env.Meta
		case "object":
			if env.Object != nil {
				snap.Objects = append(snap.Objects, *env.Object)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, errors.Wrapf(err, "reading snapshot %s", path)
	}
	sort.Slice(snap.Objects, func(i, j int) bool { return snap.Objects[i].Key() < snap.Objects[j].Key() })
	return snap, nil
}
