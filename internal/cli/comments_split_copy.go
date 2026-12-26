package cli

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
)

// copySchema 在目标库按源库顺序复制指定表的表/索引/触发器/视图 DDL；
// stripFK 为真时移除 FOREIGN KEY 子句（评论分库副本要求）。
func copySchema(ctx context.Context, src, dst *sql.DB, tables []string, stripFK bool) error {
	objs, err := listSchemaObjects(ctx, src, tables)
	if err != nil {
		return err
	}
	for _, obj := range objs {
		ddl := strings.TrimSpace(obj.SQL)
		if ddl == "" {
			continue
		}
		if stripFK && strings.EqualFold(obj.Type, "table") {
			ddl = stripForeignKeys(ddl)
		}
		if _, err := dst.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("在目标库创建 %s %s 失败: %w", obj.Type, obj.Name, err)
		}
	}
	return nil
}

// copyTableRows 按主键 keyset 分块把源表数据写入目标表（INSERT OR REPLACE，幂等）。
func copyTableRows(ctx context.Context, src, dst *sql.DB, table string, chunk int) (int64, error) {
	if chunk < 1 {
		chunk = 1000
	}
	cols, err := tableColumns(ctx, src, table)
	if err != nil {
		return 0, err
	}
	if len(cols) == 0 {
		return 0, nil
	}
	pk := legacyPrimaryKey[table]
	if pk == "" {
		pk = cols[0].Name
	}
	pkIdx := 0
	colNames := make([]string, len(cols))
	placeholders := make([]string, len(cols))
	for i, c := range cols {
		colNames[i] = quoteIdent(c.Name)
		placeholders[i] = "?"
		if c.Name == pk {
			pkIdx = i
		}
	}
	selectCols := strings.Join(colNames, ", ")
	selectSQL := `SELECT ` + selectCols + ` FROM ` + quoteIdent(table) + ` ORDER BY ` + quoteIdent(pk) + ` LIMIT ?`
	selectNextSQL := `SELECT ` + selectCols + ` FROM ` + quoteIdent(table) + ` WHERE ` + quoteIdent(pk) + ` > ? ORDER BY ` + quoteIdent(pk) + ` LIMIT ?`
	insertSQL := `INSERT OR REPLACE INTO ` + quoteIdent(table) + ` (` + selectCols + `) VALUES (` + strings.Join(placeholders, ", ") + `)`

	copied := int64(0)
	last := int64(math.MinInt64)
	hasLast := false
	for {
		var rows *sql.Rows
		if hasLast {
			rows, err = src.QueryContext(ctx, selectNextSQL, last, chunk)
		} else {
			rows, err = src.QueryContext(ctx, selectSQL, chunk)
		}
		if err != nil {
			return copied, err
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		type batchRow struct {
			vals []any
			last int64
		}
		batch := make([]batchRow, 0, chunk)
		for rows.Next() {
			for i := range vals {
				vals[i] = nil
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return copied, err
			}
			cloned := make([]any, len(vals))
			copy(cloned, vals)
			nextLast := int64(0)
			switch v := cloned[pkIdx].(type) {
			case int64:
				nextLast = v
			case int32:
				nextLast = int64(v)
			case []byte:
				nextLast = parseIDBytes(v)
			case string:
				nextLast = parseIDBytes([]byte(v))
			}
			batch = append(batch, batchRow{vals: cloned, last: nextLast})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return copied, err
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		tx, err := dst.BeginTx(ctx, nil)
		if err != nil {
			return copied, err
		}
		stmt, err := tx.PrepareContext(ctx, insertSQL)
		if err != nil {
			_ = tx.Rollback()
			return copied, err
		}
		for _, row := range batch {
			if _, err := stmt.ExecContext(ctx, row.vals...); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return copied, err
			}
		}
		_ = stmt.Close()
		if err := tx.Commit(); err != nil {
			return copied, err
		}
		copied += int64(len(batch))
		last = batch[len(batch)-1].last
		hasLast = true
		if len(batch) < chunk {
			break
		}
	}
	return copied, nil
}

func parseIDBytes(b []byte) int64 {
	var n int64
	neg := false
	for i, c := range b {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

// compensateIncremental 对含 updated_at 列的表做增量补偿（updated_at >= since 的行再次 upsert）。
func compensateIncremental(ctx context.Context, src, dst *sql.DB, table, since string) (int64, error) {
	cols, err := tableColumns(ctx, src, table)
	if err != nil {
		return 0, err
	}
	hasUpdated := false
	colNames := make([]string, len(cols))
	placeholders := make([]string, len(cols))
	for i, c := range cols {
		colNames[i] = quoteIdent(c.Name)
		placeholders[i] = "?"
		if c.Name == "updated_at" {
			hasUpdated = true
		}
	}
	if !hasUpdated {
		return 0, nil
	}
	pk := legacyPrimaryKey[table]
	if pk == "" {
		pk = cols[0].Name
	}
	selectCols := strings.Join(colNames, ", ")
	query := `SELECT ` + selectCols + ` FROM ` + quoteIdent(table) +
		` WHERE "updated_at" >= ? ORDER BY ` + quoteIdent(pk)
	rows, err := src.QueryContext(ctx, query, since)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	insertSQL := `INSERT OR REPLACE INTO ` + quoteIdent(table) + ` (` + selectCols + `) VALUES (` + strings.Join(placeholders, ", ") + `)`
	tx, err := dst.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	n := int64(0)
	for rows.Next() {
		for i := range vals {
			vals[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return n, err
		}
		if _, err := stmt.ExecContext(ctx, vals...); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return n, err
		}
		n++
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		return n, err
	}
	return n, rows.Err()
}

// verifyCopiedTables 双重校验：逐表行数 + 内容长度聚合（checksum）一致。
func verifyCopiedTables(ctx context.Context, src, dst *sql.DB, tables []string) error {
	for _, t := range tables {
		srcCS, err := tableChecksumFor(ctx, src, t)
		if err != nil {
			return fmt.Errorf("校验 %s 源库失败: %w", t, err)
		}
		dstCS, err := tableChecksumFor(ctx, dst, t)
		if err != nil {
			return fmt.Errorf("校验 %s 目标库失败: %w", t, err)
		}
		if srcCS.Count != dstCS.Count {
			return fmt.Errorf("校验失败：%s 行数不一致（源 %d，目标 %d）", t, srcCS.Count, dstCS.Count)
		}
		if srcCS.LenSum != dstCS.LenSum {
			return fmt.Errorf("校验失败：%s 内容长度聚合不一致（源 %d，目标 %d）", t, srcCS.LenSum, dstCS.LenSum)
		}
	}
	return nil
}
