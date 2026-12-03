package database

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestAirportDNSMigrationPreservesV55(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations[:55] {
		if err := applyMigration(t.Context(), db, migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO users(id,username,password_hash,role,created_at,updated_at) VALUES(1,'owner','hash','admin',1,1);
		INSERT INTO remote_subscription_sources(id,owner_user_id,name,url_ciphertext,enabled,interval_seconds,created_at,updated_at) VALUES(1,1,'source','encrypted',1,300,1,1);
		INSERT INTO personal_subscription_groups(id,owner_user_id,name,token,client_name,routing_preset_id,created_at,updated_at) VALUES(1,1,'personal','synthetic','owner',(SELECT id FROM subscription_routing_presets WHERE is_default=1),1,1)`); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t.Context(), db, migrations[55]); err != nil {
		t.Fatal(err)
	}
	var name, status string
	var selected, cipher sql.NullString
	if err := db.QueryRow(`SELECT p.name,p.airport_dns_source_id,s.hosts_status,s.hosts_ciphertext FROM personal_subscription_groups p JOIN remote_subscription_sources s ON s.id=1 WHERE p.id=1`).Scan(&name, &selected, &status, &cipher); err != nil {
		t.Fatal(err)
	}
	if name != "personal" || selected.Valid || cipher.Valid || status != "unknown" {
		t.Fatal("migration altered old data or enabled mapping")
	}
	if _, err := db.Exec(`UPDATE personal_subscription_groups SET airport_dns_source_id=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id=1`); err != nil {
		t.Fatalf("owner deletion must remain possible: %v", err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM personal_subscription_groups`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cascade: %d %v", count, err)
	}
	assertForeignKeysValid(t, db)
}
