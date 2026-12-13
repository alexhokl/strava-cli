package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainPrintsHelp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	configPath := filepath.Join(t.TempDir(), "config.yaml")

	originalArgs := os.Args
	os.Args = []string{"strava-cli", "--config", configPath, "--help"}
	t.Cleanup(func() { os.Args = originalArgs })

	out, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)
	originalStdout := os.Stdout
	os.Stdout = out
	main()
	os.Stdout = originalStdout
	require.NoError(t, out.Close())

	got, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	assert.Contains(t, string(got), "A CLI application interacting with Strava API")
	for _, sub := range []string{"describe", "edit", "list", "login", "update"} {
		assert.Contains(t, string(got), sub)
	}
	_, err = os.Stat(configPath)
	assert.True(t, os.IsNotExist(err), "help must not create a config file")
}
