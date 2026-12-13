package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexhokl/strava-cli/swagger"
)

func TestValidateListOptions(t *testing.T) {
	tests := []struct {
		format  string
		wantErr bool
	}{
		{"table", false},
		{"json", false},
		{"", true},
		{"csv", true},
		{"JSON", true},
	}
	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			err := validateListOptions(&listOptions{format: tt.format})
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid format")
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestListCommandRejectsInvalidFormat(t *testing.T) {
	isolateEnvironment(t)
	server := newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, `[]`)
	})

	_, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment", "--format", "xml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid format: xml")
	assert.Empty(t, server.recorded())
}

// summaryActivitiesJSON returns a JSON array of n activities with ids from
// first.
func summaryActivitiesJSON(first, n int) string {
	items := make([]string, n)
	for i := range items {
		id := first + i
		items[i] = fmt.Sprintf(`{"id":%d,"name":"Activity %d","start_date":"2024-05-01T06:00:00Z","total_photo_count":%d}`, id, id, i)
	}
	return "[" + strings.Join(items, ",") + "]"
}

func TestFetchActivities(t *testing.T) {
	tests := []struct {
		name         string
		limit        int32
		available    int
		wantCount    int
		wantPerPages []string
	}{
		{"single page", 10, 1000, 10, []string{"10"}},
		{"fewer than requested", 10, 4, 4, []string{"10"}},
		{"exactly max page", 200, 1000, 200, []string{"200"}},
		{"several pages", 450, 1000, 450, []string{"200", "200", "50"}},
		{"runs out on second page", 450, 230, 230, []string{"200", "200"}},
		{"zero limit", 0, 1000, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var perPages []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				perPages = append(perPages, r.URL.Query().Get("per_page"))
				// pages are 200 activities long except where per_page is smaller
				start := (page - 1) * int(maxPerPage)
				n := min(perPage, max(tt.available-start, 0))
				writeJSON(w, http.StatusOK, summaryActivitiesJSON(start+1, n))
			}))
			t.Cleanup(server.Close)
			config := swagger.NewConfiguration()
			config.Servers = swagger.ServerConfigurations{{URL: server.URL}}

			activities, err := fetchActivities(swagger.NewAPIClient(config), context.Background(), tt.limit)
			require.NoError(t, err)
			assert.Len(t, activities, tt.wantCount)
			assert.Equal(t, tt.wantPerPages, perPages)
			for i, a := range activities {
				assert.Equal(t, int64(i+1), a.GetId())
			}
		})
	}
}

func TestFetchActivitiesError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusTooManyRequests, `{"message":"Rate Limit Exceeded"}`)
	}))
	t.Cleanup(server.Close)
	config := swagger.NewConfiguration()
	config.Servers = swagger.ServerConfigurations{{URL: server.URL}}

	_, err := fetchActivities(swagger.NewAPIClient(config), context.Background(), 5)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "429")
}

// activityListHandler serves the activity list and GET /activities/{id}
// with a private note per activity.
func activityListHandler(notes map[string]string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v3/athlete/activities":
			writeJSON(w, http.StatusOK, `[`+
				`{"id":1,"name":"Morning Ride","start_date":"2024-05-01T06:00:00Z","total_photo_count":2},`+
				`{"id":2,"name":"Evening Run","start_date":"2024-05-02T18:00:00Z","total_photo_count":0}]`)
		case strings.HasPrefix(r.URL.Path, "/api/v3/activities/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v3/activities/")
			note, err := json.Marshal(notes[id])
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, `{}`)
				return
			}
			writeJSON(w, http.StatusOK, `{"id":`+id+`,"private_note":`+string(note)+`}`)
		default:
			writeJSON(w, http.StatusNotFound, `{}`)
		}
	}
}

