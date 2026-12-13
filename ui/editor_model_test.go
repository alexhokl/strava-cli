package ui

import (
	"testing"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEscape}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	case "ctrl+s":
		return tea.KeyMsg{Type: tea.KeyCtrlS}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

// update sends msg to m and returns the updated EditorModel.
func update(t *testing.T, m EditorModel, msg tea.Msg) (EditorModel, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	em, ok := updated.(EditorModel)
	require.True(t, ok, "Update returned %T", updated)
	return em, cmd
}

// focused returns which input has focus.
func focused(m EditorModel) []string {
	var names []string
	if m.nameInput.Focused() {
		names = append(names, "name")
	}
	if m.descriptionInput.Focused() {
		names = append(names, "description")
	}
	if m.privateNoteInput.Focused() {
		names = append(names, "privateNote")
	}
	return names
}

func TestNewEditorModel(t *testing.T) {
	m := NewEditorModel("Ride", "Desc", "Note")
	assert.Equal(t, "Ride", m.Name())
	assert.Equal(t, "Desc", m.Description())
	assert.Equal(t, "Note", m.PrivateNote())
	assert.False(t, m.HasUpdate())
	assert.Equal(t, []string{"name"}, focused(m))
	assert.Nil(t, m.Init())
}

func TestEditorModelSaveAndQuit(t *testing.T) {
	tests := []struct {
		key           string
		wantHasUpdate bool
	}{
		{"ctrl+s", true},
		{"ctrl+c", false},
		{"esc", false},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			m, cmd := update(t, NewEditorModel("Ride", "Desc", "Note"), keyMsg(tt.key))
			assert.Equal(t, tt.wantHasUpdate, m.HasUpdate())
			require.NotNil(t, cmd)
			assert.IsType(t, tea.QuitMsg{}, cmd())
			assert.Equal(t, "Ride", m.Name())
		})
	}
}

func TestEditorModelSwitchInput(t *testing.T) {
	m := NewEditorModel("", "", "")
	want := [][]string{{"description"}, {"privateNote"}, {"name"}, {"description"}}
	for i, w := range want {
		m, _ = update(t, m, keyMsg("tab"))
		assert.Equal(t, w, focused(m), "after tab %d", i+1)
	}
}

func TestEditorModelSwitchInputWithoutFocus(t *testing.T) {
	m := NewEditorModel("", "", "")
	m.nameInput.Blur()
	require.Empty(t, focused(m))

	m, _ = update(t, m, keyMsg("tab"))
	assert.Equal(t, []string{"name"}, focused(m))
}

func TestEditorModelTypingGoesToFocusedInput(t *testing.T) {
	m := NewEditorModel("Ride", "Desc", "Note")

	m, _ = update(t, m, keyMsg("!"))
	assert.Equal(t, "Ride!", m.Name())
	assert.Equal(t, "Desc", m.Description())
	assert.Equal(t, "Note", m.PrivateNote())

	m, _ = update(t, m, keyMsg("tab"))
	m, _ = update(t, m, keyMsg("?"))
	assert.Equal(t, "Ride!", m.Name())
	assert.Equal(t, "Desc?", m.Description())
	assert.Equal(t, "Note", m.PrivateNote())

	m, _ = update(t, m, keyMsg("tab"))
	m, _ = update(t, m, keyMsg("x"))
	assert.Equal(t, "Desc?", m.Description())
	assert.Equal(t, "Notex", m.PrivateNote())

	m, cmd := update(t, m, keyMsg("ctrl+s"))
	require.NotNil(t, cmd)
	assert.True(t, m.HasUpdate())
	assert.Equal(t, "Ride!", m.Name())
	assert.Equal(t, "Desc?", m.Description())
	assert.Equal(t, "Notex", m.PrivateNote())
}

func TestEditorModelIgnoresOtherMessages(t *testing.T) {
	m, _ := update(t, NewEditorModel("Ride", "Desc", "Note"), tea.WindowSizeMsg{Width: 80, Height: 24})
	assert.Equal(t, "Ride", m.Name())
	assert.Equal(t, "Desc", m.Description())
	assert.Equal(t, "Note", m.PrivateNote())
	assert.False(t, m.HasUpdate())
}

func TestEditorModelView(t *testing.T) {
	view := NewEditorModel("Morning Ride", "Easy spin", "Tired legs").View()
	for _, want := range []string{"Name", "Description", "Private note", "Morning Ride", "Easy spin", "Tired legs", "ctrl+s", "Save", "Cancel", "Switch input"} {
		assert.Contains(t, view, want)
	}
}

func TestEditorKeysHelp(t *testing.T) {
	short := editorKeys.ShortHelp()
	require.Len(t, short, 3)
	assert.Equal(t, "ctrl+s", short[0].Help().Key)
	assert.Equal(t, "ctrl+c/esc", short[1].Help().Key)
	assert.Equal(t, "tab", short[2].Help().Key)
	assert.Equal(t, [][]string{{"ctrl+s", "ctrl+c/esc", "tab"}}, helpKeys(editorKeys.FullHelp()))
}

func helpKeys(groups [][]key.Binding) [][]string {
	keys := make([][]string, len(groups))
	for i, group := range groups {
		for _, b := range group {
			keys[i] = append(keys[i], b.Help().Key)
		}
	}
	return keys
}
