package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"

	"golang.org/x/oauth2"

	"github.com/alexhokl/strava-cli/swagger"
)

// private_note is returned and accepted by the Strava API for the owner of an
// activity but it is not in the swagger definition, so the generated client
// neither reads nor sends it.

const privateNoteField = "private_note"

// readPrivateNote extracts private_note from the raw body of a
// GET /activities/{id} response returned by the generated client.
func readPrivateNote(resp *http.Response) (string, error) {
	if resp == nil || resp.Body == nil {
		return "", nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read activity response: %v", err)
	}
	var raw struct {
		PrivateNote *string `json:"private_note"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", fmt.Errorf("failed to parse activity response: %v", err)
	}
	if raw.PrivateNote == nil {
		return "", nil
	}
	return *raw.PrivateNote, nil
}

// updateActivityWithPrivateNote sends PUT /activities/{id} with the fields of
// activity plus private_note.
func updateActivityWithPrivateNote(
	ctx context.Context,
	config *swagger.Configuration,
	tokenSource oauth2.TokenSource,
	id int64,
	activity swagger.UpdatableActivity,
	privateNote string,
) error {
	fields, err := activity.ToMap()
	if err != nil {
		return fmt.Errorf("failed to build activity update: %v", err)
	}
	fields[privateNoteField] = privateNote
	payload, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("failed to encode activity update: %v", err)
	}

	baseURL, err := config.ServerURLWithContext(ctx, "ActivitiesAPIService.UpdateActivityById")
	if err != nil {
		return fmt.Errorf("failed to resolve API URL: %v", err)
	}
	url := fmt.Sprintf("%s/activities/%d", baseURL, id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("failed to create activity update request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := oauth2.NewClient(ctx, tokenSource).Do(req)
	if err != nil {
		return fmt.Errorf("failed to update activity: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to update activity: %s: %s", resp.Status, string(body))
	}
	return nil
}

// privateNoteConcurrency is the number of activities fetched at once when
// collecting private notes; each activity costs one API request either way.
const privateNoteConcurrency = 5

// fetchPrivateNotes returns the private note of each of ids, in the same
// order. The list endpoint does not return private_note, so each activity is
// fetched with GET /activities/{id}.
func fetchPrivateNotes(client *swagger.APIClient, auth context.Context, ids []int64) ([]string, error) {
	notes := make([]string, len(ids))
	errs := make([]error, len(ids))
	sem := make(chan struct{}, privateNoteConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id int64) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			_, resp, err := client.ActivitiesAPI.GetActivityById(auth, id).
				IncludeAllEfforts(false).
				Execute()
			if err != nil {
				errs[i] = fmt.Errorf("failed to fetch private note of activity %d: %v", id, err)
				return
			}
			notes[i], errs[i] = readPrivateNote(resp)
		}(i, id)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return notes, nil
}
