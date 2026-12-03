package database

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestServerCategoryMigration(t *testing.T) {
	for _, upgrade := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "v54"}[upgrade], func(t *testing.T) {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
				t.Fatal(err)
			}
			limit := len(migrations)
			if upgrade {
				limit = 54
			}
			for _, item := range migrations[:limit] {
				if err := applyMigration(t.Context(), db, item); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(`INSERT INTO servers(id,name,status,created_at,updated_at) VALUES (1,'server','pending',1,1)`); err != nil {
				t.Fatal(err)
			}
			if upgrade {
				if _, err := db.Exec(`DROP TABLE server_category_assignments; DROP TABLE server_categories`); err != nil {
					t.Fatal(err)
				}
				if err := applyMigration(t.Context(), db, migrations[54]); err != nil {
					t.Fatal(err)
				}
			}
			var serverName string
			if err := db.QueryRow(`SELECT name FROM servers WHERE id = 1`).Scan(&serverName); err != nil || serverName != "server" {
				t.Fatalf("server not preserved: %q %v", serverName, err)
			}
			if _, err := db.Exec(`INSERT INTO server_categories(id,name,created_at,updated_at) VALUES (1,'Test',1,1); INSERT INTO server_category_assignments VALUES (1,1,1)`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO server_categories(name,created_at,updated_at) VALUES ('test',1,1)`); err == nil {
				t.Fatal("NOCASE uniqueness missing")
			}
			if _, err := db.Exec(`DELETE FROM server_categories WHERE id = 1`); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := db.QueryRow(`SELECT COUNT(*) FROM server_category_assignments`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("cascade: %d %v", count, err)
			}
			if _, err := db.Exec(`INSERT INTO server_categories(id,name,created_at,updated_at) VALUES (2,'other',1,1); INSERT INTO server_category_assignments VALUES (1,2,1); DELETE FROM servers WHERE id = 1`); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT COUNT(*) FROM server_category_assignments`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("server cascade: %d %v", count, err)
			}
			if upgrade {
				if err := applyMigration(t.Context(), db, migrations[56]); err != nil {
					t.Fatal(err)
				}
				var sortOrder int64
				if err := db.QueryRow(`SELECT sort_order FROM server_categories WHERE id = 2`).Scan(&sortOrder); err != nil || sortOrder != 2 {
					t.Fatalf("sort_order backfill = %d %v, want 2", sortOrder, err)
				}
			}
		})
	}
}
