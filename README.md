# Newzdex

A Usenet indexer: reads headers from your news server, combines them into releases and makes them searchable through a web interface and an API. One Go program with PostgreSQL, delivered as two containers for amd64 and arm64. The interface speaks English and German.

> [!WARNING]
> **Nearly everything here is AI-generated ("AI slop").** Newzdex was only ever meant as a private project. The code has not been reviewed by a human. Use it at your own risk.

**Status: beta.** So far it has only been in long-term use on one server with one provider. Make a [backup](#operation) before you update.

The indexer stores headers, not files. What you index, share and download with it is your own responsibility: follow the law where you live, and do not offer others a search for works that you may not distribute.

## Getting started

Save [`docker-compose.yml`](docker-compose.yml) in a folder of its own and start it there:

```sh
docker compose up -d
```

Then open `http://<address-of-the-server>:8080` and follow the setup:

1. **Account:** The first account becomes administrator. Create it right away, because until then anyone who can reach the address could.
2. **Provider:** Address and credentials of your news server. The connection is tested at once.
3. **Groups:** The indexer only reads what you select here, at first seven days back.

A few things can be set in a file called `.env`:

```sh
PORT=9000
TZ=Europe/Berlin
DB_PASSWORD=something-of-your-own   # only before the first start, the database cannot be reached from outside
DB_MEMORY=1GB                       # cache of the database, a quarter of the memory is common
```

Everything else is configured in the browser under **Settings**.

## Language

The interface follows the language of the browser. Under **Account** or on the sign-in page you can choose English or German instead. The API answers in the language that `Accept-Language` asks for, English by default. The log is always in English.

All texts are in `web/locales`, one file per language. For another language, copy `en.json`, translate it and add the language to `LANGUAGES` in `web/js/i18n.js`. The tests complain if a text is missing.

## Searching and filtering

The search field understands different spellings: `4k` also finds `2160p`, `deutsch` also finds `German`. A minus excludes, for example `4k -german`.

The **Filter** button narrows down by language, resolution, source, release group, size, age, newsgroup, codec, HDR and audio. Several values in one field mean "or", different fields mean "and". The selection is part of the address, so you can save it as a bookmark. Scripts use the same names:

```sh
curl "http://<address>:8080/api/v1/releases?language=german&resolution=4k,1080p&source=bluray&release_group=xyz&apikey=<key>"
```

`/api/v1/filters` lists all possible values. A release that lacks a detail does not show up with that filter.

## Indexing only certain things

At first the index takes in everything. Under **Settings → Filters → Only index these terms** you restrict it, one line per wish:

```
german
2160p bluray -hdtv
```

This list takes in everything German, plus 4K from Blu-ray in any language. Within a line all words have to match, of several lines one is enough. Whole words count, with the same spellings as in the search, so `german` and `deutsch` are the same.

- **No match:** What the subject rules out is not stored and takes up no space. A sample is kept in the log.
- **Random names:** They wait for one day at most. If the check finds the real name or a matching audio track, that counts. Without "Look for the real name first" they are dropped right away.
- **Language not in the name:** A readable name without "German" is dropped, even if the film had a German audio track. To notice that, the indexer would have to start downloading every upload.
- **Changing the list:** Before narrowing it down you see how many releases remain. The others disappear from the search at once and are deleted after the time set for filtered releases. If you widen the list, the backfill starts over and fetches what it had dropped.

## Connecting programs

Create an API key under **Account**, ideally one per program.

| Program | Setup |
|---|---|
| Prowlarr, Sonarr, Radarr, NZBHydra | "Generic Newznab" with `http://<address>:8080` and the key, they add `/api` by themselves |
| Other Newznab programs | `http://<address>:8080/api` and the key |
| SABnzbd | RSS feed `http://<address>:8080/api?t=search&apikey=<key>` |
| Your own scripts | JSON API at `/api/v1`, described in `/api/v1/openapi.json` |

Keys may only search and download. Administrators can also create keys with management rights.

For Sonarr and Radarr to search by IMDb, TVDB or TMDB number, switch on the lookup under **Settings → Metadata**. TVmaze matches series without registration, films need a free key from TMDB. The indexer then sends the titles of the films and series it finds to these services. Afterwards Prowlarr has to test the indexer once more to see the new search fields.

## Who may do what

| | User | Administrator |
|---|---|---|
| Search, filter, download NZB files | yes | yes |
| Own password, own search keys, own OIDC link | yes | yes |
| Keys with management rights | no | yes |
| Filtered releases and the log of rejections | only duplicates, on the page of the release | yes |
| Approve, recheck and delete releases | no | yes |
| Index, jobs, reporting playbacks | no | yes |
| Provider, newsgroups, filters, metadata, OIDC, general settings | no | yes |
| Create, block and promote accounts | no | yes |

The server checks this with every request, not only the interface. Whoever is blocked or demoted loses their rights at once, even in running sessions and with existing keys. New accounts are ordinary users, also through OIDC, unless you enter an administrator group there. All signed-in users can see the names of your newsgroups, they are part of every release and of the search filter.

## Jobs

Four jobs work independently of each other, each with its own interval, its own pause and its own share of the connections:

| Job | Task | At first |
|---|---|---|
| `live` | reads new posts | every 10 minutes, all connections |
| `backfill` | reads older posts step by step | every 5 minutes for at most 30 minutes, 4 connections |
| `check` | checks contents, looks for real names, finds duplicates, cleans up | every 5 minutes, 2 connections |
| `titles` | asks film databases | only with the lookup switched on |

Under **Settings → Jobs** you limit the backfill by headers, days, duration and time of day, and under **Groups** also per group or for all groups at once. If the provider refuses further connections, the indexer leaves some unused for ten minutes. After errors a job waits for one minute, then longer and longer, up to one hour.

### A separate server for the check

Under **Settings → Provider** you can enter a second access that is only used for the content check. The indexer keeps reading headers through the first one. This is worthwhile if you download through a different access than the one with the groups: some servers combine several backbones and therefore have more articles, but no groups to read. Otherwise releases would be dropped as missing although you could download them.

### Giving way to playbacks

Backfill and checks pause while a player reports a playback. A plain search key of an administrator is enough for that:

```sh
curl -X POST "http://<address>:8080/api/v1/playback?apikey=<key>" -d '{"source":"livingroom","active":true}'
curl -X POST "http://<address>:8080/api/v1/playback?apikey=<key>" -d '{"source":"livingroom","active":false}'
```

| Player | Webhook to the address above, with this content |
|---|---|
| Jellyfin (Webhook plugin) | `{"source":"{{DeviceName}}","event":"{{NotificationType}}"}` for Playback Start and Stop |
| Tautulli for Plex | `{"source":"{player}","event":"{action}"}` for Playback Start, Stop, Pause and Resume |

If the end is never reported, a playback counts as over after four hours. With `"minutes"` you set a different duration. Instead of pausing entirely you can also allow a number of connections.

Signals work as well. Do not send them with `docker kill`: Docker then takes the container for stopped by hand and does not start it after a reboot.

```sh
pid=$(docker inspect -f '{{.State.Pid}}' newzdex)
sudo kill -USR1 "$pid"    # pause backfill and checks
sudo kill -USR2 "$pid"    # resume
```

### Cron instead of an interval

With an interval of 0 minutes a job only starts on demand, for example at night from a crontab. This takes a key with management rights. If the job is already running, the answer is status 409, so it never starts twice.

```sh
0 2 * * *  curl -fsS -X POST "http://localhost:8080/api/v1/jobs/backfill/start?apikey=<key>" -d '{"headers":20000000,"minutes":120}'
```

## What gets filtered out

| Reason | How it is recognized |
|---|---|
| No wanted term, blocked posters, custom patterns | by the subject, not stored |
| Incomplete, beyond repair, too small, no content | by the parts, continuously while reading |
| Duplicate | same content, or same name and almost the same size |
| Password, damaged, articles missing | by samples, also in archives within archives |
| Disguised program, bait | by file names and file beginnings in the archive |
| Implausible size, wrong resolution | by runtime and picture size from the headers of the film; a sample does not count for the runtime |
| Random name | if PAR2, archive and NFO do not reveal a real name either |

**Index → Filtered out** shows for every release the reason and what it is based on. This is where you approve false alarms. The index page counts which rule was wrong how often. What has been deleted already is in the log. Changed filters apply at once to everything that is still stored.

Filtered releases are deleted after three days, random names after one, but not before the check has looked for their real name. They get a quarter of the checks, and up to 50,000 of them may wait. With **Delete hopeless ones at once** the indexer does not wait if neither new parts nor the check can save anything, and cleans up every few minutes. Much of this cannot be decided while reading: whether an upload is complete only shows once its whole time span has been read, and a random name has to be looked up first. If you do not want random names at all, switch off **Look for the real name first**, then they are not even stored.

The samples usually download less than 3 MB per release. With a volume plan it is better to switch them off under **Filters**, but then random names cannot be resolved either.

## Size

Under **General** you set how large the index may get, 50 GB at first. When it is full, filtered releases go first, then the oldest, and the backfill stops. If you raise the limit, it reads the gap again.

One million articles take up about 45 MB. Posts that each have a random name of their own need about 3 KB apiece, but disappear after one day. In addition PostgreSQL needs up to 2 GB for its write-ahead log.

## OIDC

Administrators set up OIDC under **Settings → Sign-in**.

1. Enter the return address shown there at the provider.
2. Fill in issuer address, client ID and secret, and test the provider.
3. Decide whether accounts are created automatically and which groups may enter or administrate.

Behind a reverse proxy, first enter the address under **General → Public address**. The proxy has to pass on `Host` and `X-Forwarded-Proto`.

Signing in uses the authorization code flow, always with PKCE (S256).

**Signing out** at first only ends the session in the indexer. Two switches extend that, both are off at first:

- **Also sign out at the provider** (RP-initiated logout): the browser then goes on to the provider and returns from there. Enter the return address shown at the provider as an allowed "post logout redirect URI". For this the indexer stores the ID token for as long as the session lasts.
- **Accept sign-outs from the provider** (back-channel logout): if the provider signs someone out, their sessions end here as well, a single one or all of them, depending on the message. The provider has to be able to reach the address shown. Some providers refuse to call internal addresses for protection.

API keys stay valid in both cases. To lock someone out entirely, block the account under **Users**.

**Existing accounts:** If someone signs in for the first time and there is an account with the same name, the sign-in page asks for its password once and then links the two. With **Link existing accounts automatically** this happens without a password, by verified email address or else by user name. Only switch it on if you trust everyone at the provider: Pocket ID, for example, lets users change their own user name unless `ALLOW_OWN_ACCOUNT_EDIT=false` is set. Accounts that are already linked are safe either way. Accounts with other names are linked by their owners under **Account**. If that identity had already created a second account without a password, it is merged into the first one.

**Only the provider:** Under **Sign-in page** you can switch off signing in with a password, as soon as your own account is linked, and forward everyone straight to the provider. With `/#/login?password=1` the sign-in page still appears. If the provider fails, `reset-password` (see below) switches passwords on again.

## Operation

```sh
docker compose logs -f                                   # log
docker compose pull && docker compose up -d              # update
docker compose run --rm indexer reset-password <name>    # if nobody can sign in any more
```

Backup and restore:

```sh
docker compose exec db pg_dump -U indexer -Fc indexer > indexer.dump

docker compose stop indexer
docker compose exec -T db pg_restore -U indexer -d indexer --clean --if-exists < indexer.dump
docker compose start indexer
```

The backup contains the password of your provider in plain text, so handle it accordingly. Account passwords and API keys are only stored as hashes.

You already have a PostgreSQL server? Then remove the service `db` and the section `depends_on` from the compose file and set `DATABASE_URL=postgres://name:password@host/database` for the indexer. The maximum size needs the extension `pg_freespacemap`. If the user may not create it, the indexer stops reading when it reaches the limit instead of deleting old releases.

## Development

```
main.go                   start, health check, signals, password reset
internal/
  nntp/                   connections to the news server, headers, character sets
  parse/                  takes subjects, names and NFOs apart, rates and classifies them
  archive/, media/, yenc/ read RAR, 7z, ZIP, PAR2, MKV and MP4, decode articles
  check/                  samples: availability, content, real name
  store/                  PostgreSQL: ingest, search, filters, size, accounts
  scan/                   the jobs, their intervals, limits and pauses
  metadata/               TMDB and TVmaze
  server/                 web interface, JSON API, Newznab, OIDC
  i18n/                   texts in several languages
  fakes/, testdb/         counterparts and databases for tests
web/                      interface without a build step (HTML, CSS, JavaScript)
tools/demo-newsserver/    for trying things out without Usenet access
```

Running and testing takes Go and a PostgreSQL database:

```sh
docker run -d --name testdb -p 5433:5432 -e POSTGRES_PASSWORD=test postgres:18-alpine
export TEST_DATABASE_URL='postgres://postgres:test@localhost:5433/postgres?sslmode=disable'
go test ./...                              # without the variable, tests with a database are skipped

go run ./tools/demo-newsserver &           # port 1119, no TLS, user / secret
DATABASE_URL="$TEST_DATABASE_URL" go run . # http://localhost:8080
```

To run your own changes with Docker Compose, build the image under the same name:

```sh
docker build -t ghcr.io/nvclas/newzdex:latest . && docker compose up -d
```

### Images

[`.github/workflows/image.yml`](.github/workflows/image.yml) runs the tests on amd64 and arm64 and starts the image on both. Every push to `main` that passes is published as `ghcr.io/nvclas/newzdex:latest`, a tag such as `v1.2.0` as `1.2.0` and `1.2`.

## License

Copyright (C) 2026 nvclas

This program is free software under the [GNU General Public License, version 3](LICENSE). It comes without any warranty. The works of others that it contains are listed in [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
