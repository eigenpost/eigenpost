package adminapp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/adminapi"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tink-crypto/tink-go/v2/keyset"
)

// keyManager shows both keysets' keys and rotates them while the server runs.
type keyManager struct {
	keys   app.Keyrings
	pool   *pgxpool.Pool
	logger *slog.Logger
	// jobs ends with the server, and a rotation with it; a later rotation
	// picks up where it stopped.
	jobs context.Context

	// pass seals every stored secret with the primary key once; nil means
	// keysRotate against the pool. Tests stand in their own.
	pass func(ctx context.Context) error

	mu        sync.Mutex
	resealing bool
	// failed holds that the last pass stopped before finishing, so the page
	// can say so after the log line has scrolled away. A new rotation clears it.
	failed bool
	// again asks the running rotation to go round once more, for a key added
	// while it ran.
	again bool
}

// record notes when each key was first seen: the keyset keeps no dates.
func (k *keyManager) record(ctx context.Context) error {
	for _, f := range k.keys.Files() {
		for _, id := range keysetIDs(f.Handle()) {
			if _, err := k.pool.Exec(ctx, `INSERT INTO keyset_keys (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, int64(id)); err != nil {
				return fmt.Errorf("keys: record: %w", err)
			}
		}
	}
	return nil
}

func keysetIDs(h *keyset.Handle) []uint32 {
	var out []uint32
	for i := range h.Len() {
		if e, err := h.Entry(i); err == nil {
			out = append(out, e.KeyID())
		}
	}
	return out
}

// List implements adminapi.KeysAdmin: the webmail's keys, then
// the admin's, each oldest first.
func (k *keyManager) List(ctx context.Context) ([]adminapi.KeyInfo, error) {
	if err := k.record(ctx); err != nil {
		return nil, err
	}
	rows, err := k.pool.Query(ctx, `SELECT id, created_at FROM keyset_keys`)
	if err != nil {
		return nil, fmt.Errorf("keys: list: %w", err)
	}
	created := map[uint32]time.Time{}
	var id int64
	var at time.Time
	if _, err := pgx.ForEachRow(rows, []any{&id, &at}, func() error {
		created[uint32(id)] = at
		return nil
	}); err != nil {
		return nil, fmt.Errorf("keys: list: %w", err)
	}
	out := []adminapi.KeyInfo{}
	for i, f := range k.keys.Files() {
		for _, id := range keysetIDs(f.Handle()) {
			out = append(out, adminapi.KeyInfo{ID: secrets.FormatKeyID(id), CreatedAt: created[id], Active: id == f.PrimaryID(), Admin: i == 1})
		}
	}
	return out, nil
}

// Resealing implements adminapi.KeysAdmin.
func (k *keyManager) Resealing() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.resealing
}

// ResealFailed reports whether the last resealing pass stopped before
// finishing, leaving some secrets sealed with an older key.
func (k *keyManager) ResealFailed() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.failed
}

// Rotate implements adminapi.KeysAdmin: a new primary key in each keyset file and
// in use at once, then every stored secret sealed with them in the background.
// The files are read afresh, so a key added with `keys add` meanwhile stays.
// It returns the webmail's new key's id.
func (k *keyManager) Rotate(ctx context.Context) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var ids []string
	for _, f := range k.keys.Files() {
		id, next, err := addKey(f.Path)
		if err != nil {
			return "", fmt.Errorf("keys: %w", err)
		}
		if err := f.Replace(next); err != nil {
			return "", err
		}
		ids = append(ids, secrets.FormatKeyID(id))
	}
	if err := k.record(ctx); err != nil {
		k.logger.Warn("keys: the new key's date wasn't kept", "error", err)
	}
	k.logger.Info("keys: new primary keys; resealing stored secrets", "primary", ids)
	k.startResealLocked()
	return ids[0], nil
}

// startResealLocked clears an earlier failure and starts a pass, or asks the
// running one to go round again. k.mu must be held.
func (k *keyManager) startResealLocked() {
	k.failed = false
	if k.resealing {
		k.again = true
		return
	}
	k.resealing = true
	go k.reseal()
}

// runPass runs one resealing pass, logging what it reports.
func (k *keyManager) runPass() error {
	if k.pass != nil {
		return k.pass(k.jobs)
	}
	var out bytes.Buffer
	err := keysRotate(k.jobs, k.pool, k.keys, rotateBatch, &out, nil)
	scanner := bufio.NewScanner(&out)
	for scanner.Scan() {
		k.logger.Info("keys: " + scanner.Text())
	}
	return err
}

// reseal seals every stored secret with the primary key, as `keys rotate`
// does, until no rotation asks for another round.
func (k *keyManager) reseal() {
	for {
		err := k.runPass()
		if err != nil {
			k.logger.Error("keys: resealing stopped; rotate again to finish", "error", err)
		}
		k.mu.Lock()
		if err == nil && k.again {
			k.again = false
			k.mu.Unlock()
			continue
		}
		k.resealing, k.again = false, false
		k.failed = err != nil
		k.mu.Unlock()
		return
	}
}
