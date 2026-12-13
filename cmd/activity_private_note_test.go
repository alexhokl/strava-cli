package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/alexhokl/strava-cli/swagger"
)

func TestReadPrivateNote(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"present", `{"id":1,"private_note":"felt good"}`, "felt good"},
		{"null", `{"id":1,"private_note":null}`, ""},
		{"absent", `{"id":1}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{Body: io.NopCloser(strings.NewReader(tt.body))}
			got, err := readPrivateNote(resp)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUpdateActivityWithPrivateNote(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	config := swagger.NewConfiguration()
	config.Servers = swagger.ServerConfigurations{{URL: server.URL + "/api/v3"}}
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"})

	activity := swagger.UpdatableActivity{}
	activity.SetName("Morning run")
	activity.SetDescription("")

	err := updateActivityWithPrivateNote(context.Background(), config, tokenSource, 42, activity, "secret note")
	require.NoError(t, err)

	assert.Equal(t, http.MethodPut, gotMethod)
	assert.Equal(t, "/api/v3/activities/42", gotPath)
	assert.Equal(t, "Bearer token", gotAuth)
	assert.Equal(t, "Morning run", gotBody["name"])
	assert.Equal(t, "", gotBody["description"])
	assert.Equal(t, "secret note", gotBody["private_note"])
}

func TestUpdateActivityWithPrivateNoteError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Authorization Error"}`))
	}))
	defer server.Close()

	config := swagger.NewConfiguration()
	config.Servers = swagger.ServerConfigurations{{URL: server.URL}}
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"})

	err := updateActivityWithPrivateNote(context.Background(), config, tokenSource, 1, swagger.UpdatableActivity{}, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
}

func TestFetchPrivateNotes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id := strings.TrimPrefix(r.URL.Path, "/activities/")
		if id == "3" {
			_, _ = w.Write([]byte(`{"id":3}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":` + id + `,"private_note":"note ` + id + `"}`))
	}))
	defer server.Close()

	config := swagger.NewConfiguration()
	config.Servers = swagger.ServerConfigurations{{URL: server.URL}}
	client := swagger.NewAPIClient(config)

	notes, err := fetchPrivateNotes(client, context.Background(), []int64{1, 2, 3, 4, 5, 6, 7})
	require.NoError(t, err)
	assert.Equal(t, []string{"note 1", "note 2", "", "note 4", "note 5", "note 6", "note 7"}, notes)
}

func TestFetchPrivateNotesError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"Rate Limit Exceeded"}`))
	}))
	defer server.Close()

	config := swagger.NewConfiguration()
	config.Servers = swagger.ServerConfigurations{{URL: server.URL}}
	client := swagger.NewAPIClient(config)

	_, err := fetchPrivateNotes(client, context.Background(), []int64{9})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "activity 9")
	assert.Contains(t, err.Error(), "429")
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestReadPrivateNoteEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		resp    *http.Response
		wantErr string
	}{
		{"nil response", nil, ""},
		{"nil body", &http.Response{}, ""},
		{"invalid json", &http.Response{Body: io.NopCloser(strings.NewReader(`{`))}, "failed to parse activity response"},
		{"read failure", &http.Response{Body: io.NopCloser(failingReader{})}, "failed to read activity response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readPrivateNote(tt.resp)
			assert.Equal(t, "", got)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestUpdateActivityWithPrivateNoteRequestFailures(t *testing.T) {
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"})

	t.Run("unknown server index", func(t *testing.T) {
		config := swagger.NewConfiguration()
		ctx := context.WithValue(context.Background(), swagger.ContextServerIndex, 5)
		err := updateActivityWithPrivateNote(ctx, config, tokenSource, 1, swagger.UpdatableActivity{}, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to resolve API URL")
	})

	t.Run("invalid url", func(t *testing.T) {
		config := swagger.NewConfiguration()
		config.Servers = swagger.ServerConfigurations{{URL: "http://127.0.0.1:0/\x7f"}}
		err := updateActivityWithPrivateNote(context.Background(), config, tokenSource, 1, swagger.UpdatableActivity{}, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create activity update request")
	})

	t.Run("connection refused", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		serverURL := server.URL
		server.Close()
		config := swagger.NewConfiguration()
		config.Servers = swagger.ServerConfigurations{{URL: serverURL}}
		err := updateActivityWithPrivateNote(context.Background(), config, tokenSource, 1, swagger.UpdatableActivity{}, "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to update activity")
	})
}
