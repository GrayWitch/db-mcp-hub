package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHashTokenIsLowercaseSHA256Hex(t *testing.T) {
	hash := HashToken("abc")
	if len(hash) != 64 || strings.ToLower(hash) != hash {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	if hash != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("unexpected SHA256 hash: %q", hash)
	}
}

func TestServerConfigAuthorize(t *testing.T) {
	allowAll, ok := (ServerConfig{}).Authorize("")
	if !ok || allowAll == nil || !allowAll("any") {
		t.Fatal("legacy config without tokens should allow anonymous access")
	}
	if _, ok := (ServerConfig{DenyAnonymous: true}).Authorize(""); ok {
		t.Fatal("DenyAnonymous without tokens must reject")
	}

	legacy := ServerConfig{AuthToken: "legacy-secret"}
	fn, ok := legacy.Authorize("Bearer legacy-secret")
	if !ok || fn == nil || !fn("any_source") {
		t.Fatal("legacy authToken must authorize all sources")
	}
	if _, ok := legacy.Authorize("Bearer wrong-secret"); ok {
		t.Fatal("wrong legacy token accepted")
	}
	if _, ok := legacy.Authorize(""); ok {
		t.Fatal("empty Authorization accepted when token required")
	}

	tokenA := "plain-token-a"
	tokenB := "plain-token-b"
	tokenC := "plain-token-c"
	srv := ServerConfig{Tokens: []AccessToken{
		{ID: "a", Name: "scoped", Hash: HashToken(tokenA), SourceIDs: []string{"src1", "src2"}},
		{ID: "b", Name: "all", Hash: HashToken(tokenB), AllSources: true},
		{ID: "c", Name: "empty-scope", Hash: HashToken(tokenC)},
		{ID: "d", Name: "plain-only", Token: "plain-only-token", SourceIDs: []string{"src1"}},
	}}
	if fn, ok := srv.Authorize("Bearer plain-only-token"); !ok || fn == nil || !fn("src1") || fn("src2") {
		t.Fatal("token without precomputed hash should still authorize via Token field")
	}
	fn, ok = srv.Authorize("Bearer " + tokenA)
	if !ok || fn == nil {
		t.Fatal("valid scoped token rejected")
	}
	for _, id := range []string{"src1", "src2"} {
		if !fn(id) {
			t.Fatalf("expected source %q allowed", id)
		}
	}
	for _, id := range []string{"src3", " src1", "src1 ", "SRC1", ""} {
		if fn(id) {
			t.Fatalf("expected source %q denied by exact id match", id)
		}
	}

	fn, ok = srv.Authorize("Bearer " + tokenB)
	if !ok || fn == nil || !fn("any_source") {
		t.Fatal("allSources token must authorize any source")
	}

	fn, ok = srv.Authorize("Bearer " + tokenC)
	if !ok || fn == nil {
		t.Fatal("empty-scope token should still authenticate")
	}
	if fn("src1") || fn("") {
		t.Fatal("empty scope must deny all sources, not default to all")
	}

	if _, ok := srv.Authorize("Bearer unknown"); ok {
		t.Fatal("unknown token accepted")
	}
	if _, ok := srv.Authorize("Bearer "); ok {
		t.Fatal("empty bearer token accepted")
	}
	if fn, ok := srv.Authorize(tokenA); ok || fn != nil {
		t.Fatal("raw token without Bearer prefix must be rejected")
	}
	if fn, ok := srv.Authorize("bEaReR " + tokenA); !ok || fn == nil || !fn("src1") || fn("src3") {
		t.Fatal("Bearer scheme must be case-insensitive")
	}
	malformedHeaders := []string{
		"Basic " + tokenA,
		"Bearer" + tokenA,
		"Bearer  " + tokenA,
		"Bearer " + tokenA + " ",
		"Bearer " + tokenA + " extra",
		"Bearer " + tokenA + ", Bearer " + tokenB,
		"Bearer " + tokenA + "\t" + tokenB,
		" Bearer " + tokenA,
		"Bearer",
	}
	for _, header := range malformedHeaders {
		if fn, ok := srv.Authorize(header); ok || fn != nil {
			t.Fatalf("malformed Authorization header %q must be rejected", header)
		}
	}
}

