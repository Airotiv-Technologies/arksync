package rommclient

import (
	"context"
	"net/http"
)

// Platform is one RomM-configured platform, the minimal shape SIN01.3's ROM
// upload needs: resolving a local platform slug (e.g. "snes", "psx") to the
// numeric platform_id the chunked upload API's x-upload-platform header
// requires. GET /api/roms (ROM.Platform, roms.go) also reports a platform_id
// per ROM, but only for platforms that already have at least one ROM in the
// library — uploading the first game for a brand-new platform needs this
// separate, unconditional listing.
type Platform struct {
	ID   int64
	Slug string
}

type platformWire struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
}

// ListPlatforms fetches every platform RomM is configured with via
// GET /api/platforms, confirmed against docs-work/romm-openapi-reference.json
// (PlatformSchema) to return a plain JSON array, not a paginated envelope
// like GET /api/roms.
func (c *Client) ListPlatforms(ctx context.Context) ([]Platform, error) {
	var resp []platformWire
	err := c.do(ctx, "ListPlatforms", requestOptions{
		method: http.MethodGet,
		path:   "/api/platforms",
	}, &resp, nil)
	if err != nil {
		return nil, err
	}
	platforms := make([]Platform, 0, len(resp))
	for _, p := range resp {
		platforms = append(platforms, Platform{ID: p.ID, Slug: p.Slug})
	}
	return platforms, nil
}
