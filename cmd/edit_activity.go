package cmd

import (
	"context"
	"fmt"

	"github.com/alexhokl/helper/authhelper"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/oauth2"

	"github.com/alexhokl/strava-cli/swagger"
	"github.com/alexhokl/strava-cli/ui"
)

type editActivityOptions struct {
	id          int64
	name        string
	description string
	privateNote string
}

var editActivityOpts editActivityOptions

const (
	flagActivityName        = "name"
	flagActivityDescription = "description"
	flagActivityPrivateNote = "private-note"
)

// editActivityCmd represents the edit activity command
var editActivityCmd = &cobra.Command{
	Use:   "activity",
	Short: "Edit an activity",
	Long: `Edit the name, description and private note of an activity.

Without --name, --description or --private-note, an interactive editor is
opened. With any of them, the update is made without interaction: only the
fields given are changed, and an empty value clears that field.`,
	RunE: runEditActivities,
}

func init() {
	editCmd.AddCommand(editActivityCmd)

	addEditActivityFlags(editActivityCmd.Flags(), &editActivityOpts)
	_ = editActivityCmd.MarkFlagRequired("id")
}

func addEditActivityFlags(flags *pflag.FlagSet, opts *editActivityOptions) {
	flags.Int64Var(&opts.id, "id", 0, "Activity ID")
	flags.StringVar(&opts.name, flagActivityName, "", "New name of the activity (skips the editor)")
	flags.StringVar(&opts.description, flagActivityDescription, "", "New description of the activity (skips the editor)")
	flags.StringVar(&opts.privateNote, flagActivityPrivateNote, "", "New private note of the activity (skips the editor)")
}

// activityFields holds the editable text fields of an activity.
type activityFields struct {
	name        string
	description string
	privateNote string
}

// activityFieldChanges holds the requested changes; nil means unchanged.
type activityFieldChanges struct {
	name        *string
	description *string
	privateNote *string
}

func (c activityFieldChanges) any() bool {
	return c.name != nil || c.description != nil || c.privateNote != nil
}

func runEditActivities(cmd *cobra.Command, _ []string) error {
	savedToken, err := authhelper.LoadTokenFromViper()
	if err != nil {
		return err
	}
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: savedToken.AccessToken})
	config := swagger.NewConfiguration()
	ctx := context.Background()

	changes := editActivityChangesFromFlags(cmd.Flags(), &editActivityOpts)
	if changes.any() {
		updated, err := updateActivityFields(ctx, config, tokenSource, editActivityOpts.id, changes)
		if err != nil {
			return err
		}
		printEditResult(updated)
		return nil
	}

	activity, current, err := fetchActivityFields(ctx, config, tokenSource, editActivityOpts.id)
	if err != nil {
		return err
	}

	p := tea.NewProgram(ui.NewEditorModel(current.name, current.description, current.privateNote))
	updatedModel, err := p.Run()
	if err != nil {
		return err
	}
	updatedEditorModel := updatedModel.(ui.EditorModel)
	if !updatedEditorModel.HasUpdate() {
		printEditResult(false)
		return nil
	}

	fields := activityFields{
		name:        updatedEditorModel.Name(),
		description: updatedEditorModel.Description(),
		privateNote: updatedEditorModel.PrivateNote(),
	}
	err = updateActivityWithPrivateNote(
		ctx,
		config,
		tokenSource,
		editActivityOpts.id,
		buildUpdatableActivity(activity, fields),
		fields.privateNote,
	)
	if err != nil {
		return err
	}
	printEditResult(true)

	return nil
}

// editActivityChangesFromFlags returns the fields whose flags were given.
func editActivityChangesFromFlags(flags *pflag.FlagSet, opts *editActivityOptions) activityFieldChanges {
	var changes activityFieldChanges
	if flags.Changed(flagActivityName) {
		changes.name = &opts.name
	}
	if flags.Changed(flagActivityDescription) {
		changes.description = &opts.description
	}
	if flags.Changed(flagActivityPrivateNote) {
		changes.privateNote = &opts.privateNote
	}
	return changes
}

func printEditResult(updated bool) {
	if updated {
		fmt.Println("Updated completed.")
		return
	}
	fmt.Println("No update made")
}

// mergeActivityFields applies changes to current and reports whether the
// result differs from current.
func mergeActivityFields(current activityFields, changes activityFieldChanges) (activityFields, bool) {
	merged := current
	if changes.name != nil {
		merged.name = *changes.name
	}
	if changes.description != nil {
		merged.description = *changes.description
	}
	if changes.privateNote != nil {
		merged.privateNote = *changes.privateNote
	}
	return merged, merged != current
}

// buildUpdatableActivity builds the update payload from activity, keeping its
// other updatable fields, with the name and description of fields.
func buildUpdatableActivity(activity *swagger.DetailedActivity, fields activityFields) swagger.UpdatableActivity {
	updatableActivity := swagger.UpdatableActivity{}
	updatableActivity.SetCommute(activity.GetCommute())
	updatableActivity.SetTrainer(activity.GetTrainer())
	updatableActivity.SetHideFromHome(activity.GetHideFromHome())
	updatableActivity.SetDescription(fields.description)
	updatableActivity.SetName(fields.name)
	updatableActivity.SetType(activity.GetType())
	updatableActivity.SetSportType(activity.GetSportType())
	updatableActivity.SetGearId(activity.GetGearId())
	return updatableActivity
}

// fetchActivityFields gets an activity and its current editable fields,
// including the private note.
func fetchActivityFields(
	ctx context.Context,
	config *swagger.Configuration,
	tokenSource oauth2.TokenSource,
	id int64,
) (*swagger.DetailedActivity, activityFields, error) {
	auth := context.WithValue(ctx, swagger.ContextOAuth2, tokenSource)
	client := swagger.NewAPIClient(config)
	activity, resp, err := client.ActivitiesAPI.GetActivityById(auth, id).
		IncludeAllEfforts(false).
		Execute()
	if err != nil {
		return nil, activityFields{}, fmt.Errorf("failed to get activity %d: %v", id, err)
	}
	privateNote, err := readPrivateNote(resp)
	if err != nil {
		return nil, activityFields{}, err
	}
	return activity, activityFields{
		name:        activity.GetName(),
		description: activity.GetDescription(),
		privateNote: privateNote,
	}, nil
}

// updateActivityFields applies changes to an activity without interaction.
// It returns false, without sending an update, when the changes match the
// current values.
func updateActivityFields(
	ctx context.Context,
	config *swagger.Configuration,
	tokenSource oauth2.TokenSource,
	id int64,
	changes activityFieldChanges,
) (bool, error) {
	activity, current, err := fetchActivityFields(ctx, config, tokenSource, id)
	if err != nil {
		return false, err
	}
	fields, changed := mergeActivityFields(current, changes)
	if !changed {
		return false, nil
	}
	err = updateActivityWithPrivateNote(
		ctx,
		config,
		tokenSource,
		id,
		buildUpdatableActivity(activity, fields),
		fields.privateNote,
	)
	if err != nil {
		return false, err
	}
	return true, nil
}