func TestStoreModifyServerDeepCopyAndPersistence(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	store, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	plainToken := "store-token"
	if err := store.ModifyServer(func(srv *ServerConfig) error {
		srv.AdminUsername = "admin"
		srv.AdminPasswordHash = "password-hash"
		srv.DenyAnonymous = true
		srv.Tokens = []AccessToken{{
			ID:         "tok1",
			Name:       "Token 1",
			Hash:       HashToken(plainToken),
			SourceIDs:  []string{"src1"},
			AllSources: false,
		}}
		return nil
	}); err != nil {
		t.Fatalf("ModifyServer: %v", err)
	}

	snapshot := store.GetConfig()
	if snapshot.Server.AdminUsername != "admin" || snapshot.Server.AdminPasswordHash != "password-hash" || !snapshot.Server.DenyAnonymous {
		t.Fatalf("server fields not stored: %+v", snapshot.Server)
	}
	if len(snapshot.Server.Tokens) != 1 || len(snapshot.Server.Tokens[0].SourceIDs) != 1 {
		t.Fatalf("tokens not stored: %+v", snapshot.Server.Tokens)
	}

	snapshot.Server.AdminUsername = "mutated"
	snapshot.Server.Tokens[0].Name = "mutated"
	snapshot.Server.Tokens[0].SourceIDs[0] = "mutated"
	again := store.GetConfig()
	if again.Server.AdminUsername != "admin" || again.Server.Tokens[0].Name != "Token 1" || again.Server.Tokens[0].SourceIDs[0] != "src1" {
		t.Fatalf("GetConfig must return deep copy, got %+v", again.Server)
	}

	if err := store.ModifyServer(func(srv *ServerConfig) error {
		srv.AdminUsername = "should-not-apply"
		srv.Tokens[0].SourceIDs[0] = "should-not-apply"
		return errors.New("boom")
	}); err == nil {
		t.Fatal("expected ModifyServer callback error")
	}
	afterErr := store.GetConfig()
	if afterErr.Server.AdminUsername != "admin" || afterErr.Server.Tokens[0].SourceIDs[0] != "src1" {
		t.Fatalf("callback error must roll back changes: %+v", afterErr.Server)
	}

	if err := store.UpdateServer(ServerConfig{Host: "0.0.0.0", Port: 28080}); err != nil {
		t.Fatalf("UpdateServer: %v", err)
	}
	afterUpdate := store.GetConfig()
	if afterUpdate.Server.Host != "0.0.0.0" || afterUpdate.Server.Port != 28080 {
		t.Fatalf("host/port not updated: %+v", afterUpdate.Server)
	}
	if afterUpdate.Server.AdminUsername != "admin" || afterUpdate.Server.AdminPasswordHash != "password-hash" || !afterUpdate.Server.DenyAnonymous || len(afterUpdate.Server.Tokens) != 1 {
		t.Fatalf("UpdateServer must only change host/port: %+v", afterUpdate.Server)
	}

	reloaded, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got := reloaded.GetConfig()
	if got.Server.Host != "0.0.0.0" || got.Server.Port != 28080 || got.Server.AdminUsername != "admin" || got.Server.AdminPasswordHash != "password-hash" || !got.Server.DenyAnonymous {
		t.Fatalf("reloaded server mismatch: %+v", got.Server)
	}
	if len(got.Server.Tokens) != 1 || got.Server.Tokens[0].Hash != HashToken(plainToken) || got.Server.Tokens[0].SourceIDs[0] != "src1" {
		t.Fatalf("reloaded token mismatch: %+v", got.Server.Tokens)
	}
	fn, ok := got.Server.Authorize("Bearer " + plainToken)
	if !ok || fn == nil || !fn("src1") || fn("src2") {
		t.Fatal("reloaded token authorization mismatch")
	}
}

