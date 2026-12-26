package cli

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
)

// legacyCommentTables 是主库/评论库的三张评论相关表（拆分/归档对象）。
var legacyCommentTables = []string{"comments", "comment_users", "emotes"}

var legacyPrimaryKey = map[string]string{
	"comments":      "id",
	"comment_users": "mid",
	"emotes":        "id",
}

type tableColumn struct {
	Name string
	Type string
	PK   bool
}

type schemaObject struct {
	Type string
	Name string
	SQL  string
}

type tableChecksum struct {
	Count  int64
	LenSum int64
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func tableExists(ctx context.Context, db *sql.DB, table string) (bool, error) {
	var name string
	err := db.QueryRowContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ? LIMIT 1`, table).Scan(&name)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func tableColumns(ctx context.Context, db *sql.DB, table string) ([]tableColumn, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := make([]tableColumn, 0)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, tableColumn{Name: name, Type: ctype, PK: pk > 0})
	}
	return cols, rows.Err()
}

func tableCount(ctx context.Context, db *sql.DB, table string) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("表 %s 的数据库连接为空", table)
	}
	var n int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+quoteIdent(table)).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

func tableChecksumFor(ctx context.Context, db *sql.DB, table string) (tableChecksum, error) {
	cols, err := tableColumns(ctx, db, table)
	if err != nil {
		return tableChecksum{}, err
	}
	parts := []string{"COUNT(*)"}
	selected := 0
	for _, c := range cols {
		if c.PK || selected >= 6 {
			continue
		}
		ut := strings.ToUpper(strings.TrimSpace(c.Type))
		if strings.Contains(ut, "CHAR") || strings.Contains(ut, "TEXT") || strings.Contains(ut, "CLOB") {
			parts = append(parts, "COALESCE(SUM(LENGTH(COALESCE("+quoteIdent(c.Name)+", ''))), 0)")
			selected++
		}
	}
	query := `SELECT ` + strings.Join(parts, ", ") + ` FROM ` + quoteIdent(table)
	row := db.QueryRowContext(ctx, query)
	count := new(int64)
	lens := make([]int64, selected)
	dest := []any{count}
	for i := range lens {
		dest = append(dest, &lens[i])
	}
	if err := row.Scan(dest...); err != nil {
		return tableChecksum{}, err
	}
	sum := int64(0)
	for _, v := range lens {
		sum += v
	}
	return tableChecksum{Count: *count, LenSum: sum}, nil
}

func listSchemaObjects(ctx context.Context, db *sql.DB, tables []string) ([]schemaObject, error) {
	if len(tables) == 0 {
		return nil, nil
	}
	ph := make([]string, len(tables))
	args := make([]any, 0, len(tables))
	for i, t := range tables {
		ph[i] = "?"
		args = append(args, t)
	}
	query := `SELECT type, name, sql FROM sqlite_master
		WHERE sql IS NOT NULL AND tbl_name IN (` + strings.Join(ph, ",") + `)
		ORDER BY CASE type WHEN 'table' THEN 0 WHEN 'index' THEN 1 WHEN 'trigger' THEN 2 WHEN 'view' THEN 3 ELSE 4 END, name`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	objs := make([]schemaObject, 0)
	for rows.Next() {
		var o schemaObject
		if err := rows.Scan(&o.Type, &o.Name, &o.SQL); err != nil {
			return nil, err
		}
		objs = append(objs, o)
	}
	return objs, rows.Err()
}

var (
	reTableForeignKey = regexp.MustCompile(`(?is),\s*FOREIGN\s+KEY\s*\([^)]*\)\s*REFERENCES\s+(?:"[^"]+"|[A-Za-z0-9_]+)\s*(?:\([^)]*\))?(?:\s+ON\s+(?:DELETE|UPDATE)\s+(?:CASCADE|SET\s+NULL|SET\s+DEFAULT|RESTRICT|NO\s+ACTION))*`)
	reColumnReference = regexp.MustCompile(`(?is)\s+REFERENCES\s+(?:"[^"]+"|[A-Za-z0-9_]+)\s*(?:\([^)]*\))?(?:\s+ON\s+(?:DELETE|UPDATE)\s+(?:CASCADE|SET\s+NULL|SET\s+DEFAULT|RESTRICT|NO\s+ACTION))*`)
)

// stripForeignKeys 移除建表 DDL 中的表级/列级 FOREIGN KEY 子句（评论分库副本无 FK）。
func stripForeignKeys(ddl string) string {
	out := reTableForeignKey.ReplaceAllString(ddl, "")
	out = reColumnReference.ReplaceAllString(out, "")
	return out
}
