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

// fitResult is the "fit" mode's output: what everybody said so far.
type fitResult struct {
	Fits    int `json:"fits"`
	Misfits int `json:"misfits"`
}

// fit handles mode "fit": whether a track made for another cut lined up with
// releaseID, the one the local file matched. value is 1, -1, or 0 to take the
// report back.
func (a *app) fit(ctx context.Context, trackID, releaseID, value int64) (any, error) {
	if a.ms.Token == "" {
		return nil, fmt.Errorf("set an upload token in the plugin settings to report a fit")
	}
	if trackID <= 0 || releaseID <= 0 || value < -1 || value > 1 {
		return nil, fmt.Errorf("fit: want track_id, release_id and a value of 1, -1 or 0")
	}
	var res fitResult
	err := a.withRetry(ctx, func() error {
		if value == 0 {
			return a.ms.RetractFit(ctx, trackID, releaseID)
		}
		var ferr error
		res.Fits, res.Misfits, ferr = a.ms.ReportFit(ctx, trackID, releaseID, value == 1)
		return ferr
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}
