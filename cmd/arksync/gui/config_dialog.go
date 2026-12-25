package gui

import (
	"context"
	"os"
	"time"

	"arksync/internal/rommclient"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// loadConfigForDialogAt loads the credential config file at path for the
// Server Configuration dialog, treating a missing file as "first run" (a
// blank, editable config) rather than an error — unless an
// ROMM_SYNC_URL/ROMM_SYNC_TOKEN env override makes the file-less config
// already valid, in which case that pre-filled config is shown instead.
// Any other load error (invalid JSON, bad permissions, ...) is returned
// as-is so the dialog can surface it.
//
// This mirrors rommclient.LoadConfigWithEnvOverrides, which calls
// cfg.Validate() even for a file-less config and therefore errors on a
// bare first run with no env vars set — exactly the case this dialog must
// instead treat as "open with blank fields."
func loadConfigForDialogAt(path string) (*rommclient.Config, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if os.Getenv("ROMM_SYNC_URL") == "" && os.Getenv("ROMM_SYNC_TOKEN") == "" {
			return &rommclient.Config{}, nil
		}
	}
	return rommclient.LoadConfigWithEnvOverrides(path)
}

// loadConfigForDialog is loadConfigForDialogAt at the default config path
// (rommclient.DefaultConfigPath()) — the GUI has no --config flag
// equivalent, so this dialog always reads/writes the one default location.
func loadConfigForDialog() (*rommclient.Config, error) {
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		return nil, err
	}
	return loadConfigForDialogAt(path)
}

// validateConfigFormInput reuses rommclient.Config's own Validate rule
// instead of re-deriving the "URL and token must be non-empty" check here.
func validateConfigFormInput(url, token string) error {
	cfg := &rommclient.Config{URL: url, Token: token}
	return cfg.Validate()
}

// testConnectionTimeout bounds how long newConfigScreen's "Testar ligação"
// button waits for RomM to answer, so a stalled/unreachable server leaves
// the UI responsive instead of hanging indefinitely.
const testConnectionTimeout = 10 * time.Second

// testConnectionDone is called, on testButton.OnTapped's background
// goroutine, right after that goroutine's fyne.Do closure finishes updating
// connectionStatus/testButton — production's no-op default does nothing. A
// test driving a real tap on "Testar ligação" needs to know when that
// goroutine has actually finished mutating those widgets before it's safe
// to read them from the test's own goroutine: without this signal, the two
// goroutines' unsynchronized access to the same widget fields is a genuine
// data race (caught by `go test -race`) even on a run where they happen not
// to actually collide. Same role/pattern as workspace.go's
// syncRunGate/syncRunDone and conflictDialogShown.
var testConnectionDone = func() {}

// testRomMConnection checks that cfg's URL/token combination actually
// reaches a RomM server and authenticates, by calling the same
// GET /api/users/me endpoint `arksync config users refresh` already relies
// on for this exact purpose — no new RomM API usage, just reused as a
// connectivity probe for the Server Configuration screen's "Testar ligação"
// button. The user identity itself is discarded; only the error (nil on
// success) matters here.
//
// opts is always empty in newConfigScreen's real call (production never
// opts out of rommclient's http:// rejection — SECURITY.md section 2,
// identical to sync_controller.go's newRealEngine); it exists only so this
// function's tests can pass rommclient.WithAllowInsecureTransport() to
// exercise a real round-trip against an httptest.Server, the same pattern
// internal/rommclient's own tests use (see its newTestClient helper).
func testRomMConnection(ctx context.Context, cfg *rommclient.Config, opts ...rommclient.Option) error {
	client, err := rommclient.NewClientFromConfig(cfg, opts...)
	if err != nil {
		return err
	}
	_, err = client.CurrentUser(ctx)
	return err
}

