package main

import (
	"context"
	"fmt"

	"github.com/Anastylosis/MoanSubs/client"
)

// preview handles mode "preview": a few lines of a track, timed as the
// download would be. It is anonymous and does not count as a download.
func (a *app) preview(ctx context.Context, trackID, forRelease int64) (any, error) {
	if trackID <= 0 {
		return nil, fmt.Errorf("preview: missing track_id")
	}
	var p *client.Preview
	err := a.withRetry(ctx, func() error {
		var perr error
		p, perr = a.ms.PreviewTrack(ctx, trackID, forRelease)
		return perr
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}
