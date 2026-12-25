package rommclient

import (
	"context"
	"net/http"

	"arksync/internal/model"
)

// apiSyncMode is the value this project always sends as DeviceCreatePayload
// sync_mode: RomM's confirmed DeviceSyncMode enum has three values
// ("api"/"file_transfer"/"push_pull" — docs-work/romm-openapi-reference.json
// components.schemas.SyncMode), and this project's whole design (per-call
// negotiate/upload/download, driven entirely by internal/syncengine) assumes
// "api" mode specifically. The other two modes are not used by this client.
const apiSyncMode = "api"

// registerDeviceRequest is the wire body for POST /api/devices — a subset of
// the real DeviceCreatePayload (confirmed via
// docs-work/romm-openapi-reference.json): "name" and "sync_mode" are the
// only fields this client sets. DeviceCreatePayload has several more
// optional fields (platform, client, client_version, ip_address,
// mac_address, hostname, sync_config, capabilities, allow_existing,
// allow_duplicate, reset_syncs) that are nice-to-have, not required for
// correctness, and are left unset (RomM applies its own defaults for them).
type registerDeviceRequest struct {
	Name     string `json:"name"`
	SyncMode string `json:"sync_mode"`
}

// registerDeviceResponse is the wire body RomM returns from POST
// /api/devices — confirmed shape (DeviceCreateResponse):
// {device_id, name, created_at}. Only device_id is consumed by this client.
type registerDeviceResponse struct {
	DeviceID string `json:"device_id"`
}

// RegisterDevice registers this installation with the RomM server, per
// step 1 of the Device Sync Protocol (POST /api/devices). It should be
// called once per installation; the returned model.Device.ID should be
// persisted (e.g. in Config.DeviceID) and reused for all future syncs
// rather than re-registering every run.
//
// deviceName is a human-readable label for this installation (e.g. the
// machine's hostname), sent as DeviceCreatePayload.name.
//
// The returned model.Device has SessionID left at its zero value (0): a
// session_id is minted by Negotiate, not by registration.
func (c *Client) RegisterDevice(ctx context.Context, deviceName string) (model.Device, error) {
	var resp registerDeviceResponse
	err := c.do(ctx, "RegisterDevice", requestOptions{
		method:   http.MethodPost,
		path:     "/api/devices",
		jsonBody: registerDeviceRequest{Name: deviceName, SyncMode: apiSyncMode},
	}, &resp, nil)
	if err != nil {
		return model.Device{}, err
	}
	return model.Device{ID: resp.DeviceID}, nil
}
