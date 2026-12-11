package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/alexhokl/helper/authhelper"
	"github.com/alexhokl/helper/inthelper"
	"github.com/alexhokl/helper/jsonhelper"
	"github.com/alexhokl/strava-cli/swagger"
	"github.com/olekukonko/tablewriter"
	"github.com/olekukonko/tablewriter/tw"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
)

// listActivityCmd represents the list activity command
var listActivityCmd = &cobra.Command{
	Use:     "activity",
	Aliases: []string{"activities"},
	Short:   "List recent activities of the current user",
	RunE:    runListActivities,
}

type listActivityOptions struct {
	limit int32
}

var listActivityOpts listActivityOptions

func init() {
	listCmd.AddCommand(listActivityCmd)

	flags := listActivityCmd.Flags()
	flags.Int32Var(&listActivityOpts.limit, "limit", 10, "Number of activities to show")
}

func runListActivities(_ *cobra.Command, _ []string) error {
	savedToken, err := authhelper.LoadTokenFromViper()
	if err != nil {
		return err
	}
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: savedToken.AccessToken})
	auth := context.WithValue(context.Background(), swagger.ContextOAuth2, tokenSource)
	config := swagger.NewConfiguration()
	client := swagger.NewAPIClient(config)

	activities, err := fetchActivities(client, auth, listActivityOpts.limit)
	if err != nil {
		return err
	}

	ids := make([]int64, len(activities))
	for i, e := range activities {
		ids[i] = e.GetId()
	}
	privateNotes, err := fetchPrivateNotes(client, auth, ids)
	if err != nil {
		return err
	}

	if listOpts.format == "json" {
		items := make([]map[string]interface{}, len(activities))
		for i, e := range activities {
			item, err := e.ToMap()
			if err != nil {
				return fmt.Errorf("failed to convert activity %d: %v", e.GetId(), err)
			}
			item[privateNoteField] = privateNotes[i]
			items[i] = item
		}
		json, err := jsonhelper.GetJSONString(items)
		if err != nil {
			return err
		}
		fmt.Println(json)
		return nil
	}

	var data [][]string
	for i, e := range activities {
		arr := []string{
			fmt.Sprintf("%d", e.GetId()),
			e.GetStartDate().Local().String(),
			e.GetName(),
			fmt.Sprintf("%d", e.GetTotalPhotoCount()),
			strings.Join(strings.Fields(privateNotes[i]), " "),
		}
		data = append(data, arr)
	}

	table := tablewriter.NewTable(os.Stdout,
		tablewriter.WithRendition(tw.Rendition{Borders: tw.BorderNone}),
	)
	table.Header("ID", "Date", "Activity", "Photos", "Private note")
	if err := table.Bulk(data); err != nil {
		return fmt.Errorf("failed to add table data: %w", err)
	}
	if err := table.Render(); err != nil {
		return fmt.Errorf("failed to render table: %w", err)
	}

	return nil
}

const maxPerPage int32 = 200

func fetchActivities(client *swagger.APIClient, auth context.Context, limit int32) ([]swagger.SummaryActivity, error) {
	var allActivities []swagger.SummaryActivity

	page := int32(1)
	remaining := limit

	for remaining > 0 {
		perPage := remaining
		if perPage > maxPerPage {
			perPage = maxPerPage
		}

		activities, _, err := client.ActivitiesAPI.GetLoggedInAthleteActivities(auth).
			PerPage(perPage).
			Page(page).
			Execute()
		if err != nil {
			return nil, err
		}

		allActivities = append(allActivities, activities...)

		count, err := inthelper.ToInt32(len(activities))
		if err != nil {
			return nil, fmt.Errorf("unexpected number of activities: %w", err)
		}

		// If we got fewer activities than requested, we've reached the end
		if count < perPage {
			break
		}

		remaining -= count
		page++
	}

	return allActivities, nil
}
