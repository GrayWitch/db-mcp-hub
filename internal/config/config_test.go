package config

import (
	"path/filepath"
	"testing"
)

func TestStoreUpsertMaskAndPreservePassword(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "data", "config.json")
	store, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	ds, err := store.UpsertSource(DataSourceConfig{
		ID:       "local_oracle",
		Name:     "本地测试库",
		Type:     DBOracle,
		Host:     "localhost",
		Port:     1521,
		Database: "ORCLPDB1",
		Username: "app_ro",
		Password: "secret-password",
		ReadOnly: true,
		Enabled:  true,
	}, false)
	if err != nil {
		t.Fatalf("UpsertSource insert: %v", err)
	}
	if ds.MaxRows != 200 || ds.TimeoutSec != 15 || ds.OracleMode != "service" {
		t.Fatalf("unexpected defaults: %+v", ds)
	}

	masked := store.ListSources(true)
	if len(masked) != 1 || masked[0].Password != "" || !masked[0].HasPassword {
		t.Fatalf("expected masked password with HasPassword=true, got %+v", masked)
	}

	// Update without providing password -> must preserve original password
	updated, err := store.UpsertSource(DataSourceConfig{
		ID:       "local_oracle",
		Name:     "本地测试库 (已改名)",
		Type:     DBOracle,
		Host:     "localhost",
		Port:     1521,
		Database: "ORCLPDB1",
		Username: "app_ro",
		Password: "",
		ReadOnly: true,
		MaxRows:  100,
		Enabled:  true,
	}, true)
	if err != nil {
		t.Fatalf("UpsertSource update: %v", err)
	}
	if updated.Password != "secret-password" || updated.MaxRows != 100 {
		t.Fatalf("password was not preserved or maxRows not updated: %+v", updated)
	}

	// Reload from disk to verify atomic persistence
	reloaded, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	got, ok := reloaded.GetSource("local_oracle")
	if !ok || got.Password != "secret-password" || got.Name != "本地测试库 (已改名)" {
		t.Fatalf("reloaded mismatch: ok=%v got=%+v", ok, got)
	}

	deleted, err := reloaded.DeleteSource("local_oracle")
	if err != nil || !deleted {
		t.Fatalf("DeleteSource failed: deleted=%v err=%v", deleted, err)
	}
}

func TestParseJavaProperties(t *testing.T) {
	props := `
# local oracle
spring.datasource.hikari.jdbc-url=jdbc:oracle:thin:@//localhost:1521/ORCLPDB1
spring.datasource.hikari.username=app_ro
spring.datasource.hikari.password=pass123
`
	ds, err := ParseJavaProperties(props)
	if err != nil {
		t.Fatalf("ParseJavaProperties oracle service: %v", err)
	}
	if ds.Type != DBOracle || ds.Host != "localhost" || ds.Port != 1521 || ds.Database != "ORCLPDB1" || ds.OracleMode != "service" || ds.Username != "app_ro" || ds.Password != "pass123" || !ds.ReadOnly {
		t.Fatalf("unexpected parsed oracle ds: %+v", ds)
	}

	pgProps := `
spring.datasource.url=jdbc:postgresql://10.0.0.5:5433/appdb
spring.datasource.username=readonly
spring.datasource.password=pw123
`
	pg, err := ParseJavaProperties(pgProps)
	if err != nil {
		t.Fatalf("ParseJavaProperties pg: %v", err)
	}
	if pg.Type != DBPostgres || pg.Host != "10.0.0.5" || pg.Port != 5433 || pg.Database != "appdb" {
		t.Fatalf("unexpected parsed pg ds: %+v", pg)
	}
}
