# brandhaardjes

[brandhaardjes.nl](https://brandhaardjes.nl) puts protests, riots, blockades, occupations, strikes, vigils and visits by prominent foreign figures in the Netherlands on a map, with a timeline, filters and RSS feeds. The site is static (Hugo + [Pico CSS](https://picocss.com) + [Leaflet](https://leafletjs.com) with [OpenStreetMap](https://www.openstreetmap.org/copyright) tiles). While the collector ran, it was updated every half hour.

This repository holds only the collector that finds and publishes the events. The website is in Dutch with an English version under `/en/`.

## Two repositories

The Hugo site and all its content used to live in this repository (under `site/`, and before that at the root). They have moved to their own repository, [brandhaardjes_web](https://github.com/sbroekhoven/brandhaardjes_web):

| Repository | Holds |
|---|---|
| **brandhaardjes** (this one) | The Go collector, its configuration, the JSON schema and the deployment guide. |
| [**brandhaardjes_web**](https://github.com/sbroekhoven/brandhaardjes_web) | The Hugo site: `hugo.toml`, layouts, CSS/JS, i18n, hand-written pages (`over`, `methode`, `gebruik`), update posts, and the generated events (`content/events/`, `static/data/events.json`). It also builds and publishes the site. |

The collector writes its output into a working copy of brandhaardjes_web and pushes it there (see step 8 below). There is no Hugo content in this repository any more.

## How it works

`brandhaardjes update` runs from cron and does, in order:

1. **Collect**: fetch every source and store new items in SQLite (an item is its URL; known URLs are skipped).
   - Protest agendas: the JSON API of [watkanikdoen.nl](https://watkanikdoen.nl/acties), the agenda page of [The Rights Forum](https://rightsforum.org/agenda/) and the events API of [Activisme Agenda](https://activismeagenda.nl/events/). These items already have a date, time and place.
   - RSS/Atom: national and regional news, and Google Alerts feeds (the Google redirect links are unwrapped).
   - Brave News Search API queries, with an `interval` per query to limit API use.
   - Official municipal notices in the Gemeenteblad (emergency orders, *noodbevel*, security risk areas) through the SRU API of officielebekendmakingen.nl.
2. **Classify**: news items that mention a keyword (`demonstr`, `rellen`, `staatsbezoek`, … see `internal/config/config.go`) and all agenda items are sent in batches to the locally installed **Claude Code** (`claude -p`, no tools, JSON schema). It decides whether an item is a concrete event in the Netherlands and returns its type, place, start and end, a neutral title and summary in Dutch and English, and only the facts the text states: disruption signals (arrests, riot police, emergency order, …), whether it was cancelled, and a campaign name.
3. **Geocode**: places and addresses become coordinates, municipality and province through the [PDOK Locatieserver](https://api.pdok.nl/bzk/locatieserver/search/v3_1/ui/) (cached). A street match in another town than the one named is rejected.
4. **Merge**: a report about an event that already exists (same day, same municipality, similar title) is added to it as a source. A news report of riots at an announced protest turns that protest into *rellen*.
5. **Correlate**: distinct events that belong together are linked: a *series* (the same action at the same spot on other days), a *campaign* (around the same day in other municipalities), a counter-protest and an escalation (riots after a demonstration).
6. **Archive**: the Wayback Machine is asked for a snapshot of a few new sources per run.
7. **Export**: every visible event becomes `content/events/<slug>.md` and `<slug>.en.md` for Hugo, plus `static/data/events.json` (with a [JSON schema](schema/v1.json)) for the map. Each event gets an assessment by fixed rules (`internal/assess`): the Admiralty code (source reliability A–F from the `reliability` of the source or the `domains` list, credibility 1–6 from the number of independent sources), a disruption level (from the type and the signals, never from the cause of a protest) and the location precision. The site explains the rules on `/methode/`. The output depends only on the database and the ratings, so an unchanged database changes no files.
8. **Publish**: if anything changed, commit `content/events/` and `static/data/events.json` to `main` of brandhaardjes_web and push. Commits that others pushed in the meantime are pulled in first with a rebase.

`main` of brandhaardjes_web holds both the hand-written site and the events, so a build of `main` is the whole site. See the step-by-step installation guide (in Dutch) in [deploy/README.md](deploy/README.md).

## Layout

```
cmd/brandhaardjes/      the command
internal/
  config/               YAML configuration (unknown keys are an error)
  model/                shared types (items, events, sources)
  store/                SQLite: raw items, events, geocoding cache, runs
  sources/              rss, brave, rightsforum, watkanikdoen, activismeagenda, bekendmakingen,
                        and article (reads a single page for `add`)
  classify/             keyword filter and the Claude Code call
  geocode/              PDOK Locatieserver
  events/               building, merging and naming events
  assess/               Admiralty code, disruption level
  correlate/            series, campaigns, counter-protests, escalations
  archive/              Wayback Machine snapshots of sources
  export/               Hugo content and events.json
  publish/              git commit, rebase and push (and an optional workflow dispatch)
  runner/               the update pipeline and the lock against overlapping runs
schema/                 JSON schema of events.json (the site serves a copy as /data/schema/v1.json)
deploy/                 example configuration, crontab, deployment guide
.github/workflows/      tests and releases (GoReleaser)
```

## Commands

```
brandhaardjes [-config file] <command>

  update [-no-publish]   collect, classify, export and publish (the cron job)
  collect                only fetch the sources
  classify               only classify pending items
  export                 only link related events and write the Hugo content and events.json
  add [flags] <url>...   add news articles by hand; Claude decides at once whether each is an event
                         (-title, -text, -published for pages behind a cookie wall; -no-classify)
  sources                fetch every source and show what it delivers, without storing anything
  list [-n N] [-all]     upcoming events (or the most recent N)
  hide <slug>            take an event off the site (it stays in the database)
  unhide <slug>          put it back
  status                 totals and the last run
```

`add` is for articles the sources missed. It reads the page (title, description, first paragraphs, publication time), stores it as an item of the source `handmatig` and sends it to Claude straight away, without the keyword filter and the age limit for news: Claude has the final say and the command prints whether it became an event, was merged into one, or was judged not relevant. An article that was skipped before is classified again. The text is only input for Claude and is never published. For the Admiralty code the article counts for its site when the site is in `domains`, otherwise as F. When an update is running, the article is stored and the next update classifies it.

The configuration is `-config <file>`, else `./brandhaardjes.yaml`, else `/etc/brandhaardjes/brandhaardjes.yaml`. All settings are in [deploy/brandhaardjes.example.yaml](deploy/brandhaardjes.example.yaml). Every run logs JSON lines on stderr.

## Releases

Pushing a version tag (`git tag v0.1.0 && git push origin v0.1.0`) runs GoReleaser, which builds `brandhaardjes` for Linux and macOS (amd64 and arm64) and attaches the archives to a GitHub Release. `brandhaardjes -version` shows the version and commit. A local test build: `goreleaser release --snapshot --clean` (output in `dist/`).

## Local development

Requirements: Go (see `go.mod`), and optionally Claude Code. To look at the site, check out [brandhaardjes_web](https://github.com/sbroekhoven/brandhaardjes_web) next to this repository and run Hugo extended 0.168 or newer there; its `main` already has the published events.

```bash
go run ./cmd/brandhaardjes -config deploy/brandhaardjes.dev.yaml update   # writes into ./tmp/site
go test ./...
```

The development configuration writes the generated events into `./tmp/site` (git-ignored) and does not publish. To see that output in the site, point `events_dir` at `../brandhaardjes_web`; the events are tracked there, so restore them afterwards (the commands are in the dev config). When you change the output format, update [schema/v1.json](schema/v1.json) and its copy in brandhaardjes_web (`static/data/schema/v1.json`). Without a logged-in Claude Code, set `claude.enabled: false`: agenda items are then published from their own data and news items wait.

## Writing pages

Pages are not written in this repository. They are ordinary Hugo content in `content/` of [brandhaardjes_web](https://github.com/sbroekhoven/brandhaardjes_web): `over.md`, `methode.md`, `gebruik.md` and posts in `updates/`, each with an English translation in `*.en.md`. Push to its `main` and the site is rebuilt. Layouts, styling and the source-rating table (`data/sources.yaml`) are there too.

## Sources and respect

- Only titles, short summaries in our own words and links are published, never article text.
- Requests use a fixed user agent (`brandhaardjes/1.0 (+https://brandhaardjes.nl/over/)`). Agenda sites are read a few pages per run, and details only for actions not seen before.
- The prompt tells Claude not to name private individuals.
