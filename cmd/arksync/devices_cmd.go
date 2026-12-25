package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"arksync/internal/i18n"
)

// defaultDeviceName mirrors internal/syncengine.New's own default device
// label ("arksync", set when no syncengine.WithDeviceName option is
// given) — duplicated here only as a display value for `devices`, never fed
// back into syncengine. If that default ever changes, this constant needs
// updating by hand; not worth adding an exported getter to syncengine just
// for this display purpose.
const defaultDeviceName = "arksync"

// cmdDevices implements LIN01.1's `devices` command: show the locally
// configured device (ID + the name this installation would register under).
//
// There is deliberately no attempt to call a RomM "list devices" endpoint
// here: internal/rommclient does not implement one yet (the real API has
// GET /api/devices per docs-work/DOC-SYN01.md section 10, but building that
// client method is out of this task's scope — see docs-work/DOC-LIN01.md's
// "Known gap" note). This command only ever reports what is in the local
// config file.
func cmdDevices(args []string, stdout, stderr io.Writer) int {
	t := i18n.T()
	fs := flag.NewFlagSet("devices", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath string
	var jsonOutput bool
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	fs.BoolVar(&jsonOutput, "json", false, t.FlagJSONUsage)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	_, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitURL)
		return ExitConfigError
	}

	registered := cfg.DeviceID != ""

	if jsonOutput {
		out := map[string]any{
			"device_id":   cfg.DeviceID,
			"registered":  registered,
			"device_name": defaultDeviceName,
		}
		_ = writeJSON(stdout, out)
		return ExitSuccess
	}

	if registered {
		fmt.Fprintf(stdout, t.LineDeviceIDFmt+"\n", cfg.DeviceID)
	} else {
		fmt.Fprintln(stdout, t.LineDeviceIDNoneYet)
	}
	fmt.Fprintf(stdout, t.LineDeviceNameFmt+"\n", defaultDeviceName)
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, t.NoteDeviceListingUnavailable1)
	fmt.Fprintln(stdout, t.NoteDeviceListingUnavailable2)
	return ExitSuccess
}
