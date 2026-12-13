package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// recordedRequest is a request received by the fake Strava server.
type recordedRequest struct {
	method string
	host   string // host the CLI addressed before rewriting
	path   string
	query  url.Values
	auth   string
	body   string
}

// fakeStrava is an httptest server standing in for the Strava API and OAuth
// endpoints. While it is installed, http.DefaultTransport sends every request
// to it, so commands that build their own clients (swagger.NewConfiguration,
// oauth2.NewClient, token refresh) never reach the network.
type fakeStrava struct {
	*httptest.Server
	mu       sync.Mutex
	requests []recordedRequest
}

func newFakeStrava(t *testing.T, handler http.HandlerFunc) *fakeStrava {
	t.Helper()
	f := &fakeStrava{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, recordedRequest{
			method: r.Method,
			host:   r.Header.Get(originalHostHeader),
			path:   r.URL.Path,
			query:  r.URL.Query(),
			auth:   r.Header.Get("Authorization"),
			body:   string(body),
		})
		f.mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		handler(w, r)
	}))
	t.Cleanup(f.Close)

	target, err := url.Parse(f.URL)
	require.NoError(t, err)
	original := http.DefaultTransport
	http.DefaultTransport = &rewriteTransport{target: target, base: f.Client().Transport}
	t.Cleanup(func() { http.DefaultTransport = original })
	return f
}

func (f *fakeStrava) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.requests...)
}

const originalHostHeader = "X-Test-Original-Host"

// rewriteTransport sends every request to target, keeping the original host
// in a header so tests can check which service was addressed.
type rewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set(originalHostHeader, req.URL.Host)
	r.URL.Scheme = rt.target.Scheme
	r.URL.Host = rt.target.Host
	r.Host = rt.target.Host
	return rt.base.RoundTrip(r)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

const validTokenConfig = `clientId: test-client
clientSecret: test-secret
access_token: test-access
refresh_token: test-refresh
token_type: Bearer
expiry: 2099-01-01T00:00:00Z
`

const expiredTokenConfig = `clientId: test-client
clientSecret: test-secret
access_token: old-access
refresh_token: old-refresh
token_type: Bearer
expiry: 2000-01-01T00:00:00Z
`

// isolateEnvironment keeps the user's home, config and STRAVA_CLI_*
// variables out of the test.
func isolateEnvironment(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, key := range []string{"CLIENTID", "CLIENTSECRET", "ACCESS_TOKEN", "REFRESH_TOKEN", "TOKEN_TYPE", "EXPIRY"} {
		t.Setenv("STRAVA_CLI_"+key, "")
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
}

// writeConfigFile writes content to a config file in a temporary directory
// and returns its path.
func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)
	original := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = original }()
	fn()
	require.NoError(t, file.Close())
	out, err := os.ReadFile(file.Name())
	require.NoError(t, err)
	return string(out)
}

// executeCommand runs the real command tree with args and the config file at
// configPath, and returns stdout and the error of Execute.
func executeCommand(t *testing.T, configPath string, args ...string) (string, error) {
	t.Helper()
	t.Cleanup(resetCommandState)
	rootCmd.SetArgs(append([]string{"--config", configPath}, args...))
	rootCmd.SetErr(io.Discard)
	var err error
	out := captureStdout(t, func() { err = rootCmd.Execute() })
	return out, err
}

// resetCommandState restores flags, their Changed state and the option
// variables, which persist between executions in one process.
func resetCommandState() {
	resetFlags(rootCmd)
	rootCmd.SetArgs(nil)
	rootCmd.SetErr(nil)
	cfgFile = ""
	listOpts = listOptions{format: "table"}
	listActivityOpts = listActivityOptions{limit: 10}
	listSegmentEffortOpts = listSegmentEffortOptions{}
	updateProfileOpts = updateProfileOptions{}
	editActivityOpts = editActivityOptions{}
}