func TestListActivities(t *testing.T) {
	t.Run("table", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, activityListHandler(map[string]string{"1": "legs\n  heavy", "2": ""}))

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "activity", "--limit", "5")
		require.NoError(t, err)
		assert.Contains(t, out, "PRIVATE NOTE")
		assert.Contains(t, out, "Morning Ride")
		assert.Contains(t, out, "Evening Run")
		assert.Contains(t, out, "legs heavy")

		var listRequests int
		for _, r := range server.recorded() {
			assert.Equal(t, "www.strava.com", r.host)
			assert.Equal(t, "Bearer test-access", r.auth)
			if r.path == "/api/v3/athlete/activities" {
				listRequests++
				assert.Equal(t, "5", r.query.Get("per_page"))
				assert.Equal(t, "1", r.query.Get("page"))
			}
		}
		assert.Equal(t, 1, listRequests)
		assert.Len(t, server.recorded(), 3)
	})

	t.Run("json", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, activityListHandler(map[string]string{"1": "note one"}))

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "activities", "--format", "json")
		require.NoError(t, err)
		var items []map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(out), &items))
		require.Len(t, items, 2)
		assert.Equal(t, "Morning Ride", items[0]["name"])
		assert.Equal(t, "note one", items[0]["private_note"])
		assert.Equal(t, "Evening Run", items[1]["name"])
		assert.Equal(t, "", items[1]["private_note"])
	})

	t.Run("list error", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusUnauthorized, `{"message":"Authorization Error"}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "activity")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "401")
		assert.Empty(t, out)
	})

	t.Run("private note error", func(t *testing.T) {
		isolateEnvironment(t)
		list := activityListHandler(nil)
		newFakeStrava(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v3/activities/2" {
				writeJSON(w, http.StatusNotFound, `{"message":"Record Not Found"}`)
				return
			}
			list(w, r)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "activity")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "activity 2")
		assert.Empty(t, out)
	})
}

func TestListSegments(t *testing.T) {
	segments := `[` +
		`{"id":101,"name":"Hill Climb","country":"Hong Kong","distance":2000,"elevation_high":150,"elevation_low":50},` +
		`{"id":102,"name":"Flat Sprint","country":"Japan","distance":500,"elevation_high":10,"elevation_low":10}]`

	t.Run("table", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v3/segments/starred" {
				writeJSON(w, http.StatusOK, segments)
				return
			}
			writeJSON(w, http.StatusNotFound, `{}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment")
		require.NoError(t, err)
		lines := strings.Split(strings.TrimSpace(out), "\n")
		require.GreaterOrEqual(t, len(lines), 3)
		assert.Contains(t, out, "AVERAGE GRADIENT")
		assert.Equal(t, []string{"101", "Hong Kong", "Hill Climb", "2.0", "100", "5.00"}, tableCells(findLine(lines, "101")))
		assert.Equal(t, []string{"102", "Japan", "Flat Sprint", "0.5", "0", "0.00"}, tableCells(findLine(lines, "102")))

		requests := server.recorded()
		require.Len(t, requests, 1)
		assert.Equal(t, "www.strava.com", requests[0].host)
		assert.Equal(t, "100", requests[0].query.Get("per_page"))
		assert.Equal(t, "1", requests[0].query.Get("page"))
	})

	t.Run("json", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, segments)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segments", "--format", "json")
		require.NoError(t, err)
		var items []map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(out), &items))
		require.Len(t, items, 2)
		assert.Equal(t, "Hill Climb", items[0]["name"])
		assert.Equal(t, float64(102), items[1]["id"])
	})

	t.Run("api error", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusInternalServerError, `{"message":"error"}`)
		})

		_, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "500")
	})
}

func TestListSegmentEfforts(t *testing.T) {
	efforts := `[` +
		`{"id":1,"start_date":"2024-03-01T07:00:00Z","elapsed_time":125,"average_watts":250.4,` +
		`"average_cadence":90.6,"average_heartrate":150.2,"max_heartrate":171,"segment":{"id":7,"name":"Hill Climb"}},` +
		`{"id":2,"start_date":"2024-04-02T07:00:00Z","elapsed_time":3725,"average_watts":180,` +
		`"average_cadence":80,"average_heartrate":140,"max_heartrate":160,"segment":{"id":7,"name":"Hill Climb"}}]`

	t.Run("table", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v3/segment_efforts" {
				writeJSON(w, http.StatusOK, efforts)
				return
			}
			writeJSON(w, http.StatusNotFound, `{}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment-effort", "--id", "7")
		require.NoError(t, err)
		lines := strings.Split(strings.TrimSpace(out), "\n")
		assert.Equal(t, "Segment: Hill Climb", lines[0])
		assert.Equal(t, []string{"2024-03-01", "2m5s", "250", "91", "150", "171"}, tableCells(findLine(lines, "2024-03-01")))
		assert.Equal(t, []string{"2024-04-02", "1h2m5s", "180", "80", "140", "160"}, tableCells(findLine(lines, "2024-04-02")))

		requests := server.recorded()
		require.Len(t, requests, 1)
		assert.Equal(t, "www.strava.com", requests[0].host)
		assert.Equal(t, "7", requests[0].query.Get("segment_id"))
		assert.Equal(t, "100", requests[0].query.Get("per_page"))
		assert.True(t, strings.HasPrefix(requests[0].query.Get("start_date_local"), "2022-01-01"),
			requests[0].query.Get("start_date_local"))
		assert.NotEmpty(t, requests[0].query.Get("end_date_local"))
	})

	t.Run("no efforts", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, `[]`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment-efforts", "--id", "7")
		require.NoError(t, err)
		assert.NotContains(t, out, "Segment:")
		assert.Contains(t, out, "DURATION")
	})

	t.Run("json", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, efforts)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment-effort", "--id", "7", "--format", "json")
		require.NoError(t, err)
		var items []map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(out), &items))
		require.Len(t, items, 2)
		assert.Equal(t, float64(125), items[0]["elapsed_time"])
	})

	t.Run("api error", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusNotFound, `{"message":"Record Not Found"}`)
		})

		_, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment-effort", "--id", "7")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "404")
	})

	t.Run("id is required", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, `[]`)
		})

		_, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "list", "segment-effort")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "id")
		assert.Empty(t, server.recorded())
	})
}

// tableCells splits a rendered table row into its trimmed cells.
func tableCells(line string) []string {
	cells := strings.Split(line, "│")
	for i, c := range cells {
		cells[i] = strings.TrimSpace(c)
	}
	return cells
}

// findLine returns the first line starting with prefix, ignoring leading
// spaces.
func findLine(lines []string, prefix string) string {
	for _, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), prefix) {
			return l
		}
	}
	return ""
}