// newConfigScreen builds the Server Configuration screen (INT01.2): RomM
// server URL, Client API Token (masked), a "Testar ligação" connectivity
// check, the registered device ID (read-only — only EnsureDevice sets it,
// never hand-edited here), and the list of configured accounts (read-only;
// adding/removing accounts is `arksync config users ...`'s job, not this
// screen's — see DOC-INT01.md section 3). Save validates and writes via
// rommclient.SaveConfig, which keeps the 0600 permission/validation
// guarantees in one place (SECURITY.md section 1) instead of this screen
// re-deriving them.
//
// Promoted from a modal dialog to its own persistent tab (2026-11-01, at
// the user's explicit request to mirror docs-work/gui-inspiration/
// template.html's screen set more closely: Sync Workspace, Server
// Configuration, Session Logs — see DOC-INT01.md section 2) — the
// underlying load/validate/save logic above is unchanged from the dialog
// version, only how it's presented.
func newConfigScreen(nav navigator) fyne.CanvasObject {
	cfg, err := loadConfigForDialog()
	if err != nil {
		dialog.ShowError(err, nav.Window())
		cfg = &rommclient.Config{}
	}

	urlEntry := widget.NewEntry()
	urlEntry.SetText(cfg.URL)
	urlEntry.SetPlaceHolder("https://romm.exemplo.lan")

	// Password: true means the token is never rendered in plain text on
	// screen (SECURITY.md section 1) — the same rule that keeps it out of
	// logs/errors elsewhere in this project.
	tokenEntry := widget.NewPasswordEntry()
	tokenEntry.SetText(cfg.Token)

	connectionStatus := widget.NewLabel("Ainda não testado nesta sessão.")

	testButton := widget.NewButtonWithIcon("Testar ligação", theme.ComputerIcon(), nil)
	testButton.OnTapped = func() {
		testButton.Disable()
		connectionStatus.Importance = widget.MediumImportance
		connectionStatus.SetText("A testar...")

		testCfg := &rommclient.Config{URL: urlEntry.Text, Token: tokenEntry.Text}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), testConnectionTimeout)
			defer cancel()
			err := testRomMConnection(ctx, testCfg)
			fyne.Do(func() {
				if err != nil {
					connectionStatus.Importance = widget.DangerImportance
					connectionStatus.SetText(plainLanguageConfigError(err))
				} else {
					connectionStatus.Importance = widget.SuccessImportance
					connectionStatus.SetText("Ligação estabelecida com sucesso.")
				}
				connectionStatus.Refresh()
				testButton.Enable()
				testConnectionDone()
			})
		}()
	}

	saveFeedback := widget.NewLabel("")

	saveButton := widget.NewButtonWithIcon("Guardar", theme.DocumentSaveIcon(), nil)
	saveButton.Importance = widget.HighImportance
	saveButton.OnTapped = func() {
		url := urlEntry.Text
		token := tokenEntry.Text
		if err := validateConfigFormInput(url, token); err != nil {
			saveFeedback.Importance = widget.DangerImportance
			saveFeedback.SetText(plainLanguageConfigError(err))
			saveFeedback.Refresh()
			return
		}

		cfg.URL = url
		cfg.Token = token

		path, err := rommclient.DefaultConfigPath()
		if err == nil {
			err = rommclient.SaveConfig(path, cfg)
		}
		if err != nil {
			saveFeedback.Importance = widget.DangerImportance
			saveFeedback.SetText(plainLanguageConfigError(err))
			saveFeedback.Refresh()
			return
		}
		saveFeedback.Importance = widget.SuccessImportance
		saveFeedback.SetText("Configuração guardada.")
		saveFeedback.Refresh()
	}

	serverForm := widget.NewForm(
		widget.NewFormItem("URL do servidor", urlEntry),
		widget.NewFormItem("Token de acesso", tokenEntry),
	)
	serverCardBody := container.NewVBox(
		serverForm,
		container.NewBorder(nil, nil, nil, testButton, connectionStatus),
		container.NewBorder(nil, nil, nil, saveButton, saveFeedback),
	)
	serverCard := newCard("Servidor RomM e autenticação", nil, serverCardBody)

	accountsCard := newCard("Contas configuradas", nil, newAccountsTable(cfg))

	deviceIDText := cfg.DeviceID
	if deviceIDText == "" {
		deviceIDText = "(ainda não registado — acontece automaticamente na primeira sincronização)"
	}
	deviceIDLabel := widget.NewLabel(deviceIDText)
	deviceIDLabel.Wrapping = fyne.TextWrapWord
	deviceCard := newCard("Dispositivo registado", nil, newFactRow("ID do dispositivo:", deviceIDLabel))

	return container.NewVScroll(container.NewVBox(serverCard, accountsCard, deviceCard))
}

// newAccountsTable renders cfg's configured RomM accounts as a small
// read-only grid (username / status / default), the Configuration screen's
// equivalent of template.html's "Configured User Accounts" table. A
// Config's "default" account isn't a field on Account itself — it's
// whichever entry's Username matches cfg.ActiveUsername (see
// Config.ResolveSyncAccount). Adding/removing accounts is deliberately not
// exposed here — see newConfigScreen's doc comment.
func newAccountsTable(cfg *rommclient.Config) fyne.CanvasObject {
	if len(cfg.Accounts) == 0 {
		return widget.NewLabel("Nenhuma conta adicional configurada.")
	}

	rows := []fyne.CanvasObject{newSimpleTableHeader("Conta", "Estado", "Predefinida")}
	for _, a := range cfg.Accounts {
		status := "Configurada"
		statusImportance := widget.SuccessImportance
		if !a.HasToken() {
			status = "Sem token"
			statusImportance = widget.WarningImportance
		}
		statusLabel := widget.NewLabel(status)
		statusLabel.Importance = statusImportance

		isDefault := a.Username == cfg.ActiveUsername
		defaultText := "—"
		defaultImportance := widget.LowImportance
		if isDefault {
			defaultText = "Predefinida"
			defaultImportance = widget.HighImportance
		}
		defaultLabel := widget.NewLabel(defaultText)
		defaultLabel.Importance = defaultImportance

		rows = append(rows, container.New(
			layout.NewGridLayoutWithColumns(3),
			widget.NewLabel(a.Username), statusLabel, defaultLabel,
		))
	}
	return container.NewVBox(rows...)
}

// plainLanguageConfigError strips rommclient's internal error prefixes
// ("rommclient: config is missing...") so the dialog never shows raw
// package-qualified error text to a non-technical user (INT01.5). The
// underlying message is already short and specific, so this only trims the
// prefix rather than rewriting the whole sentence.
func plainLanguageConfigError(err error) string {
	const prefix = "rommclient: "
	msg := err.Error()
	if len(msg) > len(prefix) && msg[:len(prefix)] == prefix {
		return msg[len(prefix):]
	}
	return msg
}
