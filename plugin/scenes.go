package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	stash "github.com/Anastylosis/stash-go"
)

// sceneSelection is every scene field the plugin reads. stash-go's own
// selection names fields only the newest Stash has, and Stash rejects the
// whole query over one it lacks; the plugin runs on whatever its user has.
const sceneSelection = `
	id
	title
	date
	files { path duration fingerprints { type value } }
	performers { name }
	studio { name }
	stash_ids { endpoint stash_id }`

func (a *app) findScene(ctx context.Context, id string) (*stash.Scene, bool, error) {
	data, err := a.stash.Execute(ctx, `query($id: ID!) { findScene(id: $id) {`+sceneSelection+` } }`,
		map[string]any{"id": id})
	if err != nil {
		return nil, false, fmt.Errorf("finding scene %s: %w", id, err)
	}
	var r struct {
		FindScene *stash.Scene `json:"findScene"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, false, fmt.Errorf("decoding scene %s: %w", id, err)
	}
	if r.FindScene == nil {
		return nil, false, nil
	}
	r.FindScene.Date = fullDate(r.FindScene.Date)
	return r.FindScene, true, nil
}

// fullDate is date if it names a day. Stash also keeps "2014" and "2014-05",
// which the server refuses, along with the subtitle they came with.
func fullDate(date string) string {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return ""
	}
	return date
}

// findScenes returns one page of the whole library and its total.
func (a *app) findScenes(ctx context.Context, page, perPage int) ([]stash.Scene, int, error) {
	scenes, total, err := a.stash.FindScenesSelecting(ctx, stash.SceneFilter{}, sceneSelection, page, perPage)
	for i := range scenes {
		scenes[i].Date = fullDate(scenes[i].Date)
	}
	return scenes, total, err
}
