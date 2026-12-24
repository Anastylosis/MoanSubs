package main

import (
	"context"
	"fmt"
	"strings"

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

// requestResult is the "request" mode's output.
type requestResult struct {
	Lang   string `json:"lang"`
	People int    `json:"people"`
	// Available means there is one already, at URL, and nothing was asked.
	Available bool   `json:"available"`
	URL       string `json:"url,omitempty"`
}

// request handles mode "request": ask for a subtitle in lang. The title goes
// along only when withTitle is set, because the server shows it to everyone.
func (a *app) request(ctx context.Context, sceneID, lang string, withTitle bool) (any, error) {
	if a.ms.Token == "" {
		return nil, fmt.Errorf("set an upload token in the plugin settings to ask for a subtitle")
	}
	lang = strings.TrimSpace(lang)
	if sceneID == "" || lang == "" {
		return nil, fmt.Errorf("request: missing scene_id or lang")
	}
	scene, found, err := a.findScene(ctx, sceneID)
	if err == nil && !found {
		err = fmt.Errorf("scene %s not found", sceneID)
	}
	if err != nil {
		return nil, err
	}
	oh, ph, durationMs, _, _, err := sceneKeys(scene)
	if err != nil {
		return nil, err
	}

	req := client.SubtitleRequest{OSHash: oh.String(), DurationMs: durationMs, Lang: lang}
	if ph != nil {
		req.PHash = ph.String()
	}
	if withTitle {
		req.Title = scene.Title
	}
	var res *client.SubtitleRequestResult
	err = a.withRetry(ctx, func() error {
		var rerr error
		res, rerr = a.ms.RequestSubtitle(ctx, req)
		return rerr
	})
	if err != nil {
		return nil, err
	}
	out := requestResult{Lang: res.Lang, People: res.People, Available: res.Available}
	if res.Available && res.ReleaseID > 0 {
		out.URL = fmt.Sprintf("%s/release/%d", a.ms.BaseURL, res.ReleaseID)
	}
	return out, nil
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
