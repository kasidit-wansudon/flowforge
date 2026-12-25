# Writing workflows

A workflow is a YAML file (JSON with the same fields works too). Unknown fields are refused, so a typing error does not stay unnoticed. `flowforge validate file.yaml` checks a file without running it.

```yaml
name: Report                 # required
id: report                   # default: made from the name; letters, digits, - and _
description: What it is for
timeout: 10m                 # for the whole run, default: none
triggers: []                 # see below
on_failure:
  webhook: https://...       # receives the failed run as JSON
tasks: []                    # at least one
```

## Tasks

```yaml
  - id: fetch                # letters, digits, - and _
    name: Fetch the data     # default: the ID
    type: http               # http, script, condition or delay
    depends_on: [login]      # tasks that must end first
    condition: params.env == prod   # run only if this is true
    timeout: 30s             # for one attempt, default 5m (delay: none)
    retry:
      max_retries: 3
      initial_delay: 2s      # default 1s
      max_delay: 1m          # default 5m
      strategy: exponential  # or linear, fixed
      multiplier: 2          # for exponential
    config: {}               # depends on the type
```

A task starts as soon as all tasks in `depends_on` have ended. Tasks that are ready at the same time run at the same time (at most `-max-tasks` on the whole server, 10 by default). If a workflow has more than one task, each one must be connected to another.

| When                                        | Then                                                   |
|---------------------------------------------|--------------------------------------------------------|
| a task fails                                | everything after it is skipped, other branches go on, the run fails |
| a `condition` is false                      | the task is skipped, the run does not fail             |
| all tasks before a task were skipped        | it is skipped too                                      |
| some were skipped by a condition or a branch, the others succeeded | it runs; this is how branches join again |

### http

| Field                | Default                 |                                                    |
|----------------------|-------------------------|----------------------------------------------------|
| `url`                | required                |                                                    |
| `method`             | `GET`                   |                                                    |
| `headers`            |                         | map                                                |
| `body`               |                         | text, or a map that is sent as JSON                |
| `auth`               |                         | `type: basic`, `bearer` or `apikey` with `credentials` (`username` and `password`; `token`; `header` and `value`) |
| `valid_status_codes` | `[200, 201, 202, 204]`  | everything else is a failure                       |
| `follow_redirects`   | `true`                  |                                                    |
| `max_response_size`  | 10 MB                   | in bytes, the rest is cut off                      |

Result: `status_code`, `headers`, `body`, and `json` if the answer is JSON.

### script

| Field      | Default  |                                                    |
|------------|----------|----------------------------------------------------|
| `script`   | required | the text of the script                             |
| `language` | `bash`   | `bash`, `sh`, `python3` or `node`; must be installed |
| `env`      |          | variables for the script                           |
| `work_dir` |          | folder to run in                                   |

Result: `stdout`, `stderr`, `exit_code`, and `json` if stdout is JSON. An exit code other than 0 is a failure.

A script is done when its own text has ended. What it left in the background has 2 seconds to end and is stopped then. Only after a success a process without connection to the output of the script goes on (`server >/dev/null 2>&1 &`).

A script sees its own variables and `PATH`, `HOME`, `LANG`, `TZ`, `TMPDIR`, not the rest of the environment of the server. That is no sandbox: a script can do everything the user of the server can do.

### condition

```yaml
  - id: check
    type: condition
    depends_on: [fetch]
    config:
      expression: tasks.fetch.json.total > 100
      on_true: big           # optional, a task that depends on this one
      on_false: small
```

The branch that is not taken is skipped. An expression compares two values with `==`, `!=`, `>`, `<`, `>=`, `<=` or `contains`, asks `params.name isEmpty`, or is one value that counts as true or false. Fields are written without `${}`; references work in `expression` too, and what they stand for is only a value, never a part of the expression. There is no `and`, `or` or `not`; use two tasks, or `!=`. The same goes for `condition` of a task, where references are refused.

Numbers are compared by value (`5` is `5.0`). Texts belong into quotes, and stay texts: `params.version == "1.10"` is false for `1.1`.

Result: `result`, `branch`.

### delay

`duration: 30s`, or `until: 2027-01-01T08:00:00Z`.

## Values

These can be used in every text inside `config`, and in `on_failure.webhook`:

| Reference                | Value                                                        |
|--------------------------|--------------------------------------------------------------|
| `${params.name}`         | parameter of the run; nested ones like `${params.user.email}` |
| `${tasks.fetch.json.items.0.id}` | result of a task that ran before                     |
| `${run.id}`              | also `workflow_id`, `trigger`, `started_at`                   |
| `${secrets.API_KEY}`     | environment variable `FLOWFORGE_SECRET_API_KEY` of the server |

A reference to something that does not exist fails the task. A reference to the result of a task that is not before this one is refused when the workflow is checked. Secrets are replaced by `***` in logs and stored results, also when a script prints a single line of a secret with several lines (if it has 8 characters or more). A secret that a script changes, for example by encoding it, is not recognised.

References are refused inside `script`, because a value could contain commands. Put the value into `env` and read the variable, in quotes:

```yaml
    config:
      env:
        NAME: ${params.name}
      script: echo "Hello $NAME"
```

## Triggers

```yaml
triggers:
  - type: cron
    config:
      schedule: "CRON_TZ=Asia/Bangkok 0 7 * * 1-5"   # or @hourly, @every 15m
  - type: webhook
    config:
      path: deploy                                    # POST /hooks/deploy
      secret: ${secrets.DEPLOY_HOOK}
```

Schedules use the time zone of the server unless `CRON_TZ` is given. Runs that were due while the server was off are not made up for.

A webhook call must prove that it knows the secret: either in the header `X-Webhook-Secret`, or by signing the body in `X-Hub-Signature-256` as GitHub does. The body must be a JSON object; it becomes the parameters of the run.

```bash
curl -X POST http://localhost:8080/hooks/deploy \
  -H "X-Webhook-Secret: $DEPLOY_HOOK" -d '{"version": "1.4.0"}'
```

Every workflow can also be started by hand, on the page or through the API.
