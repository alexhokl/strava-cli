# strava-cli

## Commands

### Login

```sh
strava-cli login
```

### Show profile

```sh
strava-cli profile
```

### List activities

```sh
strava-cli list activity --limit 10
```

The private note of each activity is shown as well. Strava's list endpoint
does not return it, so each activity costs one more API request; with the
default rate limit (about 100 read requests per 15 minutes), keep `--limit`
well below 100.

### List starred segments

```sh
strava-cli list segment
```

### List recent efforts of a segment

```sh
strava-cli list segment-effort --id 631238
```

### Edit an activity

Opens an editor for the name, description and private note of an activity.

```sh
strava-cli edit activity --id 1234567890
```

To update without the editor, pass the fields to change; the others are kept.

```sh
strava-cli edit activity --id 1234567890 --name "Morning ride" --private-note "legs tired"
```

### Bash completion

To Mac

```sh
task completion-mac
```

To Linux

```sh
task completion-linux
```

### To generate code to talk to Strava API

```sh
git clone https://github.com/swagger-api/swagger-codegen
cd swagger-codegen
git checkout master
./run-in-docker.sh mvn package
./run-in-docker.sh generate -i https://developers.strava.com/swagger/swagger.json -l go -o generated/go
rm -rf ../strava-cli/swagger
mv generated/go ../strava-cli/swagger
```

## Agent skill

[`skills/strava-cli/`](skills/strava-cli) is an Agent Skill that teaches a
coding agent to drive the `strava-cli` CLI. Install it into
`~/.agents/skills` and `~/.claude/skills` with `task install-skill`.

## Links

- [Strava API Brand Guidelines](https://developers.strava.com/guidelines/)
