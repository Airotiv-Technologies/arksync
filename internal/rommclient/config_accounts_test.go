package rommclient

import "testing"

func TestAccount_HasToken(t *testing.T) {
	if (Account{Username: "alice"}).HasToken() {
		t.Error("tokenless account reported HasToken() = true")
	}
	if (Account{Username: "alice", Token: "  "}).HasToken() {
		t.Error("whitespace-only token reported HasToken() = true")
	}
	if !(Account{Username: "alice", Token: "rmm_x"}).HasToken() {
		t.Error("account with a token reported HasToken() = false")
	}
}

func TestConfig_SetAccount_AddsNewEntry(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	if len(c.Accounts) != 1 || c.Accounts[0] != (Account{Username: "alice", UserID: 1, Token: "rmm_alice"}) {
		t.Fatalf("Accounts = %+v, want one alice entry", c.Accounts)
	}
}

func TestConfig_SetAccount_UpdatesWithoutClobberingExistingToken(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	// Re-discovering alice via ListUsers (no token, just id/username) must
	// not wipe the token already saved for her.
	c.SetAccount("alice", 1, "")
	if got, ok := c.AccountFor("alice"); !ok || got.Token != "rmm_alice" {
		t.Fatalf("AccountFor(alice) = %+v, %v; want token preserved", got, ok)
	}
}

func TestConfig_SetAccount_UpdatesTokenInPlace(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_old")
	c.SetAccount("alice", 0, "rmm_new")
	got, ok := c.AccountFor("alice")
	if !ok || got.Token != "rmm_new" || got.UserID != 1 {
		t.Fatalf("AccountFor(alice) = %+v, %v; want token updated, userID preserved", got, ok)
	}
	if len(c.Accounts) != 1 {
		t.Fatalf("len(Accounts) = %d, want 1 (update, not append)", len(c.Accounts))
	}
}

func TestConfig_AccountFor_UnknownUsername(t *testing.T) {
	var c Config
	if _, ok := c.AccountFor("nobody"); ok {
		t.Error("AccountFor(unknown) reported ok = true")
	}
}

func TestConfig_UsableAccounts_ExcludesPlaceholders(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.SetAccount("bob", 2, "") // placeholder, discovered but no token yet
	usable := c.UsableAccounts()
	if len(usable) != 1 || usable[0].Username != "alice" {
		t.Fatalf("UsableAccounts() = %+v, want just alice", usable)
	}
}

func TestConfig_SetActiveAccount_RequiresKnownTokenBearingAccount(t *testing.T) {
	var c Config
	if err := c.SetActiveAccount("nobody"); err == nil {
		t.Error("expected an error for an unknown username")
	}
	c.SetAccount("bob", 2, "") // placeholder
	if err := c.SetActiveAccount("bob"); err == nil {
		t.Error("expected an error for a tokenless account")
	}
	if c.ActiveUsername != "" {
		t.Errorf("ActiveUsername = %q after a failed SetActiveAccount, want unchanged", c.ActiveUsername)
	}
}

func TestConfig_SetActiveAccount_SetsActiveUsernameAndMirrorsToken(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	if err := c.SetActiveAccount("alice"); err != nil {
		t.Fatalf("SetActiveAccount: %v", err)
	}
	if c.ActiveUsername != "alice" {
		t.Errorf("ActiveUsername = %q, want alice", c.ActiveUsername)
	}
	if c.Token != "rmm_alice" {
		t.Errorf("Token = %q, want it mirrored from alice's account", c.Token)
	}
}

func TestConfig_ResolveSyncAccount_ExplicitUsernameWins(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.SetAccount("bob", 2, "rmm_bob")
	c.ActiveUsername = "alice"

	got, ok := c.ResolveSyncAccount("bob")
	if !ok || got.Username != "bob" {
		t.Fatalf("ResolveSyncAccount(bob) = %+v, %v; want bob", got, ok)
	}
}

func TestConfig_ResolveSyncAccount_ExplicitUnknownOrTokenlessFails(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.SetAccount("bob", 2, "") // placeholder

	if _, ok := c.ResolveSyncAccount("nobody"); ok {
		t.Error("ResolveSyncAccount(unknown username) reported ok = true")
	}
	if _, ok := c.ResolveSyncAccount("bob"); ok {
		t.Error("ResolveSyncAccount(tokenless username) reported ok = true")
	}
}

func TestConfig_ResolveSyncAccount_FallsBackToActiveUsername(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.SetAccount("bob", 2, "rmm_bob")
	c.ActiveUsername = "bob"

	got, ok := c.ResolveSyncAccount("")
	if !ok || got.Username != "bob" {
		t.Fatalf("ResolveSyncAccount(\"\") = %+v, %v; want bob (the persisted default)", got, ok)
	}
}

func TestConfig_ResolveSyncAccount_SingleUsableAccountIsImplicit(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.SetAccount("bob", 2, "") // placeholder, doesn't count

	got, ok := c.ResolveSyncAccount("")
	if !ok || got.Username != "alice" {
		t.Fatalf("ResolveSyncAccount(\"\") = %+v, %v; want the sole usable account (alice)", got, ok)
	}
}

func TestConfig_ResolveSyncAccount_AmbiguousWithNoDefaultFails(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.SetAccount("bob", 2, "rmm_bob")

	if _, ok := c.ResolveSyncAccount(""); ok {
		t.Error("ResolveSyncAccount(\"\") reported ok = true with two usable accounts and no default")
	}
}

func TestConfig_ResolveSyncAccount_StaleActiveUsernameFallsThrough(t *testing.T) {
	var c Config
	c.SetAccount("alice", 1, "rmm_alice")
	c.ActiveUsername = "deleted-user" // no longer a known account

	got, ok := c.ResolveSyncAccount("")
	if !ok || got.Username != "alice" {
		t.Fatalf("ResolveSyncAccount(\"\") = %+v, %v; want fallback to the sole usable account", got, ok)
	}
}

func TestConfig_WithToken_DoesNotMutateReceiver(t *testing.T) {
	c := &Config{URL: "https://romm.example.lan", Token: "rmm_original"}
	cp := c.WithToken("rmm_other")

	if c.Token != "rmm_original" {
		t.Errorf("original Token = %q, want unchanged", c.Token)
	}
	if cp.Token != "rmm_other" {
		t.Errorf("copy Token = %q, want rmm_other", cp.Token)
	}
	if cp.URL != c.URL {
		t.Errorf("copy URL = %q, want it preserved from the original", cp.URL)
	}
}
