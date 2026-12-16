package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// upgradeSessionKind keeps the IDs referenced by messages and published links.
func upgradeSessionKind(db *sql.DB) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer conn.ExecContext(ctx, "PRAGMA legacy_alter_table=OFF; PRAGMA foreign_keys=ON")
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF; PRAGMA legacy_alter_table=ON"); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var definition string
	err = tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_schema WHERE type='table' AND name='container'").Scan(&definition)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !strings.Contains(definition, "'ai'")) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	// Reuse the current definition. Open recreates the table's indexes after this
	// transaction. Legacy rename leaves the child tables and their triggers intact.
	_, definition, ok := strings.Cut(schema, "CREATE TABLE IF NOT EXISTS container (")
	if !ok {
		return fmt.Errorf("container definition missing from schema")
	}
	definition, _, ok = strings.Cut(definition, "\n);")
	if !ok {
		return fmt.Errorf("container definition is incomplete")
	}
	create := "CREATE TABLE container_session_upgrade (" + definition + "\n);"
	if _, err := tx.ExecContext(ctx, create+`
INSERT INTO container_session_upgrade (id,source,native_id,kind,title,head_native_id,meta,created_at,updated_at)
SELECT id,source,native_id,CASE WHEN kind='feed' THEN 'feed' ELSE 'session' END,title,head_native_id,meta,created_at,updated_at
FROM container;
DROP TABLE container;
ALTER TABLE container_session_upgrade RENAME TO container;
`); err != nil {
		return err
	}
	var invalid int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check WHERE parent='container'").Scan(&invalid); err != nil {
		return err
	}
	if invalid != 0 {
		return fmt.Errorf("session upgrade found %d invalid foreign keys", invalid)
	}
	return tx.Commit()
}
