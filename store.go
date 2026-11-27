package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const appSchema = "fast_bd_checkpoint"

type store struct{ conn *pgx.Conn }
type table struct{ Schema, Name string }
type column struct {
	Name string
	Type string
}
type checkpoint struct {
	ID, Schema, Table string
	Created           time.Time
	Columns           []column
	Key               []string
}

func ident(s ...string) string { return pgx.Identifier(s).Sanitize() }
func (s *store) init(ctx context.Context) error {
	_, err := s.conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS fast_bd_checkpoint;
CREATE TABLE IF NOT EXISTS fast_bd_checkpoint.checkpoints (
 id text PRIMARY KEY, source_schema text NOT NULL, source_table text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(), columns jsonb NOT NULL, key_columns jsonb NOT NULL)`)
	return err
}
func (s *store) tables(ctx context.Context) ([]table, error) {
	rows, err := s.conn.Query(ctx, `SELECT n.nspname,c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog','information_schema','fast_bd_checkpoint')
AND n.nspname NOT LIKE 'pg\_%' ESCAPE '\' AND has_table_privilege(c.oid,'SELECT')
AND NOT c.relispartition ORDER BY 1,2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []table
	for rows.Next() {
		var t table
		if err = rows.Scan(&t.Schema, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (s *store) checkpointCounts(ctx context.Context) (map[table]int64, error) {
	rows, err := s.conn.Query(ctx, `SELECT source_schema, source_table, count(*) FROM fast_bd_checkpoint.checkpoints GROUP BY source_schema, source_table`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[table]int64)
	for rows.Next() {
		var t table
		var count int64
		if err = rows.Scan(&t.Schema, &t.Name, &count); err != nil {
			return nil, err
		}
		counts[t] = count
	}
	return counts, rows.Err()
}
func (s *store) checkpoints(ctx context.Context, t *table) ([]checkpoint, error) {
	q := `SELECT id,source_schema,source_table,created_at,columns,key_columns FROM fast_bd_checkpoint.checkpoints`
	var args []any
	if t != nil {
		q += ` WHERE source_schema=$1 AND source_table=$2`
		args = append(args, t.Schema, t.Name)
	}
	if t == nil {
		q += ` ORDER BY source_schema,source_table,created_at DESC,id`
	} else {
		q += ` ORDER BY created_at DESC,id`
	}
	rows, err := s.conn.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []checkpoint
	for rows.Next() {
		var c checkpoint
		if err = rows.Scan(&c.ID, &c.Schema, &c.Table, &c.Created, &c.Columns, &c.Key); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func structure(ctx context.Context, q querier, t table) ([]column, []string, error) {
	rows, err := q.Query(ctx, `SELECT a.attname,format_type(a.atttypid,a.atttypmod),
COALESCE((SELECT k.ordinality FROM unnest(i.indkey) WITH ORDINALITY AS k(attnum, ordinality) WHERE k.attnum=a.attnum),0)
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid
LEFT JOIN pg_index i ON i.indrelid=c.oid AND i.indisprimary
WHERE n.nspname=$1 AND c.relname=$2 AND c.relkind IN ('r','p') AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum`, t.Schema, t.Name)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var cols []column
	keys := map[int]string{}
	max := 0
	for rows.Next() {
		var c column
		var pos int
		if err = rows.Scan(&c.Name, &c.Type, &pos); err != nil {
			return nil, nil, err
		}
		cols = append(cols, c)
		if pos > 0 {
			keys[pos] = c.Name
			if pos > max {
				max = pos
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(cols) == 0 {
		return nil, nil, fmt.Errorf("tabela %s não existe ou não possui colunas", ident(t.Schema, t.Name))
	}
	var key []string
	for i := 1; i <= max; i++ {
		if v, ok := keys[i]; ok {
			key = append(key, v)
		}
	}
	return cols, key, nil
}
func (s *store) create(ctx context.Context, t table) error {
	tx, err := s.conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	// Lock before inspecting the catalog so concurrent DDL cannot change the copied structure.
	if _, err = tx.Exec(ctx, "LOCK TABLE "+ident(t.Schema, t.Name)+" IN ACCESS SHARE MODE"); err != nil {
		return err
	}
	cols, key, err := structure(ctx, tx, t)
	if err != nil {
		return err
	}
	if len(key) == 0 {
		return fmt.Errorf("a tabela não possui chave primária")
	}
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return err
	}
	id := "cp_" + hex.EncodeToString(b)
	if _, err = tx.Exec(ctx, "CREATE TABLE "+ident(appSchema, id)+" AS TABLE "+ident(t.Schema, t.Name)); err != nil {
		return err
	}
	cj, _ := json.Marshal(cols)
	kj, _ := json.Marshal(key)
	if _, err = tx.Exec(ctx, `INSERT INTO fast_bd_checkpoint.checkpoints(id,source_schema,source_table,columns,key_columns) VALUES ($1,$2,$3,$4,$5)`, id, t.Schema, t.Name, cj, kj); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *store) delete(ctx context.Context, c checkpoint) error {
	tx, err := s.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "DROP TABLE "+ident(appSchema, c.ID)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM fast_bd_checkpoint.checkpoints WHERE id=$1`, c.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type comparison struct {
	tx         pgx.Tx
	old, newer string
	cols       []column
	key        []string
	counts     [3]int64
}

func (s *store) compare(ctx context.Context, a checkpoint, b *checkpoint) (*comparison, error) {
	if b != nil && (a.Schema != b.Schema || a.Table != b.Table) {
		return nil, fmt.Errorf("checkpoints de tabelas diferentes")
	}
	tx, err := s.conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	c := &comparison{tx: tx, old: ident(appSchema, a.ID), cols: a.Columns, key: a.Key}
	fail := func(e error) (*comparison, error) { tx.Rollback(context.Background()); return nil, e }
	if b == nil {
		c.newer = ident(a.Schema, a.Table)
		cols, key, e := structure(ctx, tx, table{a.Schema, a.Table})
		if e != nil {
			return fail(e)
		}
		if !reflect.DeepEqual(a.Columns, cols) || !reflect.DeepEqual(a.Key, key) {
			return fail(fmt.Errorf("estrutura ou chave primária incompatível com o checkpoint"))
		}
	} else {
		c.newer = ident(appSchema, b.ID)
		if !reflect.DeepEqual(a.Columns, b.Columns) || !reflect.DeepEqual(a.Key, b.Key) {
			return fail(fmt.Errorf("estrutura ou chave primária incompatível entre checkpoints"))
		}
	}
	if len(c.key) == 0 {
		return fail(fmt.Errorf("checkpoint sem chave primária"))
	}
	for i := 0; i < 3; i++ {
		query := c.query(i, true, 0)
		if err = tx.QueryRow(ctx, query).Scan(&c.counts[i]); err != nil {
			return fail(fmt.Errorf("comparação não suportada para uma ou mais colunas (tipos PostgreSQL precisam suportar igualdade e ordenação da chave): %w", err))
		}
	}
	return c, nil
}
func (c *comparison) query(kind int, count bool, offset int) string {
	var join, diff, ordering []string
	keys := map[string]bool{}
	for _, k := range c.key {
		keys[k] = true
		join = append(join, "o."+ident(k)+" = n."+ident(k))
		ordering = append(ordering, "COALESCE(n."+ident(k)+",o."+ident(k)+")")
	}
	for _, col := range c.cols {
		if !keys[col.Name] {
			diff = append(diff, "o."+ident(col.Name)+" IS DISTINCT FROM n."+ident(col.Name))
		}
	}
	if len(diff) == 0 {
		diff = append(diff, "FALSE")
	}
	first := ident(c.key[0])
	conditions := []string{"o." + first + " IS NULL", "n." + first + " IS NULL", "o." + first + " IS NOT NULL AND n." + first + " IS NOT NULL AND (" + strings.Join(diff, " OR ") + ")"}
	selectPart := "count(*)"
	if !count {
		selectPart = "row_to_json(o)::text, row_to_json(n)::text"
		var changes []string
		for _, col := range c.cols {
			changes = append(changes, "o."+ident(col.Name)+" IS DISTINCT FROM n."+ident(col.Name))
		}
		selectPart += ", ARRAY[" + strings.Join(changes, ",") + "]::boolean[]"
	}
	q := "SELECT " + selectPart + " FROM " + c.old + " o FULL OUTER JOIN " + c.newer + " n ON " + strings.Join(join, " AND ") + " WHERE " + conditions[kind]
	if !count {
		q += " ORDER BY " + strings.Join(ordering, ",") + fmt.Sprintf(" LIMIT 20 OFFSET %d", offset)
	}
	return q
}

type resultRow struct {
	Old, New *string
	Changed  []bool
}

func (c *comparison) page(ctx context.Context, kind, offset int) ([]resultRow, error) {
	rows, err := c.tx.Query(ctx, c.query(kind, false, offset))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []resultRow
	for rows.Next() {
		var r resultRow
		if err = rows.Scan(&r.Old, &r.New, &r.Changed); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
