---
name: strava-cli
description: Use when the user asks to list Strava activities, starred segments or segment efforts, show or update their Strava profile (weight, FTP), or edit an activity's name, description or private note from the terminal, using the strava-cli CLI.
---

# strava-cli

`strava-cli` reads and edits the logged-in athlete's own Strava data through
the Strava API v3.

## Commands

```sh
strava-cli list activity [--limit N] [--format table|json]   # alias: activities
strava-cli list segment [--format table|json]                # starred segments; alias: segments
strava-cli list segment-effort --id <segment ID> [--format table|json]
strava-cli describe profile
strava-cli update profile -w <kg>
strava-cli edit activity --id <activity ID> [--name <text>] [--description <text>] [--private-note <text>]
strava-cli login
```

- `list activity`: most recent first, `--limit` defaults to 10. Table
  columns: ID, Date (local time), Activity, Photos, Private note; JSON adds
  `private_note` to each activity. Each activity costs one extra API request
  to fetch its note, and Strava allows about 100 read requests per 15
  minutes, so keep `--limit` small (a limit near 100 returns HTTP 429).
- `list segment`: ID, Country, Name, Distance (km), Elevation (m), Average
  gradient (%).
- `list segment-effort`: the athlete's efforts on one segment, quickest
  first: Date, Duration, Power (W), Cadence, Heart rate, Max heart rate.
- `describe profile`: first name, FTP and weight.
- `update profile -w <kg>`: sets the weight; nothing else on the profile is
  changed.
- `edit activity --id <ID>` with any of `--name`, `--description` or
  `--private-note` updates the activity without interaction: only the fields
  given are changed, and an empty value (`--description ""`) clears that
  field. Prints `Updated completed.`, or `No update made` when the values
  already match.
- `--format json` on any `list` command prints the full API objects; use it
  to look up fields the table omits or to pipe into `jq`.
- `--config <path>` overrides the configuration file (default
  `os.UserConfigDir()/strava-cli/config.yaml`, which holds the client ID,
  client secret and OAuth token).

To find an activity ID for `edit activity`, run `list activity` (with
`--limit` large enough to reach it) and take the ID column.

## Interactive commands

`login` and `edit activity` without `--name`, `--description` or
`--private-note` are interactive, so an agent cannot complete them itself;
ask the user to run them by typing `! <command>` in the prompt. To edit an
activity, an agent uses the flags instead.

- `edit activity --id <ID>` (no field flags) opens a terminal editor with three fields:
  Name, Description and Private note, filled with the current values. Tab
  switches field, Ctrl+S saves, Esc or Ctrl+C cancels. Saving writes all
  three fields; an emptied field clears that value on Strava.
- `login` opens a browser for Strava OAuth consent and saves the token.

The private note is visible only to the athlete; `list activity` shows it,
and `edit activity` changes it.

## Errors

- `invalid token. please login again`: the saved token could not be
  refreshed; ask the user to run `! strava-cli login`.
- HTTP 401/403: the token lacks the scope for the call or belongs to
  another athlete; activities of other athletes cannot be read or edited.
- HTTP 404 on `edit activity` or `list segment-effort`: wrong ID.
- HTTP 429: Strava rate limit (per 15 minutes and per day); wait before
  retrying instead of looping.

## Read-only / plan mode

Allowed: `list ...`, `describe profile`.
Writes to Strava or the configuration: `update profile`, `edit activity`,
`login`; run them only outside plan mode and when the user asked for the
change.
