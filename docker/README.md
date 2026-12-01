# A node in Docker: momail, motoss and moread

Two containers in one compose file, sharing one data folder and one
configuration:

- **momail**: the mailer. Its image also holds **motoss**, the tosser:
  momail runs it after sessions that brought files and when moread asks
  (`momail.Dockerfile` builds both from their release tags).
- **moread**: the reader, built from its own repository.

Docker restarts each on its own and keeps their logs apart; restarting one
does not stop the other. No supervisord is needed.

## Files

| File | |
|---|---|
| `docker-compose.yaml` | the two services, ports, volumes |
| `momail.Dockerfile` | momail with motoss |
| `config/node.yaml` | the node configuration both read (see `../node.example.yaml` for every part) |

## Setting up

1. Fill in `config/node.yaml`: your node, links and areas, and a new
   `api_token`. To start from the files you have:

   ```
   motoss node-config --mailer config.yaml --tosser motoss.yaml --reader moread.yaml -o config/node.yaml
   ```

   then change its paths to the containers' (`/home/ftn/data/...`) and keep
   the settings marked "Docker" in this folder's `node.yaml`
   (`reader.listen`, `reader.mailer.url`, `mailer.api_token`).

2. Make the data folder, owned by the containers' user (uid 1000), and
   keep the configuration private:

   ```
   mkdir -p data/{logs,mail,nodelist,flags,outbound} data/inbound/{unprotected,partial,temp}
   sudo chown -R 1000:1000 data config
   chmod 600 config/node.yaml
   ```

   (momail does not create the folder of its log file, so `data/logs` must
   be there before the first start.)

   Existing mail and outbound go in `data`, under the paths
   `config/node.yaml` gives (`data/mail/msgbase.sqlite` and so on).

3. Start, and set moread's password from the setup code in its log:

   ```
   docker compose up -d --build
   docker compose logs moread
   ```

   Then open http://127.0.0.1:8090.

## Notes

- **`config` is mounted as a folder**, writable for momail's container:
  motoss saves areafix subscriptions and new areas by writing a new file
  beside `node.yaml` and renaming it over the old one, which a single-file
  mount refuses. moread mounts it read-only.
- **momail reloads** only when its own part of `node.yaml` changes (with
  `-w`), so motoss's areafix edits do not restart the mailer.
- **momail's API** is reachable only on the compose network (moread uses
  it as `http://momail:8080`). Publish `127.0.0.1:8080:8080` in the compose
  file to use momail's dashboard from the host.
- **moread** is published on 127.0.0.1 only. To reach it from elsewhere,
  put a reverse proxy with HTTPS in front and set `secure_cookie: true` in
  the `reader` section.
- **Versions:** `MOMAIL_VERSION` and `MOTOSS_VERSION` in
  `momail.Dockerfile`, and the tag in moread's `build:` line.
