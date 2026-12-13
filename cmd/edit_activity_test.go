package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/alexhokl/strava-cli/swagger"
)

func strPtr(s string) *string { return &s }

func TestMergeActivityFields(t *testing.T) {
	current := activityFields{name: "Ride", description: "Desc", privateNote: "Note"}
	tests := []struct {
		name        string
		changes     activityFieldChanges
		want        activityFields
		wantChanged bool
	}{
		{"no changes", activityFieldChanges{}, current, false},
		{"name only", activityFieldChanges{name: strPtr("New")}, activityFields{"New", "Desc", "Note"}, true},
		{"private note only", activityFieldChanges{privateNote: strPtr("Secret")}, activityFields{"Ride", "Desc", "Secret"}, true},
		{"empty clears description", activityFieldChanges{description: strPtr("")}, activityFields{"Ride", "", "Note"}, true},
		{
			"all fields",
			activityFieldChanges{name: strPtr("N"), description: strPtr("D"), privateNote: strPtr("P")},
			activityFields{"N", "D", "P"},
			true,
		},
		{
			"same as current",
			activityFieldChanges{name: strPtr("Ride"), description: strPtr("Desc"), privateNote: strPtr("Note")},
			current,
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, changed := mergeActivityFields(current, tt.changes)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantChanged, changed)
		})
	}
}

func TestActivityFieldChangesAny(t *testing.T) {
	assert.False(t, activityFieldChanges{}.any())
	assert.True(t, activityFieldChanges{name: strPtr("")}.any())
	assert.True(t, activityFieldChanges{description: strPtr("")}.any())
	assert.True(t, activityFieldChanges{privateNote: strPtr("")}.any())
}

func TestBuildUpdatableActivity(t *testing.T) {
	activity := swagger.DetailedActivity{}
	activity.SetName("Old name")
	activity.SetDescription("Old description")
	activity.SetCommute(true)
	activity.SetTrainer(true)
	activity.SetHideFromHome(true)
	activity.SetType(swagger.ACTIVITYTYPE_RIDE)
	activity.SetSportType(swagger.SPORTTYPE_RIDE)
	activity.SetGearId("b123")

	got := buildUpdatableActivity(&activity, activityFields{name: "New name", description: "New description"})
	assert.Equal(t, "New name", got.GetName())
	assert.Equal(t, "New description", got.GetDescription())
	assert.True(t, got.GetCommute())
	assert.True(t, got.GetTrainer())
	assert.True(t, got.GetHideFromHome())
	assert.Equal(t, swagger.ACTIVITYTYPE_RIDE, got.GetType())
	assert.Equal(t, swagger.SPORTTYPE_RIDE, got.GetSportType())
	assert.Equal(t, "b123", got.GetGearId())
}

// activityServer serves GET and PUT /api/v3/activities/42 and records PUT
// bodies.
type activityServer struct {
	*httptest.Server
	getStatus int
	putStatus int
	puts      []map[string]interface{}
}

func newActivityServer(t *testing.T) *activityServer {
	t.Helper()
	s := &activityServer{getStatus: http.StatusOK, putStatus: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/activities/42" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(s.getStatus)
			if s.getStatus == http.StatusOK {
				_, _ = w.Write([]byte(`{"id":42,"name":"Ride","description":"Desc","private_note":"Note",` +
					`"sport_type":"Ride","type":"Ride","gear_id":"b123","commute":true}`))
			}
		case http.MethodPut:
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			s.puts = append(s.puts, body)
			w.WriteHeader(s.putStatus)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *activityServer) config() *swagger.Configuration {
	config := swagger.NewConfiguration()
	config.Servers = swagger.ServerConfigurations{{URL: s.URL + "/api/v3"}}
	return config
}

var testTokenSource = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"})

func TestUpdateActivityFields(t *testing.T) {
	t.Run("private note only keeps other fields", func(t *testing.T) {
		s := newActivityServer(t)
		updated, err := updateActivityFields(context.Background(), s.config(), testTokenSource, 42,
			activityFieldChanges{privateNote: strPtr("Secret")})
		require.NoError(t, err)
		assert.True(t, updated)
		require.Len(t, s.puts, 1)
		body := s.puts[0]
		assert.Equal(t, "Ride", body["name"])
		assert.Equal(t, "Desc", body["description"])
		assert.Equal(t, "Secret", body["private_note"])
		assert.Equal(t, "Ride", body["sport_type"])
		assert.Equal(t, "b123", body["gear_id"])
		assert.Equal(t, true, body["commute"])
	})

	t.Run("empty description clears it", func(t *testing.T) {
		s := newActivityServer(t)
		updated, err := updateActivityFields(context.Background(), s.config(), testTokenSource, 42,
			activityFieldChanges{description: strPtr("")})
		require.NoError(t, err)
		assert.True(t, updated)
		require.Len(t, s.puts, 1)
		assert.Equal(t, "", s.puts[0]["description"])
		assert.Equal(t, "Note", s.puts[0]["private_note"])
	})

	t.Run("unchanged values send no update", func(t *testing.T) {
		s := newActivityServer(t)
		updated, err := updateActivityFields(context.Background(), s.config(), testTokenSource, 42,
			activityFieldChanges{name: strPtr("Ride"), privateNote: strPtr("Note")})
		require.NoError(t, err)
		assert.False(t, updated)
		assert.Empty(t, s.puts)
	})
}

func TestUpdateActivityFieldsError(t *testing.T) {
	t.Run("get fails", func(t *testing.T) {
		s := newActivityServer(t)
		s.getStatus = http.StatusNotFound
		updated, err := updateActivityFields(context.Background(), s.config(), testTokenSource, 42,
			activityFieldChanges{name: strPtr("New")})
		require.Error(t, err)
		assert.False(t, updated)
		assert.Empty(t, s.puts)
	})

	t.Run("put fails", func(t *testing.T) {
		s := newActivityServer(t)
		s.putStatus = http.StatusInternalServerError
		updated, err := updateActivityFields(context.Background(), s.config(), testTokenSource, 42,
			activityFieldChanges{name: strPtr("New")})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "500")
		assert.False(t, updated)
	})
}