func TestLoadLegacyAuthTokenAndAnonymous(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "legacy.json")
	legacyJSON := `{"version":1,"server":{"host":"127.0.0.1","port":18080,"authToken":"old-token"},"sources":[]}`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(legacyPath)
	if err != nil {
		t.Fatalf("NewStore legacy: %v", err)
	}
	cfg := store.GetConfig()
	if !cfg.Server.HasAuthToken() {
		t.Fatal("legacy authToken should mark auth required")
	}
	if cfg.Server.AnonymousAllowed() {
		t.Fatal("legacy authToken should not allow anonymous")
	}
	fn, ok := cfg.Server.Authorize("Bearer old-token")
	if !ok || fn == nil || !fn("anything") {
		t.Fatal("legacy authToken should authorize all sources")
	}

	if err := store.ModifyServer(func(srv *ServerConfig) error {
		srv.AuthToken = ""
		srv.DenyAnonymous = true
		return nil
	}); err != nil {
		t.Fatalf("revoke legacy token: %v", err)
	}
	revoked, err := NewStore(legacyPath)
	if err != nil {
		t.Fatalf("reload revoked: %v", err)
	}
	if _, ok := revoked.GetConfig().Server.Authorize("Bearer old-token"); ok {
		t.Fatal("revoked legacy token still accepted")
	}

	anonPath := filepath.Join(dir, "anonymous.json")
	anonJSON := `{"version":1,"server":{"host":"127.0.0.1","port":18080},"sources":[]}`
	if err := os.WriteFile(anonPath, []byte(anonJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	anonStore, err := NewStore(anonPath)
	if err != nil {
		t.Fatalf("NewStore anonymous: %v", err)
	}
	anonCfg := anonStore.GetConfig()
	if !anonCfg.Server.AnonymousAllowed() {
		t.Fatal("old config without tokens should allow anonymous by default")
	}
	allow, ok := anonCfg.Server.Authorize("")
	if !ok || allow == nil || !allow("any") {
		t.Fatal("anonymous config should authorize all")
	}
}

func TestDeleteSourceCleansLimitedTokenScopes(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	store, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	for _, id := range []string{"src1", "src2"} {
		if _, err := store.UpsertSource(DataSourceConfig{
			ID:       id,
			Type:     DBSQLite,
			Database: ":memory:",
			Enabled:  true,
		}, false); err != nil {
			t.Fatalf("UpsertSource(%s): %v", id, err)
		}
	}

	const (
		limitedToken = "limited-token"
		emptyToken   = "empty-token"
		allToken     = "all-token"
	)
	if err := store.ModifyServer(func(srv *ServerConfig) error {
		srv.Tokens = []AccessToken{
			{ID: "limited", Hash: HashToken(limitedToken), SourceIDs: []string{"src1", "src2"}},
			{ID: "empty", Hash: HashToken(emptyToken), SourceIDs: []string{"src1", "src1"}},
			{ID: "all", Hash: HashToken(allToken), AllSources: true, SourceIDs: []string{"src1"}},
		}
		return nil
	}); err != nil {
		t.Fatalf("ModifyServer: %v", err)
	}

	deleted, err := store.DeleteSource("src1")
	if err != nil || !deleted {
		t.Fatalf("DeleteSource(src1) = (%v, %v)", deleted, err)
	}

	verify := func(st *Store) {
		t.Helper()
		if _, found := st.GetSource("src1"); found {
			t.Fatal("deleted source still exists")
		}
		cfg := st.GetConfig()
		byID := make(map[string]AccessToken, len(cfg.Server.Tokens))
		for _, tok := range cfg.Server.Tokens {
			byID[tok.ID] = tok
		}
		limited := byID["limited"]
		if len(limited.SourceIDs) != 1 || limited.SourceIDs[0] != "src2" {
			t.Fatalf("limited token source IDs not cleaned: %+v", limited.SourceIDs)
		}
		if empty := byID["empty"]; len(empty.SourceIDs) != 0 {
			t.Fatalf("empty-scope token still has deleted source: %+v", empty.SourceIDs)
		}
		if all := byID["all"]; !all.AllSources {
			t.Fatalf("allSources token lost AllSources flag: %+v", all)
		}

		fn, ok := cfg.Server.Authorize("Bearer " + limitedToken)
		if !ok || fn == nil {
			t.Fatal("limited token should remain valid")
		}
		if fn("src1") || !fn("src2") {
			t.Fatalf("limited token scope mismatch after delete: src1=%v src2=%v", fn("src1"), fn("src2"))
		}
		fnEmpty, ok := cfg.Server.Authorize("Bearer " + emptyToken)
		if !ok || fnEmpty == nil {
			t.Fatal("empty-scope token should remain valid")
		}
		if fnEmpty("src1") || fnEmpty("src2") {
			t.Fatal("empty-scope token must deny all sources after delete")
		}
	}
	verify(store)

	reloaded, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	verify(reloaded)

	if _, err := store.UpsertSource(DataSourceConfig{
		ID:       "src1",
		Type:     DBSQLite,
		Database: ":memory:",
		Enabled:  true,
	}, false); err != nil {
		t.Fatalf("recreate src1: %v", err)
	}
	cfg := store.GetConfig()
	fn, ok := cfg.Server.Authorize("Bearer " + limitedToken)
	if !ok || fn == nil || fn("src1") {
		t.Fatal("recreated source must not regain access from stale token scope")
	}
}

func TestSaveRenameFailureKeepsTargetAndDoesNotCreateBackup(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	store, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	blocked := filepath.Join(dir, "blocked-target")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatalf("Mkdir blocked: %v", err)
	}
	marker := filepath.Join(blocked, "marker.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	store.path = blocked
	err = store.ModifyServer(func(srv *ServerConfig) error {
		srv.Host = "0.0.0.0"
		return nil
	})
	if err == nil {
		t.Fatal("expected save failure when rename target is a directory")
	}
	if got := store.GetConfig().Server.Host; got != "127.0.0.1" {
		t.Fatalf("failed save must not mutate in-memory config, host=%q", got)
	}
	if _, statErr := os.Stat(blocked + ".bak"); !os.IsNotExist(statErr) {
		t.Fatalf("failed save must not leave a backup file, statErr=%v", statErr)
	}
	data, readErr := os.ReadFile(marker)
	if readErr != nil || string(data) != "keep" {
		t.Fatalf("failed save altered existing target: err=%v data=%q", readErr, data)
	}
}

func TestNewStoreMissingConfigDefaultsToDenyAnonymous(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "missing", "config.json")
	store, err := NewStore(cfgPath)
	if err != nil {
		t.Fatalf("NewStore missing config: %v", err)
	}
	cfg := store.GetConfig()
	if !cfg.Server.DenyAnonymous {
		t.Fatal("new install should default DenyAnonymous=true")
	}
	if cfg.Server.AnonymousAllowed() {
		t.Fatal("new install must not allow anonymous HTTP MCP access")
	}
	if fn, ok := cfg.Server.Authorize(""); ok || fn != nil {
		t.Fatal("anonymous request must be rejected on new install")
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("NewStore missing config must not create config file, stat err=%v", err)
	}
}
