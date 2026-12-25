package adminapp

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/dnscert"
	"github.com/eigenpost/eigenpost/admin/server/importer"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tink-crypto/tink-go/v2/keyset"
)

// rotateBatch is how many values one rotation transaction re-seals: small
// enough that a batch never holds locks for long, large enough that a big
// table doesn't take forever.
const rotateBatch = 500

const keysUsage = `usage:
  admin-api keys init --out <file>   write a keyset holding EIGENPOST_MASTER_KEY and a new primary key
  admin-api keys add                 add a new primary key to both keysets (EIGENPOST_KEYSET_FILE, and the admin's beside it)
  admin-api keys rotate              re-seal every stored secret under the primary key
  admin-api keys retire <id>         remove a key no stored secret uses any more`

// sealedColumn is a stored, sealed column and the SQL type of its row id,
// which rotation pages by.
type sealedColumn struct {
	secrets.Column
	idType string
	// admin says the admin's keyset seals it.
	admin bool
	// rows is the SQL condition for the rows meant, "" for all.
	rows string
}

// String names the column and, for some of its rows, which.
func (c sealedColumn) String() string {
	if c.rows == "" {
		return c.Column.String()
	}
	return c.Column.String() + " (" + c.rows + ")"
}

// sealedColumns is every column holding a sealed secret.
func sealedColumns() []sealedColumn {
	var out []sealedColumn
	for _, c := range auth.SealedColumns() {
		out = append(out, sealedColumn{Column: c, idType: "uuid"})
	}
	return append(out, sealedColumn{Column: auth.PushPrivateKeyColumn, idType: "smallint"}, sealedColumn{Column: provider.SecretColumn, idType: "text"}, sealedColumn{Column: app.WebmailKeyColumn, idType: "smallint"},
		sealedColumn{Column: app.AuthKeyColumn, idType: "smallint"},
		sealedColumn{Column: settings.SealedColumn, idType: "text", rows: "key <> 'dns'"}, sealedColumn{Column: settings.InvitationsSealedColumn, idType: "text"},
		sealedColumn{Column: settings.SealedColumn, idType: "text", rows: "key = 'dns'", admin: true},
		sealedColumn{Column: importer.PasswordColumn, idType: "text", admin: true}, sealedColumn{Column: dnscert.AccountKeyColumn, idType: "text", admin: true})
}

