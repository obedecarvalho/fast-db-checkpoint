package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestFormatRow(t *testing.T) {
	old, newer := `{"id":1,"nome":null,"igual":2}`, `{"id":1,"nome":"novo","igual":2}`
	got := formatRow(resultRow{Old: &old, New: &newer, Changed: []bool{false, true, false}}, 2, []string{"id"}, []column{{Name: "id"}, {Name: "nome"}, {Name: "igual"}})
	if !strings.Contains(got, "id=1") || !strings.Contains(got, `nome: null → "novo"`) || strings.Contains(got, "igual:") {
		t.Fatal(got)
	}
}
func TestComparisonQueryQuotesIdentifiers(t *testing.T) {
	c := comparison{old: `"s"."old"`, newer: `"s"."new"`, key: []string{`id"x`}, cols: []column{{Name: `id"x`}, {Name: "value"}}}
	q := c.query(2, false, 0)
	if !strings.Contains(q, `o."id""x" = n."id""x"`) || !strings.Contains(q, `o."value" IS DISTINCT FROM n."value"`) {
		t.Fatal(q)
	}
}
func TestIntegration(t *testing.T) {
	url := os.Getenv("CHECKPOINT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("configure CHECKPOINT_TEST_DATABASE_URL com um banco de testes")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	s := &store{conn: conn}
	if err = s.init(ctx); err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("checkpoint_test_%d", time.Now().UnixNano())
	tb := table{schema, "dados"}
	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+ident(schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cps, e := s.checkpoints(ctx, nil)
		if e == nil {
			for _, cp := range cps {
				if cp.Schema == schema {
					if e = s.delete(ctx, cp); e != nil {
						t.Error(e)
					}
				}
			}
		}
		if _, e = conn.Exec(ctx, "DROP SCHEMA "+ident(schema)+" CASCADE"); e != nil {
			t.Error(e)
		}
	})
	if _, err = conn.Exec(ctx, "CREATE TABLE "+ident(schema, "dados")+` (a int, b int, value text, PRIMARY KEY(a,b)); INSERT INTO `+ident(schema, "dados")+` VALUES (1,1,NULL),(2,2,'remove'),(4,4,'same')`); err != nil {
		t.Fatal(err)
	}
	if err = s.create(ctx, tb); err != nil {
		t.Fatal(err)
	}
	counts, err := s.checkpointCounts(ctx)
	if err != nil || counts[tb] != 1 {
		t.Fatalf("contagem: %v, erro: %v", counts[tb], err)
	}
	cps, err := s.checkpoints(ctx, &tb)
	if err != nil || len(cps) != 1 {
		t.Fatalf("checkpoints: %v %v", cps, err)
	}
	if len(cps[0].Key) != 2 || cps[0].Key[0] != "a" || cps[0].Key[1] != "b" {
		t.Fatalf("chave: %v", cps[0].Key)
	}
	if _, err = conn.Exec(ctx, "UPDATE "+ident(schema, "dados")+` SET value='changed' WHERE a=1; DELETE FROM `+ident(schema, "dados")+` WHERE a=2; INSERT INTO `+ident(schema, "dados")+` VALUES(3,3,'new')`); err != nil {
		t.Fatal(err)
	}
	c, err := s.compare(ctx, cps[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.counts != [3]int64{1, 1, 1} {
		t.Fatalf("contagens: %v", c.counts)
	}
	r, err := c.page(ctx, 2, 0)
	if err != nil || len(r) != 1 {
		t.Fatalf("página: %v %v", r, err)
	}
	var before map[string]any
	if err = json.Unmarshal([]byte(*r[0].Old), &before); err != nil || before["value"] != nil {
		t.Fatalf("valor anterior: %v %v", before, err)
	}
	if err = c.tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.create(ctx, tb); err != nil {
		t.Fatal(err)
	}
	cps, err = s.checkpoints(ctx, &tb)
	if err != nil || len(cps) != 2 {
		t.Fatalf("checkpoints: %v %v", cps, err)
	}
	c, err = s.compare(ctx, cps[1], &cps[0])
	if err != nil {
		t.Fatal(err)
	}
	if c.counts != [3]int64{1, 1, 1} {
		t.Fatal(c.counts)
	}
	c.tx.Rollback(ctx)
	if _, err = conn.Exec(ctx, "ALTER TABLE "+ident(schema, "dados")+" ADD COLUMN extra int"); err != nil {
		t.Fatal(err)
	}
	if c, err = s.compare(ctx, cps[0], nil); err == nil {
		c.tx.Rollback(ctx)
		t.Fatal("estrutura alterada aceita")
	}
	if err = s.delete(ctx, cps[0]); err != nil {
		t.Fatal(err)
	}
}
