package main

import (
	"context"
	"encoding/json"
	"fmt"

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
	return r.FindScene, r.FindScene != nil, nil
}

// findScenes returns one page of the whole library and its total.
func (a *app) findScenes(ctx context.Context, page, perPage int) ([]stash.Scene, int, error) {
	return a.stash.FindScenesSelecting(ctx, stash.SceneFilter{}, sceneSelection, page, perPage)
}
