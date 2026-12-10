# Deployment and upgrades

A push to `main` deploys to production automatically once CI passes
([automatic deployment](#automatic-deployment)). Build and test the release before interrupting the running service. The legacy environment
configuration still starts WWE and CoD BRO. Enabling OutRun requires the structured game
configuration; see [network configuration](architecture.md#network-configuration) and the
[OutRun patch setup](../patches/outrun2006/README.md). Family Feud, WSOP 2008 and Stacked
also use structured configuration. The
[single-IP example](../configs/single-ip.example.json) shares their SDK transport
with WWE and OutRun's native discovery. Keep its common listener in adaptive mode
when both Stacked and OutRun are enabled. Redirect each game's title-specific names
and the four generic SDK discovery names listed in the README. Stacked adds no
listening ports or database migration; its native gameplay uses peer UDP 4070.

## Automatic deployment

[`.github/workflows/deploy.yml`](../.github/workflows/deploy.yml) runs when
"Test and audit" ([`ci.yml`](../.github/workflows/ci.yml)) succeeds on a push to
`main`, the same way Tubisoft deploys. In the `production` environment
(restricted to `main`) it streams `git archive` of that revision over SSH with a
key that may run only [`deploy/angelware-deploy`](../deploy/angelware-deploy):

1. accept only `deploy <40-hex revision>`, under `shared/deployment.lock`;
2. refuse archive paths that are absolute or contain `..`, and unpack the
   revision into `releases/<revision>`;
3. validate the Compose configuration, build `angelware:<revision>` (and the
   capture image when `shared/beta` exists);
4. start PostgreSQL if it is stopped and take this deployment's own `pg_dump`
   into `backups/pre-deploy-<timestamp>-<revision>/angelware.dump`, printing its
   path (migrations cannot be undone by an older image). It uses the deployed
   release's Compose file, before any change the candidate makes. Only a host's
   first deployment, with no `current` release and no PostgreSQL volume, skips it;
5. tag the running image `angelware:rollback`, make the new one
   `angelware:local`, and `docker compose up -d --no-build --wait`. The
   container is healthy once `angelware health` (the image's healthcheck)
   connects to every enabled TCP listener, which happens after migrations;
6. if it does not become healthy within 120 s, retag `:rollback` and bring the
   previous release back up (after a migration this fails; restore the dump from
   step 4 as below); on success, point `current` at the release and keep the ten
   newest pre-deploy dumps.

A failed deployment whose rollback did not come up healthy writes
`shared/recovery-required`, naming its dump; until that file is removed the
deploy script refuses every revision. To restore, with the deployment lock held:

```sh
dump=backups/pre-deploy-<timestamp>-<revision>/angelware.dump  # from the deploy's output
cd ~/angelware-service && bash -euo pipefail -s "$dump" <<'RESTORE'
dump=$1
exec 9>shared/deployment.lock && flock 9   # no deployment can start meanwhile
readlink current                           # the release the dump belongs to
bin/angelware stop angelware
bin/angelware up -d --no-build --wait postgres
test "$(docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' angelware-postgres-1)" = "angelware_postgres "
bin/angelware exec -T postgres pg_restore --list < "$dump" > /dev/null
bin/angelware exec -T postgres dropdb -U angelware --if-exists angelware < /dev/null
bin/angelware exec -T postgres createdb -U angelware angelware < /dev/null
bin/angelware exec -T postgres pg_restore -U angelware -d angelware --no-owner \
  --exit-on-error --single-transaction < "$dump"
bin/angelware up -d --no-build --wait --wait-timeout 120 angelware
rm -f shared/recovery-required             # allow deployments again (only once healthy)
RESTORE
```

The daily `bin/backup` archives (`backups/<timestamp>/`) may have been taken
after a migration, so restore from the dump the failed deployment printed, with
`current` and `angelware:local` pointing at the release that matches the
dump (the previous image is `angelware:rollback`). A deploy that changes the
image restarts the server, which disconnects everyone signed in; merge when a
restart is acceptable.

The host layout is `~/angelware-service/{releases/<revision>, current,
shared/.env, shared/configs/angelware.json, shared/compose.local.yaml,
shared/beta, bin/angelware, bin/backup, backups/}`. `bin/angelware` runs
`docker compose --project-name angelware --env-file shared/.env -f current/compose.yaml
[-f current/compose.beta.yaml] -f shared/compose.local.yaml`, so the project,
its PostgreSQL volume and the capture volume are the same as before the move.
`bin/backup` takes a daily `pg_dump` into `backups/<timestamp>/angelware.dump`,
checks it with `pg_restore --list` and keeps the fourteen newest (the deploy's
`pre-deploy-*` dumps are kept separately); `/etc/cron.d/angelware-backup` runs it
at 03:37 UTC, logging to `shared/backup.log`. It is Tubisoft's `bin/backup` with
AngelWare's names.
`shared/.env` sets `ANGELWARE_CONFIG=/etc/angelware/angelware.json` and
`ANGELWARE_CONFIG_DIR` to the absolute `shared/configs` directory. To set it up
on a new host, as the deploy user (in the `docker` group):

1. Create the layout: `mkdir -m 700 -p ~/angelware-service/{releases,shared/configs,bin,backups}`.
2. Write `shared/.env` (mode 0600, from `.env.example`), the game JSON in
   `shared/configs/`, and `shared/compose.local.yaml` (at least `services: {}`).
   The server runs as UID 65534, so `shared/configs` must be mode 0755 and the
   JSON 0644; with 0700 it exits with `permission denied` and never becomes
   healthy.
   Touch `shared/beta` for the beta capture service and debug log rotation.
3. Install `bin/angelware` and `bin/backup` as above, and the daily cron for
   `bin/backup` as root-owned `/etc/cron.d/angelware-backup`.
4. Install `deploy/angelware-deploy` as root-owned `/usr/local/sbin/angelware-deploy`.
5. Deploy the first revision once by hand with the manual command below, so that
   `current` exists: a failed deployment rolls back to `current`, and the first
   one has none.
6. Add a dedicated ed25519 key to the deploy user's `authorized_keys` as
   `restrict,command="/usr/local/sbin/angelware-deploy" <key>`, and set the
   `production` environment secrets `ANGELWARE_DEPLOY_KEY` (the private key),
   `ANGELWARE_KNOWN_HOSTS` (the host's verified `known_hosts` lines),
   `ANGELWARE_RACK_HOST` and `ANGELWARE_RACK_USER`.

The workflow skips a revision that is no longer the tip of `main` when its turn
comes, so a push whose CI finishes late cannot replace a newer deployment. A
manual deploy is the same command over a normal SSH session:
`git archive <revision> | ssh host 'SSH_ORIGINAL_COMMAND="deploy <revision>" /usr/local/sbin/angelware-deploy'`.

## Manual upgrade (before automatic deployment)

1. Record the running image ID and Git revision, preserve the current `.env` and game JSON
   privately, and tag the old image for rollback. Keep these files outside Git.
2. Fetch the intended commit with a clean working tree and build the production image.
   Hosted beta installations must retain `compose.beta.yaml` and the capture service.
3. Stop only `angelware` to prevent writes, then take a custom-format PostgreSQL backup:

   ```sh
   umask 077
   mkdir -p work/backups
   docker compose stop angelware
   docker compose exec -T postgres pg_dump -U angelware -d angelware -Fc > work/backups/before-upgrade.dump
   docker compose exec -T postgres pg_restore --list < work/backups/before-upgrade.dump > /dev/null
   ```

4. Start the built image with `docker compose up -d --no-build angelware capture` in beta
   mode (omit `capture` for the base stack). PostgreSQL and unrelated game services stay up.
5. Verify the listeners, discovery replies, auth/lobby routing and capture health. Check
   the migration version (4) and the preserved account/profile/stat/file counts. A server smoke
   test does not replace a retail console/emulator test against the hosted address.

Migrations are transactional and serialize through a PostgreSQL advisory lock. Existing WWE
credentials become shared accounts; its profiles, stats and files remain scoped to `svr2007`.
Migration 4 shares friends, friend requests, blocks and friend notifications across titles,
and on the first start afterwards the server adds every account's login ids for the other
titles' name hashing (logged once as `account login ids added`). What happens to existing
rows is listed under [shared accounts](architecture.md#shared-accounts); before upgrading a
populated database, these queries on the backup's restored copy show how many players it touches:

```sql
SELECT count(*) FROM accounts WHERE name <> lower(name);              -- gain the other titles' login id
SELECT lower(name), count(*) FROM accounts GROUP BY 1 HAVING count(*) > 1;  -- names that differ only in case
SELECT count(*) FROM (SELECT DISTINCT user_id, friend_id FROM friends) f; -- existing distinct friendship rows
```

The last count omits reverse rows the union adds and friendships made from
requests sent both ways.

The upgrade does not import a development database or test accounts.

## Rollback

An old binary cannot use a schema newer than it supports. Keep the matching database backup, image and
configuration together. If the rollout changed the schema, stop the new application, restore the complete
pre-upgrade database into a clean database, restore the saved configuration and run the saved
image. Merely switching the image back is insufficient after a schema change. For a release
that keeps the existing schema, restore its image and configuration without replacing current
gameplay data. Restore operations replace newer writes, so preserve an additional incident
backup first if the new server accepted gameplay.

## Diagnostics

For structured configuration, set `log_level` in the game JSON to `debug` for a hosted beta.
Set `ANGELWARE_CAPTURE_EXTRA_UDP_PORTS=3658,4070` when OutRun's native relay and
Stacked are enabled (use only the needed ports for a smaller configuration). The
[diagnostics runbook](beta-diagnostics.md) describes retention and private incident bundles.
Raw captures, `.env` files, database dumps and recovered ticket/key material stay private.
