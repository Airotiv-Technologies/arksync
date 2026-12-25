package rommclient

import (
	"context"
	"net/http"
)

// User is one RomM account, as returned by GET /api/users/me or GET
// /api/users — just the fields arksync actually needs. RomM's real
// UserSchema (docs-work/romm-openapi-reference.json) carries 15+ other
// fields (role, avatar, oauth scopes, ...) arksync has no use for.
type User struct {
	ID       int64
	Username string
}

type userWire struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// CurrentUser calls GET /api/users/me — the identity whoever holds this
// Client's token belongs to. A RomM token is permanently bound to one user
// (there is no way to act as a different user with the same token — see
// docs-work/romm-user-separation.md), so this is how a newly added token
// gets labeled with its real username instead of the human typing one, and
// how a token someone claims is "user X"'s gets confirmed before being
// saved under that name.
func (c *Client) CurrentUser(ctx context.Context) (User, error) {
	var resp userWire
	err := c.do(ctx, "CurrentUser", requestOptions{
		method: http.MethodGet,
		path:   "/api/users/me",
	}, &resp, nil)
	if err != nil {
		return User{}, err
	}
	return User{ID: resp.ID, Username: resp.Username}, nil
}

// ListUsers calls GET /api/users — every RomM account on the server. It
// only succeeds if this Client's token belongs to a user with RomM's
// "users.read" scope (effectively an admin-ish role); a 401/403 here isn't
// a sync-blocking failure for arksync, it just means this particular token
// can't discover other accounts on its own — callers treat it as
// best-effort, not required (see cmd/arksync's "config users refresh" and
// the TUI's config init flow).
func (c *Client) ListUsers(ctx context.Context) ([]User, error) {
	var resp []userWire
	err := c.do(ctx, "ListUsers", requestOptions{
		method: http.MethodGet,
		path:   "/api/users",
	}, &resp, nil)
	if err != nil {
		return nil, err
	}
	users := make([]User, 0, len(resp))
	for _, u := range resp {
		users = append(users, User{ID: u.ID, Username: u.Username})
	}
	return users, nil
}
