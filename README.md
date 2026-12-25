# FlowForge

Runs workflows written in YAML: HTTP requests, scripts, conditions and delays that depend on each other. One Go program with a web page, a REST API and a SQLite file.

![A finished run with a branch that was skipped](docs/screenshots/run.png)

Portfolio project, started in March 2026 and completed in December 2026. It works and is tested; it has not been used in production.

## What it does

- Starts every task as soon as the tasks before it are done, independent ones at the same time
- Branches, conditions, retries with growing pauses, timeouts for tasks and workflows, cancelling
- Results and parameters flow into later tasks: `${tasks.fetch.json.total}`
- Starts by schedule (cron), by webhook (also signed like GitHub's), through the API or by hand
- Web page to draw or write workflows, follow runs and read logs, on computers and phones
- Secrets come from the environment and are masked in logs and results

```yaml
name: Hello
tasks:
  - id: greet
    type: script
    config:
      env:
        NAME: ${params.name}
      script: echo "Hello $NAME"

  - id: count
    type: script
    depends_on: [greet]
    config:
      env:
        GREETING: ${tasks.greet.stdout}
      script: echo "${#GREETING} characters"
```

[docs/workflows.md](docs/workflows.md) describes everything a workflow can contain. [examples/](examples) has three complete ones.

## Try it

Needs Go 1.26 (Go 1.21 or newer downloads it by itself), and Node 20.19 or newer for the web page.

One file, without a server:

```bash
go run ./cmd/flowforge run -p name=Ann examples/hello.yaml
go run ./cmd/flowforge run examples/weather-report.yaml
```

The server with the web page:

```bash
make build
./bin/flowforge serve      # http://localhost:8080
```

With Docker, which also brings bash, Python and Node for scripts:

```bash
FLOWFORGE_TOKEN=$(openssl rand -hex 32) docker compose up --build
```

## Settings

| Variable                 | Flag         | Default             |                                         |
|--------------------------|--------------|---------------------|-----------------------------------------|
| `FLOWFORGE_ADDR`         | `-addr`      | `127.0.0.1:8080`    | address of the server                   |
| `FLOWFORGE_TOKEN`        |              |                     | token that the page and the API ask for |
| `FLOWFORGE_DB`           | `-db`        | `data/flowforge.db` | SQLite file, created on first start     |
| `FLOWFORGE_UI`           | `-ui`        | `frontend/dist`     | folder of the built web page            |
| `FLOWFORGE_SECRET_<NAME>` |             |                     | value of `${secrets.<NAME>}`            |
|                          | `-max-tasks` | `10`                | tasks that may run at the same time     |

**Who can create a workflow can run any command on the server.** That is the purpose of script tasks. Without a token FlowForge therefore answers only requests from the same computer and refuses to listen on other addresses. Everyone with the token has all rights; there are no user accounts. Put HTTPS in front of it before using it over a network.

## API

Send `Authorization: Bearer <token>` if a token is set. Errors are `{"error": "..."}`. A `PUT` with the header `If-Match: 3` replaces only version 3 and is answered with 412 if somebody has saved another one; without the header it always replaces.

| Method and path                         |                                                        |
|-----------------------------------------|--------------------------------------------------------|
| `GET /api/v1/workflows`                 | list; `search`, `status`, `page`, `page_size`          |
| `POST /api/v1/workflows`                | create from a body in YAML or JSON                     |
| `GET`, `PUT`, `DELETE /api/v1/workflows/{id}` | read, replace, delete (its runs stay)            |
| `PUT /api/v1/workflows/{id}/status`     | `{"status": "inactive"}` switches its triggers off     |
| `POST /api/v1/workflows/{id}/trigger`   | start; body `{"params": {...}}`, answer `{"run_id"}`   |
| `GET /api/v1/runs`                      | list; `workflow_id`, `status`, `page`, `page_size`     |
| `GET /api/v1/runs/{id}`                 | run with tasks and results                             |
| `GET /api/v1/runs/{id}/logs`            | log; `after` = last `seq` you have                     |
| `POST /api/v1/runs/{id}/cancel`         | stop                                                   |
| `POST /api/v1/runs/{id}/retry`          | start again with the same parameters                   |
| `GET /api/v1/stats`                     | numbers of the dashboard                               |
| `GET /api/v1/health`                    | without token                                          |
| `POST /hooks/{path}`                    | webhook, with its own secret instead of the token      |

```bash
curl -X POST localhost:8080/api/v1/workflows \
  -H "Content-Type: application/yaml" --data-binary @examples/hello.yaml
curl -X POST localhost:8080/api/v1/workflows/hello/trigger -d '{"params": {"name": "Ann"}}'
```

## Development

```bash
make test          # Go with the race detector, and the web page
make lint
make run           # server on port 8080
cd frontend && npm run dev    # page on port 3000 that uses it
```

```
cmd/flowforge/                  the commands serve, run and validate
internal/workflow/definition/   YAML and JSON, structure checks
internal/workflow/trigger/      schedules and webhooks
internal/engine/dag/            graph of the tasks
internal/engine/retry/          pauses between attempts
internal/engine/runner/         runs workflows, fills in values
internal/task/                  http, script, condition, delay
internal/exactjson/             reads JSON without rounding numbers
internal/store/                 SQLite
internal/server/                REST API
frontend/                       React page
```

## What it does not do

- One process on one computer: no distributed workers, no high availability. A second server with the same database refuses to start
- Runs do not survive a restart. Stopping waits 20 seconds for them; what is still active then is marked as failed and can be retried
- Scripts are not isolated from the server
- Old versions of a workflow are not kept, only the version a run was started with
- Runs and logs are never deleted automatically

## License

[MIT](LICENSE)