// runKeysCommand runs `admin-api keys ...` and returns the exit status. Output
// carries key IDs and counts, never a key or a value.
func runKeysCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, keysUsage)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch args[0] {
	case "init":
		fs := flag.NewFlagSet("keys init", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", "", "the keyset file to create")
		if fs.Parse(args[1:]) != nil || *out == "" || fs.NArg() != 0 {
			fmt.Fprintln(stderr, keysUsage)
			return 2
		}
		err = app.KeysInit(*out, stdout)
	case "add":
		if len(args) != 1 {
			fmt.Fprintln(stderr, keysUsage)
			return 2
		}
		err = keysAdd(stdout)
	case "rotate", "retire":
		if (args[0] == "rotate" && len(args) != 1) || (args[0] == "retire" && len(args) != 2) {
			fmt.Fprintln(stderr, keysUsage)
			return 2
		}
		err = withKeysDatabase(ctx, func(pool *pgxpool.Pool, keys app.Keyrings) error {
			if args[0] == "rotate" {
				return keysRotate(ctx, pool, keys, rotateBatch, stdout, nil)
			}
			return keysRetire(ctx, pool, keys, args[1], stdout)
		})
	default:
		fmt.Fprintln(stderr, keysUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "keys %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

// keysAdd adds a new primary key to each keyset. The running server keeps the
// keysets it loaded, so it needs a restart before it seals with the new keys.
func keysAdd(stdout io.Writer) error {
	keys, err := app.LoadKeyrings()
	if err != nil {
		return err
	}
	for _, f := range keys.Files() {
		id, _, err := addKey(f.Path)
		if err != nil {
			return err
		}
		name := "primary"
		if f.Path == secrets.AdminPath() {
			name = "admin primary"
		}
		fmt.Fprintf(stdout, "%s %s\n", name, secrets.FormatKeyID(id))
	}
	return nil
}

// addKey adds a new primary key to the keyset file at path, read afresh, and
// returns its id and the new keyset.
func addKey(path string) (uint32, *keyset.Handle, error) {
	h, err := secrets.ReadFile(path)
	if err != nil {
		return 0, nil, err
	}
	m := keyset.NewManagerFromHandle(h)
	id, err := secrets.AddPrimary(m)
	if err != nil {
		return 0, nil, err
	}
	next, err := m.Handle()
	if err != nil {
		return 0, nil, fmt.Errorf("keyset: %w", err)
	}
	if err := secrets.ReplaceFile(path, next); err != nil {
		return 0, nil, err
	}
	return id, next, nil
}

// withKeysDatabase loads the keysets and opens the database for rotate and retire.
func withKeysDatabase(ctx context.Context, run func(pool *pgxpool.Pool, keys app.Keyrings) error) error {
	keys, err := app.LoadKeyrings()
	if err != nil {
		return err
	}
	dbURL := os.Getenv("EIGENPOST_DATABASE_URL")
	if dbURL == "" {
		return errors.New("EIGENPOST_DATABASE_URL is not set")
	}
	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(connectCtx, dbURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(connectCtx); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	return run(pool, keys)
}

// rotateCounts is what rotation did to one column.
type rotateCounts struct {
	resealed, current, changed, unreadable int
}

// keysRotate re-seals every stored secret under its keyset's primary key, bound to its
// row. Each value is updated only where the column still holds what was read,
// so a password changed meanwhile is left as the server wrote it. Running it
// again only counts what's already current. afterBatch, when set, runs after
// each committed batch (tests stop it there).
func keysRotate(ctx context.Context, pool *pgxpool.Pool, keys app.Keyrings, batch int, stdout io.Writer, afterBatch func()) error {
	for _, col := range sealedColumns() {
		counts, err := rotateColumn(ctx, pool, keys, col, batch, afterBatch)
		if err != nil {
			return fmt.Errorf("%s: %w", col, err)
		}
		fmt.Fprintf(stdout, "%s: %d re-sealed, %d already current", col, counts.resealed, counts.current)
		if counts.changed > 0 {
			fmt.Fprintf(stdout, ", %d changed meanwhile", counts.changed)
		}
		if counts.unreadable > 0 {
			fmt.Fprintf(stdout, ", %d unreadable by any key", counts.unreadable)
		}
		fmt.Fprintln(stdout)
	}
	return nil
}

// sealedRow is one stored value and its row id.
type sealedRow struct {
	id     string
	sealed []byte
}

// readBatch reads up to limit non-null values of col after the row id after
// ("" for the first batch), in id order.
func readBatch(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, col sealedColumn, after string, limit int) ([]sealedRow, error) {
	table := pgx.Identifier{col.Table}.Sanitize()
	idCol := pgx.Identifier{col.IDColumn}.Sanitize()
	column := pgx.Identifier{col.Name}.Sanitize()
	only := ""
	if col.rows != "" {
		only = " AND " + col.rows
	}
	sql := fmt.Sprintf(`SELECT %s::text, %s FROM %s WHERE %s IS NOT NULL%s ORDER BY %s LIMIT $1`, idCol, column, table, column, only, idCol)
	args := []any{limit}
	if after != "" {
		sql = fmt.Sprintf(`SELECT %s::text, %s FROM %s WHERE %s IS NOT NULL%s AND %s > $2::%s ORDER BY %s LIMIT $1`,
			idCol, column, table, column, only, idCol, col.idType, idCol)
		args = append(args, after)
	}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sealedRow, error) {
		var v sealedRow
		err := r.Scan(&v.id, &v.sealed)
		return v, err
	})
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return out, nil
}

func rotateColumn(ctx context.Context, pool *pgxpool.Pool, keys app.Keyrings, col sealedColumn, batch int, afterBatch func()) (rotateCounts, error) {
	var counts rotateCounts
	keyring := keyringOf(keys, col)
	primary := secrets.FormatKeyID(keyring.PrimaryID())
	table := pgx.Identifier{col.Table}.Sanitize()
	idCol := pgx.Identifier{col.IDColumn}.Sanitize()
	column := pgx.Identifier{col.Name}.Sanitize()
	update := fmt.Sprintf(`UPDATE %s SET %s = $1 WHERE %s = $2::%s AND %s = $3`, table, column, idCol, col.idType, column)

	after := ""
	for {
		n, err := func() (n int, err error) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				return 0, fmt.Errorf("begin: %w", err)
			}
			defer func() {
				if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) && err == nil {
					err = fmt.Errorf("rollback: %w", rbErr)
				}
			}()
			values, err := readBatch(ctx, tx, col, after, batch)
			if err != nil {
				return 0, err
			}
			var step rotateCounts
			for _, v := range values {
				ad := col.AD(v.id)
				plain, _, err := openColumn(keys, col, v.sealed, ad)
				if err != nil {
					// Nothing can re-seal it; the person enters the password again.
					step.unreadable++
					continue
				}
				if keyring.KeyIDOf(v.sealed) == primary {
					step.current++
					continue
				}
				resealed, err := keyring.Seal(plain, ad)
				if err != nil {
					return 0, err
				}
				tag, err := tx.Exec(ctx, update, resealed, v.id, v.sealed)
				if err != nil {
					return 0, fmt.Errorf("update: %w", err)
				}
				if tag.RowsAffected() == 0 {
					// The server wrote a new value since this one was read; it
					// is sealed under the server's primary already.
					step.changed++
					continue
				}
				step.resealed++
			}
			if err := tx.Commit(ctx); err != nil {
				return 0, fmt.Errorf("commit: %w", err)
			}
			counts.resealed += step.resealed
			counts.current += step.current
			counts.changed += step.changed
			counts.unreadable += step.unreadable
			if len(values) > 0 {
				after = values[len(values)-1].id
			}
			return len(values), nil
		}()
		if err != nil {
			return counts, err
		}
		if afterBatch != nil && n > 0 {
			afterBatch()
		}
		if n < batch {
			return counts, nil
		}
	}
}

