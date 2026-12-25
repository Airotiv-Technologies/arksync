package rommclient

import (
	"context"
	"fmt"
	"net/http"
)

// syncCompletePayloadWire is the real wire body for POST
// /api/sync/sessions/{session_id}/complete, confirmed via
// docs-work/romm-openapi-reference.json (SyncCompletePayload).
// play_sessions is an optional, separate play-session-ingest feature not
// used by this client — omitted entirely rather than sent as an empty list,
// matching the field's own nullable/optional schema.
type syncCompletePayloadWire struct {
	OperationsCompleted int `json:"operations_completed"`
	OperationsFailed    int `json:"operations_failed"`
}

// CompleteSession marks a sync session as finished:
//
//	POST /api/sync/sessions/{session_id}/complete
//
// Confirmed real shape: session_id is a path parameter (not a query
// parameter, as this client originally assumed) and the call requires a
// JSON body (SyncCompletePayload: operations_completed, operations_failed,
// optional play_sessions — the latter not sent by this client). The
// response (SyncCompleteResponse: {session, play_session_ingest}) is not
// modeled or inspected by this client beyond checking the call didn't
// error.
//
// Call this once after every planned action for the session (uploads,
// downloads+confirms) has been attempted — including when some actions
// failed, so the server's own session bookkeeping doesn't leave the session
// open indefinitely. operationsCompleted/operationsFailed should reflect
// the caller's actual execution counts (internal/syncengine passes its
// ExecuteResult.Succeeded/Failed).
func (c *Client) CompleteSession(ctx context.Context, sessionID int64, operationsCompleted, operationsFailed int) error {
	return c.do(ctx, "CompleteSession", requestOptions{
		method: http.MethodPost,
		path:   fmt.Sprintf("/api/sync/sessions/%d/complete", sessionID),
		jsonBody: syncCompletePayloadWire{
			OperationsCompleted: operationsCompleted,
			OperationsFailed:    operationsFailed,
		},
	}, nil, nil)
}
