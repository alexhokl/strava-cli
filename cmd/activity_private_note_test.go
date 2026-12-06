package cmd

import (
	"context"
	"encoding/json"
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