func resetFlags(c *cobra.Command) {
	reset := func(f *pflag.Flag) {
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	}
	c.Flags().VisitAll(reset)
	c.PersistentFlags().VisitAll(reset)
	for _, sub := range c.Commands() {
		resetFlags(sub)
	}
}

func TestGetScopes(t *testing.T) {
	assert.Equal(t, []string{"activity:write,profile:read_all,activity:read_all,profile:write"}, getScopes())
}

func TestGetOAuthConfigurationFromViper(t *testing.T) {
	tests := []struct {
		name         string
		clientID     string
		clientSecret string
		wantErr      bool
	}{
		{"both set", "id", "secret", false},
		{"missing client id", "", "secret", true},
		{"missing client secret", "id", "", true},
		{"missing both", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateEnvironment(t)
			viper.Set("clientId", tt.clientID)
			viper.Set("clientSecret", tt.clientSecret)

			config, err := getOAuthConfigurationFromViper()
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "client_id or client_secret is not configured")
				assert.Nil(t, config)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "id", config.ClientId)
			assert.Equal(t, "secret", config.ClientSecret)
			assert.Equal(t, getScopes(), config.Scopes)
			assert.Equal(t, "/callback", config.RedirectURI)
			assert.Equal(t, port, config.Port)
			assert.Contains(t, config.Endpoint.TokenURL, "strava.com")
			assert.Contains(t, config.Endpoint.AuthURL, "strava.com")
		})
	}
}

func TestValidateToken(t *testing.T) {
	t.Run("login is skipped", func(t *testing.T) {
		isolateEnvironment(t)
		assert.NoError(t, validateToken(loginCmd, nil))
	})

	t.Run("missing client configuration", func(t *testing.T) {
		isolateEnvironment(t)
		err := validateToken(describeProfileCmd, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "client_id or client_secret is not configured")
	})

	t.Run("valid token needs no refresh", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusInternalServerError, `{}`)
		})
		viper.Set("clientId", "id")
		viper.Set("clientSecret", "secret")
		viper.Set("access_token", "access")
		viper.Set("expiry", time.Now().Add(time.Hour))

		require.NoError(t, validateToken(describeProfileCmd, nil))
		assert.Empty(t, server.recorded())
	})

	t.Run("refresh failure", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusBadRequest, `{"error":"invalid_grant"}`)
		})
		viper.Set("clientId", "id")
		viper.Set("clientSecret", "secret")
		viper.Set("access_token", "access")
		viper.Set("refresh_token", "refresh")
		viper.Set("expiry", time.Now().Add(-time.Hour))

		err := validateToken(describeProfileCmd, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid token. please login again")
	})
}

func TestValidateTokenRefreshesExpiredToken(t *testing.T) {
	isolateEnvironment(t)
	server := newFakeStrava(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/oauth/token"):
			writeJSON(w, http.StatusOK,
				`{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer","expires_in":3600}`)
		case r.URL.Path == "/api/v3/athlete":
			writeJSON(w, http.StatusOK, `{"id":1,"firstname":"Alice","ftp":250,"weight":60.5}`)
		default:
			writeJSON(w, http.StatusNotFound, `{}`)
		}
	})
	configPath := writeConfigFile(t, expiredTokenConfig)

	out, err := executeCommand(t, configPath, "describe", "profile")
	require.NoError(t, err)
	assert.Contains(t, out, "Hi Alice!")

	requests := server.recorded()
	require.Len(t, requests, 2)
	assert.Equal(t, http.MethodPost, requests[0].method)
	assert.True(t, strings.HasSuffix(requests[0].path, "/oauth/token"), requests[0].path)
	form, err := url.ParseQuery(requests[0].body)
	require.NoError(t, err)
	assert.Equal(t, "refresh_token", form.Get("grant_type"))
	assert.Equal(t, "old-refresh", form.Get("refresh_token"))
	assert.Equal(t, "Bearer new-access", requests[1].auth)

	saved, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Contains(t, string(saved), "new-access")
	assert.Contains(t, string(saved), "new-refresh")
}

