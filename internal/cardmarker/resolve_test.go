package cardmarker

import (
	"os"
	"testing"

	"arksync/internal/rommclient"
)

func writeRawMarker(cardRoot, contents string) error {
	path, err := Path(cardRoot)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(contents), 0o644)
}

func accountsConfig(accounts ...rommclient.Account) *rommclient.Config {
	return &rommclient.Config{Accounts: accounts}
}

func TestResolveCardOwners_LegacyNoAccounts(t *testing.T) {
	dir := t.TempDir()
	cfg := &rommclient.Config{}
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if len(res.Usernames) != 0 || res.NeedsPrompt || res.FromMarker {
		t.Fatalf("ResolveCardOwners = %+v, want the zero Resolution for a legacy (no Accounts) config", res)
	}
}

func TestResolveCardOwners_ExplicitRequestWinsOverMarker(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	if err := Save(dir, []string{"vi"}); err != nil {
		t.Fatal(err)
	}
	res, err := ResolveCardOwners(dir, cfg, "gui")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if len(res.Usernames) != 1 || res.Usernames[0] != "gui" || res.FromMarker {
		t.Fatalf("ResolveCardOwners = %+v, want explicit {Usernames: [gui], FromMarker: false}", res)
	}
}

func TestResolveCardOwners_MarkerWins(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	if err := Save(dir, []string{"gui", "vi"}); err != nil {
		t.Fatal(err)
	}
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if !res.FromMarker || !res.Multi() {
		t.Fatalf("ResolveCardOwners = %+v, want FromMarker and both users", res)
	}
}

func TestResolveCardOwners_MarkerUsernameNotConfiguredLocally(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(rommclient.Account{Username: "gui", Token: "t1"})
	if err := Save(dir, []string{"gui", "someone-else"}); err != nil {
		t.Fatal(err)
	}
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if len(res.Usernames) != 1 || res.Usernames[0] != "gui" {
		t.Fatalf("ResolveCardOwners.Usernames = %v, want just [gui]", res.Usernames)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("want a warning about the unusable marker username")
	}
}

func TestResolveCardOwners_MarkerResolvesToNobodyUsable_FallsBackToActiveAccount(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(rommclient.Account{Username: "gui", Token: "t1"})
	if err := Save(dir, []string{"someone-else"}); err != nil {
		t.Fatal(err)
	}
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if res.FromMarker {
		t.Fatal("want FromMarker false once the marker resolves to no usable account")
	}
	if len(res.Usernames) != 1 || res.Usernames[0] != "gui" {
		t.Fatalf("ResolveCardOwners.Usernames = %v, want [gui] via the single-usable-account fallback", res.Usernames)
	}
}

func TestResolveCardOwners_NoMarkerSingleAccountAutomatic(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(rommclient.Account{Username: "gui", Token: "t1"})
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if res.NeedsPrompt || res.FromMarker || len(res.Usernames) != 1 || res.Usernames[0] != "gui" {
		t.Fatalf("ResolveCardOwners = %+v, want the automatic single-account case", res)
	}
}

func TestResolveCardOwners_NoMarkerAmbiguousNeedsPrompt(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if !res.NeedsPrompt {
		t.Fatal("want NeedsPrompt true for 2+ usable accounts, no marker, no default")
	}
	if len(res.PromptCandidates) != 2 {
		t.Fatalf("PromptCandidates = %v, want both usable accounts", res.PromptCandidates)
	}
}

func TestResolveCardOwners_CorruptMarkerFallsBackWithWarning(t *testing.T) {
	dir := t.TempDir()
	cfg := accountsConfig(rommclient.Account{Username: "gui", Token: "t1"})
	// Hand-write something that isn't valid JSON for the marker file.
	if err := writeRawMarker(dir, "{not json"); err != nil {
		t.Fatal(err)
	}
	res, err := ResolveCardOwners(dir, cfg, "")
	if err != nil {
		t.Fatalf("ResolveCardOwners: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("want a warning about the corrupt marker")
	}
	if len(res.Usernames) != 1 || res.Usernames[0] != "gui" {
		t.Fatalf("ResolveCardOwners.Usernames = %v, want fallback to the single usable account", res.Usernames)
	}
}