func TestFetchActivityFields(t *testing.T) {
	s := newActivityServer(t)
	activity, fields, err := fetchActivityFields(context.Background(), s.config(), testTokenSource, 42)
	require.NoError(t, err)
	assert.Equal(t, int64(42), activity.GetId())
	assert.Equal(t, activityFields{name: "Ride", description: "Desc", privateNote: "Note"}, fields)
}

func TestEditActivityChangesFromFlags(t *testing.T) {
	for _, name := range []string{"id", flagActivityName, flagActivityDescription, flagActivityPrivateNote} {
		assert.NotNil(t, editActivityCmd.Flags().Lookup(name), name)
	}

	tests := []struct {
		name            string
		args            []string
		wantName        *string
		wantDescription *string
		wantPrivateNote *string
	}{
		{"no flags", []string{"--id", "42"}, nil, nil, nil},
		{"name", []string{"--id", "42", "--name", "New"}, strPtr("New"), nil, nil},
		{
			"empty description and private note",
			[]string{"--id", "42", "--description", "", "--private-note", "Secret"},
			nil, strPtr(""), strPtr("Secret"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts editActivityOptions
			flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
			addEditActivityFlags(flags, &opts)
			require.NoError(t, flags.Parse(tt.args))

			changes := editActivityChangesFromFlags(flags, &opts)
			assert.Equal(t, int64(42), opts.id)
			assert.Equal(t, tt.wantName, changes.name)
			assert.Equal(t, tt.wantDescription, changes.description)
			assert.Equal(t, tt.wantPrivateNote, changes.privateNote)
		})
	}
}

// activityCommandHandler serves GET and PUT /api/v3/activities/42 for the
// edit activity command.
func activityCommandHandler(getStatus, putStatus int) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/activities/42" {
			writeJSON(w, http.StatusNotFound, `{}`)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, getStatus, `{"id":42,"name":"Ride","description":"Desc","private_note":"Note",`+
				`"sport_type":"Ride","type":"Ride","gear_id":"b123","commute":true}`)
		case http.MethodPut:
			writeJSON(w, putStatus, `{}`)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, `{}`)
		}
	}
}

func TestEditActivityCommand(t *testing.T) {
	t.Run("updates given fields", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, activityCommandHandler(http.StatusOK, http.StatusOK))

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig),
			"edit", "activity", "--id", "42", "--name", "Evening Ride", "--private-note", "")
		require.NoError(t, err)
		assert.Equal(t, "Updated completed.\n", out)

		requests := server.recorded()
		require.Len(t, requests, 2)
		assert.Equal(t, http.MethodGet, requests[0].method)
		assert.Equal(t, http.MethodPut, requests[1].method)
		for _, r := range requests {
			assert.Equal(t, "www.strava.com", r.host)
			assert.Equal(t, "Bearer test-access", r.auth)
		}
		var body map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(requests[1].body), &body))
		assert.Equal(t, "Evening Ride", body["name"])
		assert.Equal(t, "Desc", body["description"])
		assert.Equal(t, "", body["private_note"])
		assert.Equal(t, "b123", body["gear_id"])
	})

	t.Run("unchanged values", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, activityCommandHandler(http.StatusOK, http.StatusOK))

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig),
			"edit", "activity", "--id", "42", "--description", "Desc")
		require.NoError(t, err)
		assert.Equal(t, "No update made\n", out)
		require.Len(t, server.recorded(), 1)
		assert.Equal(t, http.MethodGet, server.recorded()[0].method)
	})

	t.Run("get fails", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, activityCommandHandler(http.StatusNotFound, http.StatusOK))

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig),
			"edit", "activity", "--id", "42", "--name", "New")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to get activity 42")
		assert.Empty(t, out)
	})

	t.Run("id is required", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, activityCommandHandler(http.StatusOK, http.StatusOK))

		_, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "edit", "activity", "--name", "New")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "id")
		assert.Empty(t, server.recorded())
	})
}

func TestPrintEditResult(t *testing.T) {
	tests := []struct {
		updated bool
		want    string
	}{
		{true, "Updated completed.\n"},
		{false, "No update made\n"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.updated), func(t *testing.T) {
			out := captureStdout(t, func() { printEditResult(tt.updated) })
			assert.Equal(t, tt.want, out)
		})
	}
}