func TestRootCommandRejectsBadConfig(t *testing.T) {
	isolateEnvironment(t)
	newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusInternalServerError, `{}`)
	})
	configPath := writeConfigFile(t, "access_token: a\n")

	_, err := executeCommand(t, configPath, "describe", "profile")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "client_id or client_secret is not configured")
}

func TestParentCommandsPrintHint(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"describe"}, "Please specify the subject to be described"},
		{[]string{"edit"}, "Please specify the subject to be edited"},
		{[]string{"update"}, "Please specify the subject to be updated"},
		{[]string{"list"}, "Please specify the subject to be listed"},
	}
	for _, tt := range tests {
		t.Run(tt.args[0], func(t *testing.T) {
			isolateEnvironment(t)
			newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
				writeJSON(w, http.StatusInternalServerError, `{}`)
			})
			out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), tt.args...)
			require.NoError(t, err)
			assert.Contains(t, out, tt.want)
		})
	}
}

func TestLoginCommandWithoutClientConfiguration(t *testing.T) {
	isolateEnvironment(t)
	newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusInternalServerError, `{}`)
	})

	_, err := executeCommand(t, writeConfigFile(t, "access_token: a\n"), "login")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "client_id or client_secret is not configured")
}

func TestExecute(t *testing.T) {
	isolateEnvironment(t)
	t.Cleanup(resetCommandState)
	rootCmd.SetArgs([]string{"--config", writeConfigFile(t, validTokenConfig), "describe"})
	out := captureStdout(t, Execute)
	assert.Contains(t, out, "Please specify the subject to be described")
}

func TestDescribeProfile(t *testing.T) {
	t.Run("prints profile", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/athlete" {
				writeJSON(w, http.StatusOK, `{"id":1,"firstname":"Alice","ftp":250,"weight":60.5}`)
				return
			}
			writeJSON(w, http.StatusNotFound, `{}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "describe", "profile")
		require.NoError(t, err)
		assert.Equal(t, "Hi Alice!\nYour FTP is 250W with weight 60.500000kg\n", out)

		requests := server.recorded()
		require.Len(t, requests, 1)
		assert.Equal(t, "www.strava.com", requests[0].host)
		assert.Equal(t, "Bearer test-access", requests[0].auth)
	})

	t.Run("api error", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusUnauthorized, `{"message":"Authorization Error"}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "describe", "profile")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "401")
		assert.Empty(t, out)
	})
}

func TestUpdateProfile(t *testing.T) {
	t.Run("sends update", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, `{"id":1,"weight":61}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "update", "profile", "--weight", "61")
		require.NoError(t, err)
		assert.Equal(t, "Updated profile weight\n", out)

		requests := server.recorded()
		require.Len(t, requests, 1)
		assert.Equal(t, http.MethodPut, requests[0].method)
		assert.Equal(t, "/api/v3/athlete", requests[0].path)
		assert.Equal(t, "Bearer test-access", requests[0].auth)
	})

	t.Run("api error", func(t *testing.T) {
		isolateEnvironment(t)
		newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusForbidden, `{"message":"Forbidden"}`)
		})

		out, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "update", "profile", "-w", "61")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "403")
		assert.NotContains(t, out, "Updated")
	})

	t.Run("weight is required", func(t *testing.T) {
		isolateEnvironment(t)
		server := newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, `{}`)
		})

		_, err := executeCommand(t, writeConfigFile(t, validTokenConfig), "update", "profile")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "weight")
		assert.Empty(t, server.recorded())
	})
}

func TestRewriteTransportKeepsTestsOffTheNetwork(t *testing.T) {
	isolateEnvironment(t)
	server := newFakeStrava(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	})
	client := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "t"}))
	resp, err := client.Get("https://www.strava.com/api/v3/anything")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var body map[string]bool
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.True(t, body["ok"])
	require.Len(t, server.recorded(), 1)
	assert.Equal(t, "www.strava.com", server.recorded()[0].host)
}