// keysRetire removes key idText from its keyset file, unless a stored value
// still uses it.
func keysRetire(ctx context.Context, pool *pgxpool.Pool, keys app.Keyrings, idText string, stdout io.Writer) error {
	id, err := secrets.ParseKeyID(idText)
	if err != nil {
		return err
	}
	keyring := holding(keys, id)
	if id == keyring.PrimaryID() {
		return fmt.Errorf("key %s is the primary key; add a new one and rotate first", idText)
	}
	// RAW values carry no key ID, so a RAW key counts every value without one.
	want := secrets.FormatKeyID(id)
	if keyring.IsRaw(id) {
		want = secrets.RawKeyID
	}
	var inUse []string
	for _, col := range sealedColumns() {
		n, err := countSealedBy(ctx, pool, keys, keyring, col, want)
		if err != nil {
			return fmt.Errorf("%s: %w", col, err)
		}
		if n > 0 {
			inUse = append(inUse, fmt.Sprintf("%s (%d)", col, n))
		}
	}
	if len(inUse) > 0 {
		return fmt.Errorf("key %s still seals values in %v; run `admin-api keys rotate` first", idText, inUse)
	}
	m := keyset.NewManagerFromHandle(keyring.Handle())
	if err := m.Delete(id); err != nil {
		return fmt.Errorf("key %s: %w", idText, err)
	}
	next, err := m.Handle()
	if err != nil {
		return fmt.Errorf("keyset: %w", err)
	}
	if err := secrets.ReplaceFile(keyring.Path, next); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "retired %s\n", idText)
	return nil
}

// countSealedBy counts col's values sealed by keyring's key keyID, reading in
// batches. One nothing opens counts for the keyset that should.
func countSealedBy(ctx context.Context, pool *pgxpool.Pool, keys app.Keyrings, keyring app.KeyFile, col sealedColumn, keyID string) (int, error) {
	n, after := 0, ""
	for {
		values, err := readBatch(ctx, pool, col, after, rotateBatch)
		if err != nil {
			return 0, err
		}
		for _, v := range values {
			_, by, _ := openColumn(keys, col, v.sealed, col.AD(v.id))
			if by.Keyring == keyring.Keyring && keyring.KeyIDOf(v.sealed) == keyID {
				n++
			}
		}
		if len(values) < rotateBatch {
			return n, nil
		}
		after = values[len(values)-1].id
	}
}

// keyringOf is the keyset that seals col's values.
func keyringOf(k app.Keyrings, col sealedColumn) app.KeyFile {
	if col.admin {
		return k.Admin
	}
	return k.Webmail
}

// openColumn opens a value of col and says which keyset did. One of the admin's may
// still be sealed by the webmail's, from before there were two.
func openColumn(k app.Keyrings, col sealedColumn, sealed, ad []byte) (plain []byte, by app.KeyFile, err error) {
	by = keyringOf(k, col)
	if plain, err = by.Open(sealed, ad); err == nil || !col.admin {
		return plain, by, err
	}
	if plain, webmailErr := k.Webmail.Open(sealed, ad); webmailErr == nil {
		return plain, k.Webmail, nil
	}
	return nil, by, err
}

// holding is the keyset with key id, the webmail's when none has it.
func holding(k app.Keyrings, id uint32) app.KeyFile {
	if slices.Contains(keysetIDs(k.Admin.Handle()), id) {
		return k.Admin
	}
	return k.Webmail
}

// moveAdminSecrets seals the admin's secrets with the admin's keyset, where
// the webmail's sealed them before there were two. It runs before anything
// reads them, and again on each start changes nothing.
func moveAdminSecrets(ctx context.Context, pool *pgxpool.Pool, keys app.Keyrings, logger *slog.Logger) error {
	if len(keys.Files()) == 1 {
		return nil
	}
	for _, col := range sealedColumns() {
		if !col.admin {
			continue
		}
		counts, err := rotateColumn(ctx, pool, keys, col, rotateBatch, nil)
		if err != nil {
			return fmt.Errorf("%s: %w", col, err)
		}
		if counts.resealed > 0 {
			logger.Info("keys: sealed with the admin's keyset", "column", col.String(), "values", counts.resealed)
		}
		if counts.unreadable > 0 {
			logger.Warn("keys: values no key opens; enter them again in the admin app", "column", col.String(), "values", counts.unreadable)
		}
	}
	return nil
}
