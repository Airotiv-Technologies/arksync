package main

// Exit codes (LIN01.4). This is the entire, documented set arksync ever
// returns — see docs-work/DOC-LIN01.md's exit code table for the full
// rationale behind each one. Scripts driving this CLI (including VIG01's
// future watcher) should match on these exact values rather than just
// "zero vs. nonzero."
const (
	// ExitSuccess means the command completed with no unresolved issues.
	// For `sync`, this also covers a dry-run (nothing was ever going to be
	// executed) and a run where every action succeeded or was legitimately
	// skipped (e.g. an unmatched save, or a conflict the user chose to
	// skip).
	ExitSuccess = 0

	// ExitGeneralError is the catch-all for everything that doesn't fit a
	// more specific category below: an unexpected internal error, invalid
	// flag combinations/values (e.g. a bad --on-conflict value or an
	// unrecognized `watch install --on-insert` value), one or more
	// individual sync actions failing during Execute (corrupted download
	// rejected, local file changed mid-sync, etc.), or `watch
	// install`/`watch uninstall`/`watch run` failing to install/remove/run
	// the systemd --user service.
	ExitGeneralError = 1

	// ExitConfigError means the problem is with this installation's local
	// setup, not the network or a specific sync conflict: a missing or
	// invalid credential config file, a config file with unsafe
	// permissions, a rejected plain http:// RomM URL (rommclient's own
	// scheme enforcement), or (by deliberate choice — see
	// docs-work/DOC-LIN01.md) a failure to locate the EASYROMS card when
	// --card wasn't given. The fix is always something the user configures
	// locally, not a network retry.
	ExitConfigError = 2

	// ExitNetworkError means a call to the RomM API failed at the
	// transport/protocol level: *rommclient.APIError of kind auth,
	// network, timeout, server, client, response-too-large,
	// redirect-refused, or TLS-verification. The underlying error message
	// (already redacted by rommclient) explains which.
	ExitNetworkError = 3

	// ExitConflictsUnresolved means `sync` found one or more real conflicts
	// (both sides changed) and could not resolve them non-interactively:
	// concretely, --on-conflict=ask (the default) was in effect but stdin
	// is not a terminal, so prompting would hang forever on an answer that
	// can never arrive. arksync detects this case up front and fails
	// clearly instead of hanging — see docs-work/DOC-LIN01.md.
	ExitConflictsUnresolved = 4
)
