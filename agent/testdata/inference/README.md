# Local model runners

What the agent can expect to find when it looks for model runners on its own
machine: the port each one uses, whether it listens on loopback or on every
address, how it lists models, how to tell it from the others, what it does
when it wants a key, and how it streams. It is the research for the local
inference plan, and the samples next to this file are the test data for the
probe and the gateway.

Two runners were run for real, on 2026-12-17, and their sections say
**Tried**: Ollama and llama-server. Their samples are what came back, with
only machine-specific paths shortened. Everything else was read, not run, and
its section says **Read only** with the version and commit it was read at;
every source link is a permanent link at that tag or commit. Inside a section,
(code) means read in the source, (docs) in the project's own docs, and (bug
report) in its official issue tracker. A read-only sample is made up from the
code or the docs and says which; model names, ids, times and token counts in
those are examples, not captures. No sample holds a real key, host name or
path.

On 2026-12-24 seven were run on Linux without a GPU and asked through Bield's
`/v1`: Ollama v0.40.25, llama-server, llama-swap, KoboldCpp v1.127.1, LocalAI
v5.3.1, Docker Model Runner and vLLM. The agent's finder named each one. All
seven answered chat completions, the Responses API and Anthropic's Messages
API, the last two streamed too. Ollama, KoboldCpp and LocalAI have no
`/v1/messages/count_tokens` and answer 404. The samples weren't taken again.

Each sample folder has at least one model list (`*.json`) and one streamed
chat reply (`*.sse`), apart from GPT4All, which can't stream.

## Runners

| Runner                                          | Port the plan has | Port found                                        | Listens on by default          | Models                                           | Source                              |
| ----------------------------------------------- | ----------------- | ------------------------------------------------- | ------------------------------ | ------------------------------------------------ | ----------------------------------- |
| [Ollama](#ollama)                               | 11434             | 11434                                             | 127.0.0.1 (Docker: all)        | `/api/tags`, loaded `/api/ps`, `/v1/models`      | tried, v0.40.23                     |
| [LM Studio](#lm-studio)                         | 1234              | 1234                                              | 127.0.0.1                      | `/v1/models`, `/api/v1/models`, `/api/v0/models` | read only, 0.4.31                   |
| [vLLM](#vllm)                                   | 8000              | 8000                                              | all                            | `/v1/models`                                     | read only, v0.35.0                  |
| [SGLang](#sglang)                               | 30000             | 30000                                             | 127.0.0.1                      | `/v1/models`                                     | read only, v1.0.0                   |
| [llama-server](#llama-server-llamacpp)          | 8080              | **9931** (8080 in Docker and before October 2026) | 127.0.0.1 (Docker: all)        | `/v1/models`                                     | tried, b13435                       |
| [llamafile](#llamafile)                         | 8080              | 8080                                              | 127.0.0.1                      | `/v1/models`                                     | read only, 0.10.7                   |
| [llama-swap](#llama-swap)                       | 8080              | 8080                                              | all                            | `/v1/models`                                     | read only, v284                     |
| [LocalAI](#localai)                             | 8080              | 8080                                              | all                            | `/v1/models`                                     | read only, v5.2.0                   |
| [text-generation-webui](#text-generation-webui) | 5000              | 5000, only with `--api`                           | 127.0.0.1                      | `/v1/models`                                     | read only, v4.9                     |
| [TGI](#text-generation-inference-tgi)           | 3000 or 8080      | 3000 (Docker: 80, usually published as 8080)      | all                            | `/info`, `/v1/models`                            | read only, v3.3.7                   |
| [Jan](#jan)                                     | 1337              | 1337, off until started                           | 127.0.0.1                      | `/v1/models`                                     | read only, v0.8.8                   |
| [KoboldCpp](#koboldcpp)                         | 5001              | 5001                                              | all                            | `/v1/models`, `/api/v1/model`                    | read only, v1.126.2                 |
| [Xinference](#xinference)                       | 9997              | 9997                                              | 127.0.0.1 (`xinference-local`) | `/v1/models`                                     | read only, v5.0.0                   |
| [mlx_lm.server](#mlx_lmserver)                  | 8080              | 8080                                              | 127.0.0.1                      | `/v1/models`                                     | read only, v0.32.2                  |
| [TabbyAPI](#tabbyapi)                           | 5000              | 5000                                              | 127.0.0.1 (Docker: all)        | `/v1/models`                                     | read only, main `9c601088440e`      |
| [Aphrodite (Sonar)](#aphrodite-now-sonar)       | 2242              | 2242                                              | all                            | `/v1/models`                                     | read only, v0.26.0                  |
| [LMDeploy](#lmdeploy)                           | 23333             | 23333                                             | all                            | `/v1/models`                                     | read only, v0.18.0                  |
| [Docker Model Runner](#docker-model-runner)     | 12434             | 12434                                             | 127.0.0.1 (published)          | `/engines/v1/models`, `/v1/models`               | read only, v1.2.10                  |
| [NIM](#nvidia-nim)                              | 8000              | 8000                                              | container, published by Docker | `/v1/models`                                     | read only, 2.1.7 (docs only)        |
| [MLC LLM](#mlc-llm)                             | 8000              | 8000                                              | 127.0.0.1                      | `/v1/models`                                     | read only, v0.26.dev0               |
| [Lemonade](#lemonade)                           | 8000              | **13305** (8000 before v10.1.0)                   | 127.0.0.1 and ::1              | `/api/v1/models`, `/v1/models`                   | read only, v2026.51.5               |
| [GPT4All](#gpt4all-later)                       | 4891              | 4891                                              | 127.0.0.1                      | `/v1/models`                                     | read only, v3.10.0; [later](#later) |

Changes to the plan's port table:

- **llama-server** moved to 9931 in October 2026. 8080 stays in the probe
  list because the Docker image, older builds and llamafile still use it;
  9931 joins it.
- **Lemonade** moved to 13305 in v10.1.0; 8000 is only for older builds. Its
  own llama.cpp children take 8001 and up.
- **TGI** is 3000 when run natively and 80 in Docker, which the docs publish as 8080. Keep both 3000 and 8080.
- **Docker Model Runner** has more ports: 12435 for Docker Cloud, 12444 and
  12445 with TLS, and a Unix socket only when `MODEL_RUNNER_PORT` is unset.
- **Most Python servers listen on every address** by default: vLLM,
  Aphrodite, LMDeploy, TGI and the `xinference-supervisor`. SGLang,
  text-generation-webui, TabbyAPI, MLC LLM, mlx_lm.server and
  `xinference-local` listen on 127.0.0.1. The agent only probes loopback
  either way.
- **Keys are on by default** for TabbyAPI and Xinference, so on a fresh install
  both show as "needs its own key".

## Telling 8000, 8080 and 5000 apart

Each row is one GET that answers without loading a model. Read the `Server`
header from whatever comes first.

| Port | Runner                    | Tell it by                                                                                          |
| ---- | ------------------------- | --------------------------------------------------------------------------------------------------- |
| 8000 | vLLM                      | `owned_by: "vllm"`; `GET /version` gives only `{"version":...}`                                     |
| 8000 | NIM                       | `Server: nginx/...`; `GET /v1/health/ready` and `GET /v1/metadata` answer                           |
| 8000 | MLC LLM                   | `owned_by: "MLC-LLM"`; `GET /health` is 404 `{"detail":"Not Found"}`                                |
| 8000 | LMDeploy proxy            | `GET /nodes/status` answers; models have `owned_by: "lmdeploy"`                                     |
| 8000 | Lemonade (before v10.1.0) | `owned_by: "lemonade"`, `created: 1234567890`; `GET /live` answers                                  |
| 8080 | llama-server              | `Server: llama.cpp`, `owned_by: "llamacpp"`, `GET /props` has `build_info`                          |
| 8080 | llamafile                 | the same as llama-server, plus ids or `model_path` starting `/zip/`, or a process named `llamafile` |
| 8080 | llama-swap                | `owned_by: "llama-swap"`; `GET /health` gives the text `OK`                                         |
| 8080 | LocalAI                   | `GET /.well-known/localai.json` answers; models have no `owned_by`                                  |
| 8080 | mlx_lm.server             | `Server: BaseHTTP/0.6 Python/...`; models have no `owned_by`                                        |
| 8080 | TGI in Docker             | `GET /info` has `"router":"text-generation-router"`; `owned_by` equals the id                       |
| 8080 | Open WebUI (skip)         | no `/v1/models`; `GET /api/config` has a `name` with `Open WebUI`                                   |
| 5000 | text-generation-webui     | `owned_by: "user"`, `created: 0`; `GET /health` and `GET /.well-known/serviceinfo` are 404          |
| 5000 | TabbyAPI                  | `GET /.well-known/serviceinfo` (no key) names `TabbyAPI`; `owned_by: "tabbyAPI"`                    |

Both 5000 servers send uvicorn's default headers, so the header doesn't help
there.

## Who runs it

`ss -p` names the process behind a port only to root, or to the user that runs
it. `ss -e` tells anyone the socket's cgroup, on systems from about 2021 on
([kernel](https://lore.kernel.org/bpf/20200430155115.83306-2-zeil@yandex-team.ru/T/),
[iproute2](https://lore.kernel.org/netdev/20200509165202.17959-2-zeil@yandex-team.ru/)).
It has the systemd unit, or the container's ID when it uses the host's
network. A port that a container publishes is in `docker.service`'s cgroup, so
the agent asks `docker ps` for the container, and never reports
`docker.service` itself. Seen with Docker 29.7.1 and iproute2 6.19.0 on Ubuntu
26.04.

## Probe order

For each port, stop at the first step that names the runner:

1. **Skip Bield's own hub:** a reply with an `X-Bield` header.
2. **`GET /info` first, on every port:** `"router":"text-generation-router"`
   is TGI. Every port, not only 3000 and 8080, because TGI usually runs in
   Docker, where the host port belongs to Docker (`docker-proxy` on Linux,
   Docker Desktop on macOS) and not to a TGI process. Then skip step 3: TGI's
   `GET /` is its health check, which can run a generation (see
   [GETs to never send](#gets-to-never-send)). Its models come from this
   reply and `GET /v1/models`. Any reply without that field goes on, whatever
   its status: most runners answer `/info` with 404 or 401, but LM Studio
   and AnythingLLM answer unknown routes with 200.
3. **`GET /`, unless step 2 found TGI:** `Ollama is running` (text) is Ollama;
   `Docker Model Runner is running` is Docker Model Runner; the JSON string
   `"SGLang is running"` is SGLang. Read the `Server` header on the port's
   first reply: `llama.cpp`, `KoboldCppServer`, `BaseHTTP` (mlx_lm.server, a
   hint only) and `nginx` (NIM, a hint only). llama-server answered 415 to a
   `GET /` without an `Accept` header, with the header still on it.
4. **`GET /v1/models`:** keep the reply only if it has the OpenAI
   `{"data":[{"id":...}]}` shape. `owned_by` names most runners: `library`
   Ollama, `organization_owner` LM Studio, `vllm`, `sglang`, `sonar` (or
   `aphrodite`) Aphrodite, `lmdeploy`, `MLC-LLM`, `lemonade`, `docker`,
   `llamacpp` (llama-server or llamafile), `llama.cpp` with `created: 1` Jan,
   `koboldcpp`, `llama-swap`, `user` text-generation-webui, `tabbyAPI`, `xinference`, the
   id itself for TGI, `humanity` GPT4All (later). A 401 means status
   `needs-key`, and the list is hidden, so name the runner another way: the
   `Server: llama.cpp` header from step 3 still names llama-server and
   llamafile; a 401 body with `"src":"llama-swap"` is llama-swap; a flat
   `{"message":"Unauthorized.",...,"object":"error"}` with no outer `error`
   key is LMDeploy (a weak sign). Otherwise go on to step 5.
5. **Checks that need no key, for the rest:**
   - `GET /api/extra/version`: `"result":"KoboldCpp"` with
     `Server: KoboldCppServer` is KoboldCpp. Aphrodite answers it too, with a
     hard-coded `{"result":"KoboldCpp","version":"1.63"}` and no such header,
     so the same reply without the header is Aphrodite, even when its key
     hides `owned_by`.
   - `GET /.well-known/localai.json` (LocalAI), `GET /.well-known/serviceinfo`
     (TabbyAPI), `GET /lmstudio-greeting` (LM Studio), `GET /v1/cluster/auth`
     (Xinference), `GET /props` (llama.cpp family; KoboldCpp answers it too,
     so the check above runs first).
   - Only after a 401 in step 4, as weak signs: `GET /version` with only
     `{"version":...}` is vLLM (Aphrodite gives the same, and the first check
     has caught it by now); `GET /live` with `{"status":"ok"}` is Lemonade;
     `GET /openapi.json` with `info.title` `Jan API Server Endpoints` is Jan,
     with `/v1/internal/...` paths text-generation-webui, and with
     `/microserving/...` paths MLC LLM.
   - Then the proxy checks in
     [Proxies and chat apps to skip](#proxies-and-chat-apps-to-skip).
6. **Ollama's own list:** only after `GET /` said Ollama, read `/api/tags` and
   `/api/ps`. Docker Model Runner, KoboldCpp, Lemonade and SGLang answer
   Ollama's paths too.
7. **Nothing matched:** an OpenAI-shaped list with an unknown `owned_by` is
   kind `openai`, unless one of the proxy checks matched. LiteLLM's list has
   `owned_by: "openai"`, so the proxy check must run before this. A server
   whose `/v1/models` gave 401 or 403 and that steps 4 and 5 can't name is
   kind `openai` too, with status `needs-key`, but only when its process
   matches a runner's fingerprint: any web app, such as Jenkins or a Spring
   app, answers 401 or 403, so without that it is left out. With a key on,
   that is SGLang (every route but `/health`, `/ready` and `/metrics` needs
   the key, and `/health` is on the never-send list), and LM Studio if its
   greeting needs the key too (its docs say every request does; not
   checked).

With a key on, the runners whose GETs never answer 401 need none of this:
KoboldCpp and TGI guard only POSTs, and Ollama, mlx_lm.server, Docker Model
Runner and NIM have no key.

The process scan has to skip the servers a runner starts for itself: Ollama's
`llama-server` and `ollama runner` children, Lemonade's llama.cpp children on
8001 and up, Jan's `jan-llama-worker`, Docker Model Runner's
`llama-server`, llama-swap's children on 5800 and up, and the children of
llama-server's own router mode.

## GETs to never send

All of these change something or start work, even though they are GETs:

- **llama-server, llamafile:** any GET with `?model=` in router mode (it loads
  the model), and `/slots` or `/lora-adapters` (they wake a sleeping model).
- **SGLang:** `/health` and `/health_generate` (they run a generation),
  `/flush_cache`, `/freeze_gc`, `/set_trace_level`, `/open_session`,
  `/close_session`, and the memory and profiling GETs.
- **vLLM:** `/health_generate`.
- **TGI:** `/`, `/health` and `/ping` can run a generation after a failure.
  This is why the probe sends `GET /info` first on every port (step 2).
- **LMDeploy:** `/terminate`, and `/nodes/terminate_all` on its proxy.
- **llama-swap:** `/unload` (stops every model), `/upstream/<model>/...` and
  the `?model=` GETs (they start one).
- **Docker Model Runner:** `/models/<name>?remote=true` (asks the registry)
  and `/models/<name>/export`.
- **LiteLLM:** `/health` (calls every configured model, maybe paid ones) and
  `/health/drain`.
- **AnythingLLM:** `/api/env-dump` (writes its config to disk).
- **Xinference:** never send a guessed key; wrong keys get 127.0.0.1 banned
  with 429.

## Later

- **GPT4All:** it can't stream, it refuses unknown request fields, and with
  its API switched off it still holds 4891 and answers 401 to everything.
  Recognise it by `owned_by: "humanity"` and leave it out. Details in its
  section.

Every other runner in the plan's table can be told apart and is
OpenAI-compatible, so it stays. The one weak pair is llamafile and
llama-server, which run the same server code: when neither a `/zip/` id nor
the process name says llamafile, call it llama-server.

## Proxies and chat apps to skip

These are not local runners. All three can forward to paid cloud APIs, so
the agent should recognise them and leave them out. All three can be moved
to 5000, 8000 or 8080 (or any port), so a port alone can't be trusted.
Recognise them with GETs only, and require a JSON content type.

**LiteLLM proxy**

- Read: v1.114.0 (commit `e21b5480b762`), read on 2026-12-17.
- Port and bind: 4000 on `0.0.0.0` (all addresses). `--port`/`PORT` and
  `--host`/`HOST` change it. The docs Docker example maps
  `-p 127.0.0.1:4000:4000` (docs).
- Safe GETs: `GET /health/liveliness` (no key) returns the JSON string
  `"I'm alive!"`. `GET /` serves an HTML page titled `LiteLLM API`.
  `/openapi.json` has `info.title: "LiteLLM API"`. `GET /v1/models` (open
  when no master key is set) has `created: 1677610602` and
  `owned_by: "openai"` on every entry. With a master key, `/v1/models`
  gives 401 `{"error":{"message":"Authentication Error, No api key passed
in.","type":"auth_error","param":null,"code":"401"}}`.
- Never send: `GET /health`, which runs a live check against every
  configured model (real, maybe paid, upstream calls). `GET /health/drain`,
  which takes the worker out of rotation when enabled.
- Links:
  [CLI host and port](https://github.com/BerriAI/litellm/blob/v1.114.0/litellm/proxy/proxy_cli.py#L1138-L1139),
  [health endpoints](https://github.com/BerriAI/litellm/blob/v1.114.0/litellm/proxy/health_endpoints/_health_endpoints.py#L1600-L1621),
  [liveliness](https://github.com/BerriAI/litellm/blob/v1.114.0/litellm/proxy/health_endpoints/_health_endpoints.py#L2467-L2485),
  [created constant](https://github.com/BerriAI/litellm/blob/v1.114.0/litellm/constants.py#L2136-L2138)

**Open WebUI**

- Read: v0.14.1 (commit `1a60bc562b5f`), read on 2026-12-17.
- Port and bind: 8080 on `0.0.0.0` for `open-webui serve` and Docker
  (`PORT`/`HOST`, `--port`/`--host`). The docs `docker run` maps
  `-p 3000:8080`, so the host port is often 3000 (docs).
- Safe GETs: `GET /api/config` (no key) has `"status":true` and a `name`
  that always contains `Open WebUI` (a custom name gets ` (Open WebUI)`
  added). `GET /api/version` gives `{"version":...,"deployment_id":...}`.
  `GET /health` gives `{"status":true}`. There is no `/v1/models` at the
  root; `GET /api/models` needs a login and gives 401
  `{"detail":"Not authenticated"}`.
- Never send: nothing found that changes state on a GET.
- Links:
  [serve host and port](https://github.com/open-webui/open-webui/blob/v0.14.1/backend/open_webui/__init__.py#L38-L41),
  [/api/config body](https://github.com/open-webui/open-webui/blob/v0.14.1/backend/open_webui/main.py#L2484-L2489),
  [WEBUI_NAME suffix](https://github.com/open-webui/open-webui/blob/v0.14.1/backend/open_webui/env.py#L1001-L1003),
  [401 check](https://github.com/open-webui/open-webui/blob/v0.14.1/backend/open_webui/utils/auth.py#L434-L447)

**AnythingLLM**

- Read: v1.21.0 (commit `05e3446c4508`), read on 2026-12-17.
- Port and bind: 3001 (`SERVER_PORT`), all addresses (`app.listen(port)`
  with no host). The desktop app binds 127.0.0.1 by default (docs); its
  port was not found.
- Safe GETs: `GET /api/ping` (no key) gives `{"online":true}`.
  `GET /api/system/multi-user-mode` gives `{"multiUserMode":<bool>}`.
  Unless `NODE_ENV` is `development` (Docker sets `production`), any
  unmatched GET, including `/v1/models` and `/health`, returns 200 HTML
  titled
  `AnythingLLM | Your personal LLM trained on anything`. Its model list is
  `GET /api/v1/openai/models` (ids are workspace slugs); without a key it
  gives 403 `{"error":"No valid api key found."}`.
- Never send: `GET /api/env-dump`. It needs no key and writes the in-memory
  config to `.env` in production.
- Links:
  [port](https://github.com/Mintplex-Labs/anything-llm/blob/v1.21.0/server/index.js#L94-L95),
  [ping and env-dump](https://github.com/Mintplex-Labs/anything-llm/blob/v1.21.0/server/endpoints/system.js#L97-L112),
  [HTML catch-all](https://github.com/Mintplex-Labs/anything-llm/blob/v1.21.0/server/index.js#L131-L162),
  [403 body](https://github.com/Mintplex-Labs/anything-llm/blob/v1.21.0/server/utils/middleware/validApiKey.js#L12-L35)

Samples in `proxies/`: `litellm-models.json` (code), `litellm-401.json`
(code), `openwebui-401.json` (code), `anythingllm-models.json` (code),
`anythingllm-403.json` (code).

## Ollama

Tried: Ollama v0.40.23 (commit `eaa0a17dfbf6`), the official Linux x86-64
release archive checked against the release's `sha256sum.txt`, run on
2026-12-17 on CPU with `smollm2:135m` and `all-minilm` pulled from the Ollama
registry. Facts marked (code) or (docs) were read at the same tag and not seen
in the run.

- **Port:** 11434, changed only with `OLLAMA_HOST` (`host`, `host:port` or
  `:port`); `ollama serve` has no port flag (code). The run used
  `OLLAMA_HOST=127.0.0.1:11434`.
- **Listens on:** 127.0.0.1 by default (code, docs). The official Docker image
  sets `OLLAMA_HOST=0.0.0.0:11434` (code).
- **Models:** `GET /api/tags` lists every pulled model (available).
  `GET /api/ps` lists loaded ones: `{"models":[]}` until the first chat, then
  one entry per model with `expires_at`, `size_vram` and `context_length`.
  `GET /v1/models` gives `{"object":"list","data":[...]}` with `owned_by:
"library"` (the registry namespace) and `created` set to the pull time, and
  `GET /v1/models/<id>` gives one model or a 404 `not_found_error`. Ids look
  like `smollm2:135m`. `/api/tags` rows with `remote_model` and `remote_host`
  are cloud models, not local ones (code).
- **Type and context:** `/api/tags` has `capabilities` (`["completion"]`,
  `["embedding"]`, also `vision`, `tools`, `thinking` (code)) and
  `details.context_length` (the model's trained window: 8192 for smollm2, 512
  for all-minilm). `/api/ps` has the loaded window in `context_length` (4096
  for smollm2, 256 for all-minilm) and `runner` (`llamacpp`).
- **Loading:** `GET /api/tags` and then `GET /v1/models` did not load a model
  (`/api/ps` stayed empty after them). A chat loads the model; it stays
  loaded for 5 minutes (`expires_at`).
- **Fingerprint:** `GET /` answers `Ollama is running` as `text/plain`.
  `GET /api/version` gives `{"version":"0.40.23"}`. No `Server` header;
  `/api/*` replies are `application/json; charset=utf-8`, `/v1/*` replies plain
  `application/json`. Process `ollama serve`. Each loaded model starts a child
  `lib/ollama/llama-server --model <blob> --port <random> --host 127.0.0.1
--no-webui --offline` that answers like a standalone llama-server
  (`Server: llama.cpp`, `owned_by: "llamacpp"`, ids are blob paths); MLX models
  start `ollama runner --model ... --parent-pipe` instead (code). The process
  scan must skip both. Docker image `ollama/ollama` (docs). Docker Model Runner,
  KoboldCpp, Lemonade and SGLang also answer `/api/tags` or `/api/version`, so
  only `GET /` proves Ollama.
- **With a key:** the server has no key. A request with `Authorization: Bearer
test-key` got the same 200. The guards are elsewhere: a request with a
  non-local `Host` header got 403 with an empty body, and so did a request with
  `Origin: http://example.test` and a CORS preflight from it (`OLLAMA_ORIGINS`
  adds origins (code)).
- **Streaming:** `data: {...}` lines with a blank line between them, `[DONE]`
  last, `Content-Type: text/event-stream`. No role-only first chunk: the first
  chunk has `role` and the first content together. `system_fingerprint` is
  `fp_ollama`. The last content chunk has `delta: {}` and `finish_reason`. With
  `stream_options.include_usage` one more chunk comes with `choices: []`,
  `usage` and Ollama's own `timings`. Native `/api/chat` streams
  `application/x-ndjson`, one JSON object per line, ending with `"done":true`.
- **For the gateway:** keep `Host` as `127.0.0.1:11434` or `localhost:11434`,
  and don't forward the browser's `Origin`, or Ollama answers 403. A chat for a
  model that isn't pulled gets 404 `model 'x' not found` (`not_found_error`).
  The first chat to an unloaded model waits for it to load (up to
  `OLLAMA_LOAD_TIMEOUT`, 5 minutes by default (code)).
- **Not found:** nothing missing for the probe; the cloud model rows were not
  seen in the run.

Samples in `ollama/`, all from the run: `api-tags.json`, `api-ps-empty.json`,
`api-ps.json`, `api-version.json`, `root.txt`, `v1-models.json`,
`v1-model.json`, `v1-model-not-found.json`, `chat.sse`, `chat-usage.sse`,
`api-chat.ndjson`, `runner-child-v1-models.json` (the child llama-server's
`/v1/models`, paths shortened to `/models/blobs/...`) and `headers.txt` (the
reply headers, without dates). In `api-tags.json` the `parent_model` path comes
from the model's registry manifest and has its user name replaced. The
`Content-Length` values in `headers.txt` are from the original replies, so
the one for `/api/tags` (958) is longer than the shortened `api-tags.json`
(952 bytes).

Sources:

- [Default host and port, OLLAMA_HOST](https://github.com/ollama/ollama/blob/v0.40.23/envconfig/config.go#L20-L60)
- [Host header check](https://github.com/ollama/ollama/blob/v0.40.23/server/routes.go#L2328-L2391)
- [Allowed origins](https://github.com/ollama/ollama/blob/v0.40.23/envconfig/config.go#L85-L109)
- [/api/tags fields](https://github.com/ollama/ollama/blob/v0.40.23/api/types.go#L1077-L1088)
- [/api/ps fields](https://github.com/ollama/ollama/blob/v0.40.23/api/types.go#L1090-L1101)
- [/v1/models from the model list](https://github.com/ollama/ollama/blob/v0.40.23/openai/openai.go#L519-L541)
- [llama-server child arguments](https://github.com/ollama/ollama/blob/v0.40.23/llm/llama_server.go#L402-L430)
- [Docker image environment](https://github.com/ollama/ollama/blob/v0.40.23/Dockerfile#L322-L325)
- [Release v0.40.23](https://github.com/ollama/ollama/releases/tag/v0.40.23)

## LM Studio

Read only: LM Studio 0.4.31 (closed source), docs `lmstudio-ai/docs` (commit
`8c7159be3ffe`), CLI `lmstudio-ai/lms` (commit `f2451dca8413`) and SDK tag
`release-57-86de38a`, read on 2026-12-17. Links below are at those commits.
The server is not public and docs and lms have no releases, so main is used.
(bug report) marks unverified user reports in the official bug tracker.

- **Port:** 1234, changed with `lms server start --port`, the last used port,
  or the app's "Server Port" setting (docs). Bionic, a separate LM Studio
  product, uses 1235. An internal SDK WebSocket server uses one of 41343,
  52993, 16141, 39414, 22931.
- **Listens on:** 127.0.0.1 by default. `--bind` or `LMS_SERVER_HOST` change it;
  the app's "Serve on Local Network" switch binds a LAN address (docs).
- **Models:** `GET /v1/models` lists all downloaded models when JIT loading is
  on (the default), only loaded ones when it is off (docs). Items have only
  `id`, `object`, `owned_by` (bug report). `GET /api/v1/models` (0.4.0+) uses a
  `models` wrapper with `key` and `loaded_instances[]`; legacy
  `GET /api/v0/models` has `state` `loaded`/`not-loaded` (docs). Ids are keys
  like `qwen2.5-7b-instruct` or `google/gemma-4-26b-a4b`.
- **Type and context:** not in `/v1/models`. `/api/v1/models` gives `type`,
  `capabilities.vision`, `max_context_length` and the loaded
  `config.context_length`; `/api/v0/models` gives `type` and
  `max_context_length` (docs).
- **Loading:** no GET list is documented as loading (docs). With JIT on, any
  inference POST loads its model and Auto-Evict can unload others (docs).
  Never send `POST /api/v1/models/load` or `/download`.
- **Fingerprint:** `GET /lmstudio-greeting` gives 200 with `"lmstudio": true`
  (lms checks this). `GET /lms-status` on the internal port gives
  `{package, version}`, package `lmstudio`, `daemon` or `bionic`.
  `owned_by: "organization_owner"`, `X-Powered-By: Express` (bug report).
  The headless app runs with `--run-as-service`. No Docker image found.
- **With a key:** off by default; "Require Authentication" (0.4.0+) turns it
  on, sent as `Authorization: Bearer sk-lm-...` (docs). A missing key gets 401
  JSON, `"code":"invalid_api_key"`, no `WWW-Authenticate` (bug report). Docs
  say every REST request then needs a token.
- **Streaming:** standard SSE `data: ... [DONE]`, `text/event-stream` with no
  charset (bug report). No role-only chunk: role comes with the first content.
  The last chunk has `delta:{}`. `system_fingerprint` is the model id (bug
  report). Usage chunk only with `stream_options.include_usage` (docs).
- **For the gateway:** `model` must be the LM Studio key (docs). A first
  request to an unloaded model is slow. Unknown routes answer 200 (bug
  report), so check bodies, not status. CORS is off by default.
- **Not found:** the rest of the greeting body and whether it stays open with
  auth on; the full 401 message and wrong-key body; usage and in-stream error
  shapes; OS process names; max body size.

Samples in `lmstudio/`: `models.json` (bug report), `api-v1-models.json`
(docs), `api-v0-models.json` (docs), `chat.sse` (bug report), `401.json` (bug
report, message elided by the reporter), `lmstudio-greeting.json` (code, only
the checked field), `lms-status.json` (code, version value is an example).

Sources:

- [lms greeting probe and port 1234](https://github.com/lmstudio-ai/lms/blob/f2451dca8413d4ed67cb2e8ec82a545d77499ed8/src/createClient.ts#L17-L52)
- [lms server start port and bind](https://github.com/lmstudio-ai/lms/blob/f2451dca8413d4ed67cb2e8ec82a545d77499ed8/src/subcommands/server.ts#L84-L128)
- [SDK lms-status probe](https://github.com/lmstudio-ai/lmstudio-js/blob/release-57-86de38a/packages/lms-common-server/src/findOrStartLlmster.ts#L177-L214)
- [Docs: /api/v1/models](https://github.com/lmstudio-ai/docs/blob/8c7159be3ffe364af10aa8ae6f5a7570e9402089/1_developer/2_rest/list.md#L10-L235)
- [Docs: JIT and /v1/models](https://github.com/lmstudio-ai/docs/blob/8c7159be3ffe364af10aa8ae6f5a7570e9402089/1_developer/0_core/headless.md#L71-L79)
- [Docs: authentication](https://github.com/lmstudio-ai/docs/blob/8c7159be3ffe364af10aa8ae6f5a7570e9402089/1_developer/0_core/authentication.mdx#L8-L56)
- [Bug report #1323: /v1/models body](https://github.com/lmstudio-ai/lmstudio-bug-tracker/issues/1323)
- [Bug report #2655: 401 body](https://github.com/lmstudio-ai/lmstudio-bug-tracker/issues/2655)

## vLLM

Read only: vLLM v0.35.0 (commit `4cc0dd4cb95e`), read on 2026-12-17.
Links below are at that commit. This covers the default Python server, not
the opt-in Rust frontend (`VLLM_USE_RUST_FRONTEND=1`).

- **Port:** 8000, changed with `--port`. No env var sets it (`VLLM_PORT` is
  an internal port). `--uds <path>` serves on a Unix socket instead. Docker
  examples map `-p 8000:8000` (docs).
- **Listens on:** all IPv4 addresses by default. `--host` is unset, so it
  binds `""` and logs `http://0.0.0.0:8000`. The quickstart says localhost
  (docs), but the code binds all. `--host 127.0.0.1` limits it.
- **Models:** `GET /v1/models` lists what is loaded: one card per
  `--served-model-name` (else the `--model` value), then one card per loaded
  LoRA adapter. Nulls are kept. `id` is the served name. `root` is the
  `--model` value (HF repo id or local path). LoRA cards have `parent` set to
  the base name.
- **Type and context:** `max_model_len` on base cards is the context length
  (null on LoRA cards). Model type is not given.
- **Loading:** no GET loads a model. Loading is POST only
  (`/v1/load_lora_adapter`, and only with `VLLM_ALLOW_RUNTIME_LORA_UPDATING`).
  Don't send `GET /health_generate`: it runs a GPU probe (docs).
- **Fingerprint:** `owned_by: "vllm"` plus a `permission` array with
  `modelperm-` ids. `GET /version` returns only `{"version":"0.35.0"}`.
  `/metrics` names start with `vllm:`. `system_fingerprint` is
  `vllm-<version>[-tpN...]-<hash8>`. Process `vllm serve <model>` (or the
  deprecated `python -m vllm.entrypoints.openai.api_server`); engine child
  title `VLLM::EngineCore` if `setproctitle` is installed. Image
  `vllm/vllm-openai` (docs), entrypoint `vllm serve`. No vLLM header.
- **With a key:** `--api-key` (several allowed) or `VLLM_API_KEY`. Only paths
  under `/v1`, `/v2`, `/inference`, `/cohere` are guarded. A missing or wrong
  `Authorization: Bearer` key gets 401 `{"error":"Unauthorized"}`, a string,
  not an OpenAI error object. Open: `/version`, `/health`, `/ping`, `/load`,
  `/metrics`, `/tokenize`, `/invocations`, `/docs`, `/openapi.json` (docs).
- **Streaming:** standard SSE, compact JSON, ends with `data: [DONE]`. The
  first chunk is role-only (`{"role":"assistant","content":""}`). Some fields
  are sent as `null` (`logprobs`, `token_ids`, `kv_transfer_params`); the last
  chunk adds `stop_reason`. `system_fingerprint` sits on the last chunk, or on
  the usage chunk (`choices:[]`) when `include_usage` is on. A mid-stream
  error is `data: {"error":{...}}` then `[DONE]`, still HTTP 200. Keep-alive
  `: keep-alive` comments only with `--sse-keep-alive-interval` above 0.
- **For the gateway:** `model` must equal a served name or a LoRA name, else
  404 `NotFoundError` ("Valid aliases: ..."). An empty `model` uses the base
  model. The reply `model` is always the first served name. Treat `root` as
  private (it can be a path). `/invocations` runs inference without a key.
- **Not found:** whether a `server: uvicorn` header is sent; `owned_by` and
  SSE details of the Rust frontend.

Samples in `vllm/`: `models.json` (code), `version.json` (code), `401.json`
(code), `404-model.json` (code), `chat.sse` (code), `chat-include-usage.sse`
(code), `chat-stream-error.sse` (code).

Sources:

- [Port and API key flags](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/common/cli_args.py#L303-L359)
- [Socket bind](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/launchers/launcher.py#L348-L399)
- [ModelCard and ModelPermission](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/serve/engine/protocol.py#L90-L118)
- [Model cards and LoRA cards](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/openai/models/serving.py#L64-L165)
- [Auth middleware](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/serve/middleware/authenticate.py#L12-L64)
- [Chat SSE framing](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/openai/chat_completion/serving.py#L509-L520)
- [Model name check](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/vllm/entrypoints/serve/engine/serving.py#L49-L94)
- [Docs: security, open endpoints](https://github.com/vllm-project/vllm/blob/4cc0dd4cb95e7cbe783e2532778520cfda95b914/docs/usage/security.md#L193-L271)

## SGLang

Read only: SGLang v1.0.0 (commit `168f85b3a1d8`), read on 2026-12-17.
Links below are at that commit. This covers the Python server, not the
optional Rust server (`SGLANG_RUST_SERVER=1`).

- **Port:** 30000, changed with `--port` (`SGLANG_PORT` is an internal port
  base). Docker examples publish 30000; the SageMaker image uses 8080 (docs).
- **Listens on:** loopback only by default (`--host 127.0.0.1`). Docker
  examples pass `--host 0.0.0.0` (docs).
- **Models:** `GET /v1/models` lists the one loaded model: `id` = `root` =
  `--served-model-name` (default: the `--model-path` value, HF repo id or
  local path). With `--enable-lora`, one card per loaded adapter follows
  (`root` = adapter path, `parent` = base name). Nulls are kept.
  `GET /v1/models/{model}` returns one card or 404 `model_not_found`.
  Ollama-style `GET /api/tags` lists the same model.
- **Type and context:** `max_model_len` in `/v1/models` is the context
  length. `GET /model_info` gives `is_generation`, HF `model_type` and
  `architectures`.
- **Loading:** no GET loads a model. Never send `GET /health` (runs a
  1-token generation by default) or `/health_generate`; use `/ready` or
  `/ping`. Only GET the info paths above: `/flush_cache`, `/freeze_gc`,
  `/open_session`, `*_memory_occupation`, `/start_profile` and others accept
  GET and change state.
- **Fingerprint:** `GET /` returns the JSON string `"SGLang is running"`.
  `owned_by: "sglang"`. `GET /model_info` (alias `/get_model_info`) has
  `model_path` and `is_generation`. `GET /server_info` has
  `"frontend":"python"` and `version`, and is heavier (calls the scheduler).
  `/api/tags` has `details.format: "sglang"`. No `/version` route, no SGLang
  header. Process `sglang serve` or `python -m sglang.launch_server`. Image
  `lmsysorg/sglang` (docs).
- **With a key:** `--api-key` (one key); admin routes use `--admin-api-key`
  or `SGLANG_ADMIN_API_KEY`. Every route is guarded, including `/`,
  `/model_info` and `/api/tags`. A missing or wrong Bearer key gets 401
  `{"error":"Unauthorized"}`. Open: paths starting with `/health`, `/ready`,
  `/metrics`, and all OPTIONS. Admin-only routes with no admin key set get
  403 with a fixed message.
- **Streaming:** standard SSE, compact JSON, ends with `data: [DONE]`, no
  keep-alives. `id` is a 32-char hex with no `chatcmpl-` prefix. Every delta
  starts with `"reasoning_content":null`. The first chunk is role-only. The
  last chunk has an empty delta, `finish_reason` and `matched_stop` (EOS
  token id or stop string). The usage chunk (`choices:[]`) adds
  `reasoning_tokens` and keeps nulls. A mid-stream error is
  `data: {"error": {...}}` with spaced JSON, then `[DONE]`.
- **For the gateway:** `model` is not checked; any string works and is echoed
  back. A colon means LoRA: `base:adapter` uses `adapter`, so an Ollama-style
  name like `qwen2.5:7b` is read as an adapter request. Chat needs
  `Content-Type: application/json`, else 400. Errors before the stream are
  HTTP 400 `{"object":"error",...}`.
- **Not found:** what a colon name does when LoRA is off; the exact
  `launch_command` format; `kv_events` and `internal_states` shapes.

Samples in `sglang/`: `models.json` (code), `model-info.json` (code),
`api-tags.json` (code), `root.json` (code), `401.json` (code),
`403-admin.json` (code), `model-retrieve-404.json` (code), `chat.sse` (code),
`chat-include-usage.sse` (code), `chat-stream-error.sse` (code).

Sources:

- [Host and port defaults](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/arg_groups/fields/serving.py#L65-L66)
- [/v1/models route](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/entrypoints/http_server.py#L1998-L2052)
- [/model_info and /server_info](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/entrypoints/http_server.py#L846-L928)
- [Health routes](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/entrypoints/http_server.py#L758-L843)
- [Auth decisions and 401 body](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/utils/auth.py#L141-L244)
- [SSE chunk encoding](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/entrypoints/openai/sse_utils.py#L9-L115)
- [Model name and LoRA split](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/python/sglang/srt/entrypoints/openai/serving_base.py#L39-L76)
- [Docs: server arguments](https://github.com/sgl-project/sglang/blob/168f85b3a1d85935da845cef2dd7fdd777329db1/docs/docs/advanced_features/server_arguments.mdx#L238-L247)

## llama-server (llama.cpp)

Tried: llama.cpp build b13435 (commit `0c93da0d76cb`), the official Linux
x86-64 release archive checked against the digest GitHub publishes for it, run
on 2026-12-17 on CPU with the smollm2 135M GGUF (F16) from the Ollama run.
Started as `llama-server -m <file> --host 127.0.0.1 --port 8080 -c 2048
--alias smollm2-135m`, then again with `--api-key test-key`, then without
`--alias`. Facts marked (code) or (docs) were read at release v1.2.0 (commit
`d05926e610ea`), 67 commits before b13435, and not seen in the run.

- **Port:** **9931**, not 8080: `int32_t port = 9931` in `common/common.h` at
  both v1.2.0 and b13435, and the README says "default: 9931 (env:
  LLAMA_ARG_PORT)". It moved from 8080 in October 2026 (code). Older builds,
  the official Docker image (`LLAMA_ARG_PORT=8080`) and the docs' Docker
  examples still use 8080. Changed with `--port` or `LLAMA_ARG_PORT`.
- **Listens on:** 127.0.0.1 by default; `--host` or `LLAMA_ARG_HOST` change it.
  The Docker image sets `LLAMA_ARG_HOST=0.0.0.0` (code).
- **Models:** `GET /v1/models` and `GET /models` gave the same body: an
  Ollama-like `models` array and an OpenAI `data` array with the one loaded
  model, `owned_by: "llamacpp"`, `aliases`, and `meta` (`n_ctx_train`,
  `n_params`, `size`, ...). The model is always loaded once the server answers.
  The id is the `--alias`; without one it was the full model file path, so
  Bield must show only the file name and never send the path. In router mode
  (started with no model, or with `--models-dir`), `data` lists every known
  model with `status.value` `unloaded`, `loading`, `loaded`, `sleeping` and
  more, and there is no `models` array (code).
- **Type and context:** `data[].meta.n_ctx` (2048, the `-c` value) and
  `n_ctx_train` (8192). `/props` has `default_generation_settings.n_ctx` and
  `modalities`. Router mode has `context_length` from the GGUF (code).
- **Loading:** `GET /v1/models`, `/models`, `/health` and `/props` don't load
  or reload anything (code). While the model loads, every route, `/health`
  included, answers 503 `Loading model` (code). In router mode
  `GET /props?model=X` and the other `?model=` GETs load model X, and with
  `--sleep-idle-seconds` `GET /slots` wakes a sleeping model (code): never
  send those.
- **Fingerprint:** every reply had `Server: llama.cpp` and an empty
  `Access-Control-Allow-Origin:`. `GET /props` gave `build_info`
  `"b13435-0c93da0d7"`, `model_path` and `chat_template`; `role: "router"` only
  in router mode (code). `GET /health` gave `{"status":"ok"}`. `GET /version`
  and `GET /api/tags` gave 404 `File Not Found`, `GET /metrics` 501 without
  `--metrics`, and `GET /` 415 without an `Accept` header. Process
  `llama-server`; the new `llama serve` and `llama service` commands run the
  same server (docs). Docker images `ghcr.io/ggml-org/llama.cpp:server` and
  `:server-cuda`, `:server-vulkan` and others (docs). llamafile, Jan and the
  children of Ollama and Lemonade answer the same way; see those sections.
- **With a key:** with `--api-key test-key` (or `LLAMA_API_KEY`),
  `GET /health` stayed 200, and `/v1/models`, `/models`, `/props`, `/slots`
  and chat all gave 401 `{"error":{"message":"Invalid API Key","type":
"authentication_error","code":401}}`, both with no key and with a wrong one.
  The right key in `Authorization: Bearer` gave 200; `X-Api-Key` works too
  (code). The `Server` header is still there, so a keyed server can be named.
- **Streaming:** standard SSE with `X-Accel-Buffering: no`. The first chunk
  has only `role` with `content: null`; `system_fingerprint` is the
  `build_info`; the last chunk has `finish_reason` and llama.cpp's `timings`;
  then `data: [DONE]`. During long prompts it sends `:` keep-alive comment
  lines every 30 seconds (code).
- **For the gateway:** a single-model server ignores `model` in the request;
  in router mode `model` picks the model, an unknown one gets 400 and an
  unloaded one is loaded first (code). CORS echoes any `Origin` with
  credentials (seen in the preflight).
- **Not found:** router mode, sleep mode and the 503 were not run, only read.

Samples in `llama-server/`: from the run, `v1-models.json`,
`v1-models-no-alias.json` (the path shortened to `/models/...`),
`props.json` (`model_path` shortened the same way), `health.json`,
`slots.json`, `metrics-off.json`, `not-found.json`, `401.json`, `chat.sse` and
`headers.txt` (the reply headers, without dates; the `Content-Length` values
are from the original replies, so the one for `/props`, 2346, is longer than
the shortened `props.json`, 2257 bytes); from the code, `loading-503.json`,
`router-v1-models.json` and `router-props.json` (values made up).

Sources:

- [Default port 9931 at b13435](https://github.com/ggml-org/llama.cpp/blob/b13435/common/common.h#L673)
- [Default port 9931 at v1.2.0](https://github.com/ggml-org/llama.cpp/blob/v1.2.0/common/common.h#L658)
- [Docker image host and port](https://github.com/ggml-org/llama.cpp/blob/v1.2.0/.devops/cpu.Dockerfile#L120-L133)
- [/v1/models body](https://github.com/ggml-org/llama.cpp/blob/v1.2.0/tools/server/server-context.cpp#L5629-L5687)
- [API key check and open paths](https://github.com/ggml-org/llama.cpp/blob/v1.2.0/tools/server/server-http.cpp#L338-L392)
- [Router /v1/models](https://github.com/ggml-org/llama.cpp/blob/v1.2.0/tools/server/server-models.cpp#L2485-L2612)
- [Router GETs that load a model](https://github.com/ggml-org/llama.cpp/blob/v1.2.0/tools/server/server-models.cpp#L2320-L2326)
- [Release b13435](https://github.com/ggml-org/llama.cpp/releases/tag/b13435)

## llamafile

Read only: llamafile 0.10.7 (commit `3c6f7c53133f`), read on 2026-12-17.
Links below are at that tag. The HTTP server is the bundled llama.cpp
submodule at commit `8642541b255b` (llama.cpp tag v0.8.0) plus llamafile
patches, so llama-server behaviour applies except where noted here.

- **Port:** 8080, changed with `--port`. A llamafile patch keeps 8080, while
  upstream llama-server moved to 9931. `--api-prefix` moves every route.
  No official Docker image found.
- **Listens on:** 127.0.0.1 by default, changed with `--host`. A plain run of a
  `.llamafile` is "combined" mode (terminal chat plus server), so it opens the
  port too. `--server` is server only; `--chat` and `--cli` open no port.
- **Models:** `GET /v1/models` and `GET /models` give the same body: an
  Ollama-style `models` array plus `object: "list"` and `data`, always one
  entry, the loaded model. The `id` is the first `--alias`, else the `-m` path
  as typed. A bundled model is loaded from `.args` as `-m /zip/<file>.gguf`,
  so its `id` starts with `/zip/` (inferred from docs and code, not seen
  live). `aliases` is `[id]` when no alias is set. `GET /props` also works.
- **Type and context:** `data[0].meta.n_ctx` (context in use) and
  `meta.n_ctx_train` (trained context). Type comes from
  `architecture.output_modalities` and `models[0].capabilities`.
- **Loading:** list, health and props GETs never load a model. While the model
  loads, every route, `/health` included, gets 503 `Loading model`. Router
  mode code is in the bundled llama.cpp, so `?model=` GETs can autoload there.
  Avoid `/slots` and `/lora-adapters`: they wake a sleeping model.
- **Fingerprint:** `Server: llama.cpp` and `owned_by: "llamacpp"`, the same as
  llama-server. No llamafile-only header or endpoint. Hints: port 8080 with a
  loopback bind and no Docker; `id` or `props.model_path` starting `/zip/`;
  `system_fingerprint` or `build_info` like `b<unix time>-<short sha>`, with a
  10-digit build number from `date +%s` (heuristic). Process names
  `llamafile` or `<name>.llamafile`; llamafile-only flags such as `--server`,
  `--chat`, `--cli`, `--gpu`, `--nologo`, `--unsecure`.
- **With a key:** `--api-key` or `--api-key-file`; send `Authorization: Bearer`
  or `X-Api-Key` (docs). A missing or wrong key gets 401
  `{"error":{"message":"Invalid API Key","type":"authentication_error","code":401}}`.
  `/health`, `/v1/health` and UI assets stay open; `/v1/models` and `/props`
  do not. No Host-header (DNS rebinding) check and no CSRF 403 at this
  llama.cpp commit.
- **Streaming:** standard SSE with `data: [DONE]`. First chunk is role only
  (`content: null`), the finish chunk has `delta: {}` and `timings`, and a
  `:` keep-alive comment comes every 30 s. A mid-stream error ends the stream
  without `[DONE]`.
- **For the gateway:** the request `model` is ignored in single-model mode;
  responses carry the server's own name. Docs say clients often send a
  placeholder such as `local-model` (docs). Supported fields follow the
  bundled llama.cpp version (docs).
- **Not found:** an official Docker image; a llamafile-only header, endpoint or
  `owned_by`; docs on router mode; a docs example of `/v1/models` or of a
  streamed chunk.

Samples in `llamafile/`: `models.json` (code), `chat.sse` (code),
`401.json` (code), `503.json` (code), `health.json` (code).

Sources:

- [Port patch, common_common.h.patch](https://github.com/mozilla-ai/llamafile/blob/0.10.7/llama.cpp.patches/patches/common_common.h.patch)
- [Modes and help text, llamafile/main.cpp](https://github.com/mozilla-ai/llamafile/blob/0.10.7/llamafile/main.cpp#L198-L221)
- [API docs, auth and model field](https://github.com/mozilla-ai/llamafile/blob/0.10.7/docs/api.md#L19-L72)
- [/zip/ model paths, creating_llamafiles.md](https://github.com/mozilla-ai/llamafile/blob/0.10.7/docs/creating_llamafiles.md#L50-L82)
- [Build number from date, BUILD.mk](https://github.com/mozilla-ai/llamafile/blob/0.10.7/llama.cpp.patches/llamafile-files/BUILD.mk#L326-L334)
- [Models handler, llama.cpp server-context.cpp](https://github.com/ggml-org/llama.cpp/blob/8642541b255bfb5dc39cd351a178be09013a55d6/tools/server/server-context.cpp#L5596-L5655)
- [Auth and 503 checks, llama.cpp server-http.cpp](https://github.com/ggml-org/llama.cpp/blob/8642541b255bfb5dc39cd351a178be09013a55d6/tools/server/server-http.cpp#L250-L362)

## llama-swap

Read only: llama-swap v284 (commit `d2439962c0be`), read on 2026-12-17.
Links below are at that tag. llama-swap is a proxy: it starts and stops child
servers (usually llama-server) and routes requests to them by `model`.

- **Port:** 8080, or 8443 with TLS, changed with `-listen HOST:PORT` or
  `-listen unix:///path`. Docker images read `LLAMA_SWAP_LISTEN`, default
  `0.0.0.0:8080`; README examples map `-p 9292:8080` (docs). Child servers
  get ports from `startPort`, default 5800 and up, and answer as llama-server.
- **Listens on:** all addresses by default (`:8080`). The startup log warns
  and suggests `-listen localhost:8080` for loopback only.
- **Models:** `GET /v1/models` and `GET /models` list every configured model
  (available, not only loaded), sorted by `id`. Each entry has `id`,
  `object`, `created` (request time) and `owned_by: "llama-swap"`, then
  optional `name`, `description`, `meta.llamaswap` and `status.value`
  (`loaded` for any state but stopped, so `starting` counts; else
  `unloaded`). `GET /running` (operator grant) lists running children. The
  `id` is the config key (free text). Models with `unlisted: true` are hidden;
  aliases show only with `includeAliasesInList`.
- **Type and context:** `context_length`, `context_window` and `meta.n_ctx`
  appear only when known from config `capabilities` or an earlier discovery.
  No direct chat/embedding field; `architecture`, `capabilities` and
  `supported_parameters` are hints. `meta.llamaswap.upstream` names the child
  type (`llama-server`, `vllm`, and others).
- **Loading:** `/v1/models`, `/models`, `/running`, `/health` and
  `/api/version` never start a model. `GET /upstream/<model>/...` and GETs
  with `?model=` on `/v1/audio/voices`, `/sdapi/v1/loras`, `/v1/realtime` can
  start one. Never send `GET /unload`: it stops every model.
- **Fingerprint:** `owned_by: "llama-swap"` and `meta.llamaswap` in the list.
  `GET /health` (always open) gives 200 with body `OK`. `GET /` gives 302 to
  `ui/`. Every error body has `"src":"llama-swap"`. A 401 has
  `WWW-Authenticate: Basic realm="llama-swap"`. `GET /api/version` gives
  `{build_date, commit, version}` (operator grant). Process `llama-swap`;
  images `ghcr.io/mostlygeek/llama-swap:unified-cuda`, `:unified-vulkan`,
  `:cpu` and others (docs). No `Server` header is set.
- **With a key:** off by default; config `apiKeys: [...]` turns it on. Send
  `Authorization: Bearer`, `x-api-key` or a Basic password. A missing or
  wrong key gets the same 401: `"src":"llama-swap"`, `type`
  `authentication_error`, `code` `unauthorized`, message
  `unauthorized: invalid or missing API key`. A valid key without the needed
  grant gets 403 `forbidden: <grant> not granted`. `/health`,
  `/wol-health`, `/`, `/ui/`, `/favicon.ico` and `/upstream` stay open.
- **Streaming:** the child's stream is passed through unchanged (see
  llama-server). llama-swap only strips the child's CORS headers and adds
  `X-Accel-Buffering: no`. With `sendLoadingState: true` (default false) and a
  cold model, it first sends its own chunks with `delta.reasoning_content`
  progress text and no `id` or `model`. A load error after that gives an
  error chunk with `"src":"llama-swap"` and then `data: [DONE]`.
- **For the gateway:** routing is by the body `model` (or `?model=` on GET and
  forms), and aliases map to real models, so keep `model` unchanged. No model
  found gives 404 `no model id could be identified`. `Authorization` and
  `X-Api-Key` go on to the child. Probing 8080 may also find the children on
  5800 and up.
- **Not found:** a `Server` header; the peer (remote) model id format; the
  exact keys of `architecture` and `capabilities`.

Samples in `llama-swap/`: `models.json` (code),
`models-discovered-docs-example.json` (docs), `running.json` (code), `version.json` (code), `401.json` (code),
`headers.txt` (code), `chat-loading.sse` (code), `stream-error.sse` (code).

Sources:

- [Listen flag and default, llama-swap.go](https://github.com/mostlygeek/llama-swap/blob/v284/llama-swap.go#L159-L197)
- [Model list, /running and /health, api.go](https://github.com/mostlygeek/llama-swap/blob/v284/internal/server/api.go#L215-L330)
- [Routes and open paths, server.go](https://github.com/mostlygeek/llama-swap/blob/v284/internal/server/server.go#L516-L548)
- [401 and WWW-Authenticate, auth.go](https://github.com/mostlygeek/llama-swap/blob/v284/internal/server/auth.go#L28-L78)
- [Error envelope, httperror.go](https://github.com/mostlygeek/llama-swap/blob/v284/internal/swaputil/httperror.go#L21-L97)
- [Loading-state stream, loading.go](https://github.com/mostlygeek/llama-swap/blob/v284/internal/router/loading.go#L60-L282)
- [API keys guide](https://github.com/mostlygeek/llama-swap/blob/v284/docs/kb/guides/api-integration/api-keys-and-auth.md#L12-L54)

## LocalAI

Read only: LocalAI v5.2.0 (commit `238b1cbdb5d3`), read on 2026-12-17.
Links below are at that tag.

- **Port:** 8080, changed with `--address`, env `LOCALAI_ADDRESS` or
  `ADDRESS` (a full bind address such as `127.0.0.1:9000`). Docker examples
  use `-p 8080:8080` and container name `local-ai` (docs).
- **Listens on:** all addresses by default (`:8080`). It refuses to start on a
  public address without auth. Loopback, RFC 1918 and CGNAT (Tailscale)
  addresses are fine; a wildcard bind is fine only when no interface is
  public. `LOCALAI_ALLOW_INSECURE_PUBLIC_BIND` overrides this.
- **Models:** `GET /v1/models` and `GET /models` list installed models (config
  names plus loose files in the models folder), not loaded ones. Each entry
  has only `id` and `object`. `?filter=<regex>` filters. `GET /system`
  (admin) gives `loaded_models[]` with `id` and `backend`. `GET
/models/available` (admin) lists the gallery; it reads gallery indexes and
  can be slow. The `id` is a config `name` (free text) or a file name such as
  `qwen2.5-7b-instruct-q4_k_m.gguf`.
- **Type and context:** not given in `/v1/models`. `GET
/v1/models/capabilities` exists, but its shape was not read.
- **Loading:** `/v1/models`, `/system`, `/version`, `/readyz`, `/healthz` and
  `/.well-known/localai.json` do not load a model. Loading is a POST
  (`POST /backend/load`, or any inference POST). The Ollama-style GETs were
  not checked, so do not send them.
- **Fingerprint:** `GET /.well-known/localai.json` is open even with keys and
  gives `{version, endpoints, endpoint_groups, capabilities}`. List entries
  have no `owned_by`. Chat chunk `id` is a bare UUID (no `chatcmpl-`) and
  every chunk has `"service_tier":"default"`. Every response has a long
  `Content-Security-Policy`, `X-Frame-Options: SAMEORIGIN` and
  `Referrer-Policy: strict-origin-when-cross-origin`. `GET /version` gives
  `{"version":"<version> (<commit>)"}` (needs the key when auth is on).
  Process `local-ai run` (docs); images `localai/localai:latest`,
  `:latest-gpu-nvidia-cuda-12` and others (docs).
- **With a key:** `--api-keys`, env `LOCALAI_API_KEY` or `API_KEY`, or user
  auth with `LOCALAI_AUTH`. Send `Authorization: Bearer`, `x-api-key`,
  `xi-api-key` or a `token` cookie. A missing or wrong key gets 401 with
  `WWW-Authenticate: Bearer` and
  `{"error":{"code":401,"message":"An authentication key is required","type":"invalid_request_error"}}`.
  With `LOCALAI_OPAQUE_ERRORS` the 401 has no body. Open: the well-known file,
  `/healthz`, `/readyz`, `/swagger`, `/api/auth/status` and UI pages. Not
  open: `/v1/models`, `/version`, `/system`.
- **Streaming:** standard SSE `data: ...` ending with `data: [DONE]`. A
  separate role chunk comes first (`content: null`). Reasoning is in
  `delta.reasoning`. The finish chunk has `delta: {"content": null}`. A usage
  chunk with `choices: []` comes only with `stream_options.include_usage`.
  An error after the first chunk gives a `data: {"error":...}` chunk and then
  `[DONE]`; an error before it is a normal HTTP error. No keep-alive comments
  found. Stream responses add `X-Correlation-ID`.
- **For the gateway:** always send `model`. If it is empty, LocalAI tries the
  URL, `?model=`, a form field, then the Bearer token if it equals a model
  name, then the first installed chat model. A `:latest` suffix is stripped.
  An unknown model gets 404 `model "x" not found`. Aliases resolve on the
  server, and responses echo the requested name.
- **Not found:** a `Server` header; SSE keep-alive comments; the shape of
  `/v1/models/capabilities` and the Ollama routes; the image ENTRYPOINT.

Samples in `localai/`: `models.json` (code), `system.json` (code),
`models-available.json` (code), `version.json` (code), `401.json` (docs),
`well-known-docs-example.json` (docs), `headers.txt` (code), `chat.sse`
(code), `stream-error.sse` (code).

Sources:

- [Address, keys and hardening flags, run.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/cli/run.go#L131-L154)
- [Public bind check, run_safety.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/cli/run_safety.go#L16-L44)
- [Model list, list.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/http/endpoints/openai/list.go#L18-L67)
- [/version, /system, well-known routes, localai.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/http/routes/localai.go#L430-L472)
- [Auth error, middleware.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/http/auth/middleware.go#L664-L736)
- [Public routes, public_routes.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/http/auth/public_routes.go#L18-L80)
- [Stream code, chat.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/http/endpoints/openai/chat.go#L670-L1034)
- [Model lookup, request.go](https://github.com/mudler/LocalAI/blob/v5.2.0/core/http/middleware/request.go#L70-L297)

## text-generation-webui

Read only: text-generation-webui v4.9 (commit `f9df9be98267`), read on
2026-12-17. Links below are at that commit. The repo is now
`oobabooga/textgen`; GitHub redirects the old name.

- **Port:** 5000, changed with `--api-port` or env `OPENEDAI_PORT`. The API
  runs only with `--api` or `--public-api` (portable builds pass `--api`).
  If 5000 is taken it silently moves to a random free port and logs a
  warning. The Gradio UI is a separate server (Docker maps 7860).
- **Listens on:** `127.0.0.1` by default. `--listen` binds `0.0.0.0`;
  `--listen --listen-host X` binds X. `--api-enable-ipv6` adds `::1` (or
  `::`). Without `--listen` or `--public-api`, any Host header other than
  `localhost` or `127.0.0.1` gets 400 `{"detail":"Invalid host header"}`.
- **Models:** `GET /v1/models` lists only the loaded model (empty `data`
  when none). `GET /v1/models/{any}` returns a card for any name, no lookup.
  `GET /v1/internal/model/info` gives `model_name` (string `"None"` when
  nothing is loaded), `lora_names`, `loader`. `GET /v1/internal/model/list`
  (admin key) lists everything on disk. The id is a GGUF file name (may
  include a subfolder) or a model folder name.
- **Type and context:** not given.
- **Loading:** no GET loads. Loading is `POST /v1/internal/model/load`
  (admin key). With `--idle-timeout` the model is unloaded but still listed,
  and the next generation request reloads it.
- **Fingerprint:** `owned_by: "user"` and `created: 0` on every card.
  `GET /v1/internal/health` gives `{"status":"ok"}`. Unique paths under
  `/v1/internal/` and `/v1/billing/usage` (`{"total_usage":0}`).
  `/openapi.json` has the generic title `"FastAPI"` but lists the
  `/v1/internal/...` paths. No `/health` or `/.well-known/serviceinfo`
  (404 `{"detail":"Not Found"}`), which tells it from TabbyAPI on 5000.
  Process `python server.py ...` (via `one_click.py` and `start_linux.sh`);
  portable builds run `portable_env/bin/python3 server.py --portable --api`.
  No published Docker image. Headers are uvicorn defaults.
- **With a key:** `--api-key K` (off by default); `--admin-key` for
  load/unload/list, defaulting to the API key. Needs exactly
  `Authorization: Bearer K` (`x-api-key` on `/v1/messages`). Missing or
  wrong key: 401 `{"detail":"Unauthorized"}`. Every API route is guarded,
  including `/v1/internal/health`. Open: `/docs`, `/redoc`, `/openapi.json`.
- **Streaming:** standard SSE with LF framing (`data: {...}\n\n`), ends with
  `data: [DONE]`. JSON has `", "` and `": "` spacing. The first chunk is
  role-only (`{"role":"assistant","refusal":null,"content":""}`); the last
  has `delta: {}` and `finish_reason`. Reasoning goes in
  `delta.reasoning_content`. `: ping - <UTC time>` comments every 15 s,
  framed with CRLF. Usage only with `include_usage`: `"usage": null` on each
  chunk, then a `choices: []` usage chunk. An error after the stream starts
  just ends it, with no error event and no `[DONE]`.
- **For the gateway:** one model at a time. The request `model` is ignored
  and replies carry the loaded name, so route by `/v1/internal/model/info`.
  Send plain OpenAI fields only (chat mode can add a character persona).
  The port can drift off 5000, so a probe may miss it.

Samples in `text-generation-webui/`: `models.json` (code), `model-info.json`
(code), `model-list.json` (code), `health.json` (code), `401.json` (code),
`400-host.json` (code), `chat.sse` (code).

Sources:

- [API port, key and listen flags](https://github.com/oobabooga/textgen/blob/f9df9be98267a79b57617d287d6d0638823116d4/modules/shared.py#L159-L169)
- [Port fallback and bind](https://github.com/oobabooga/textgen/blob/f9df9be98267a79b57617d287d6d0638823116d4/modules/api/script.py#L542-L576)
- [Key checks and Host header check](https://github.com/oobabooga/textgen/blob/f9df9be98267a79b57617d287d6d0638823116d4/modules/api/script.py#L68-L160)
- [Model list and info](https://github.com/oobabooga/textgen/blob/f9df9be98267a79b57617d287d6d0638823116d4/modules/api/models.py#L9-L40)
- [SSE response](https://github.com/oobabooga/textgen/blob/f9df9be98267a79b57617d287d6d0638823116d4/modules/api/script.py#L216-L239)
- [Chat chunks](https://github.com/oobabooga/textgen/blob/f9df9be98267a79b57617d287d6d0638823116d4/modules/api/completions.py#L593-L751)
- [sse-starlette 1.6.5 ping](https://github.com/sysid/sse-starlette/blob/v1.6.5/sse_starlette/sse.py#L274-L290)

## Text Generation Inference (TGI)

Read only: TGI v3.3.7 (commit `dfb3fbe78e0d`), read on 2026-12-17.
Links below are at that commit. The repo is archived (maintenance mode), and
a build of this tag reports version `3.3.6-dev0`, so don't match on version.

- **Port:** 3000, changed with `--port` or env `PORT`. The image sets
  `PORT=80` and the docs publish `-p 8080:80` (docs), so 8080 is the usual
  host port. Prometheus also listens on 9000 (`--prometheus-port`).
- **Listens on:** all addresses by default (`--hostname 0.0.0.0`, env
  `HOSTNAME`). A value that is not an IP falls back to 0.0.0.0. Shells and
  Docker often set `HOSTNAME` to a machine name, so it usually binds all.
- **Models:** `GET /v1/models` always lists the one loaded model: `id` is the
  `--model-id` (HF repo id, or the local path string), `created: 0`,
  `owned_by` = the id again. No LoRA list, no `parent`. There is no
  `--served-model-name`. `GET /info` gives `model_id` and more.
- **Type and context:** `/info` `max_total_tokens` (and `max_input_tokens`)
  give the context length. `/info` `model_pipeline_tag` gives the Hub type,
  e.g. `text-generation` (null for a local dir or when the Hub is offline).
- **Loading:** no GET loads a model; there is no load API. `GET /`,
  `/health` and `/ping` call the backend, and after a failure run a 1-token
  generation on the GPU. Probe `/info` or `/v1/models` instead.
- **Fingerprint:** `GET /info` with `"router":"text-generation-router"` is
  the strongest sign. `/v1/models` has `created: 0` and `owned_by` equal to
  `id`. `/api-doc/openapi.json` has title `Text Generation Inference`.
  `/metrics` names start with `tgi_`. POST responses carry
  `x-compute-type`, `x-compute-time` and similar headers (not GETs). Chunk
  `id` is `""`; `system_fingerprint` is `<version>-<docker_label|native>`.
  Processes `text-generation-launcher`, `text-generation-router`,
  `text-generation-server`. Image
  `ghcr.io/huggingface/text-generation-inference` (docs). No `/version`.
- **With a key:** `--api-key` or env `API_KEY`. The router command line shows
  `--api-key <KEY>` in the process list. Only POST routes are guarded: `/`,
  `/generate`, `/generate_stream`, `/v1/chat/completions`, `/v1/completions`,
  `/vertex`, `/invocations`, `/tokenize`. A missing or wrong key gets 401
  with an empty body (no JSON, no content type); the compare ignores case.
  `/v1/models`, `/info`, `/health`, `/metrics`, `/docs` and other GETs stay
  open, so a GET probe never sees 401.
- **Streaming:** standard SSE, compact JSON, ends with `data: [DONE]`.
  `"object"` comes first in each chunk. No role-only first chunk: every
  delta is `{"role":"assistant","content":"<token>"}`. `usage` is always
  present (null until the usage chunk). `finish_reason` can be
  `stop_sequence` instead of `stop`. Keep-alive `:` comment after 15 s idle.
  Mid-stream error is `data: {"error":{"message":...,"http_status_code":422}}`
  (always 422), then `[DONE]`. Errors before the stream are
  `{"error":"...","error_type":"..."}` with 422, 424, 429 or 500.
- **For the gateway:** `model` is said to be unused, but it is used: `"tgi"`
  or no model gives the served id; any other string is echoed back and sent
  as a LoRA `adapter_id`. An unknown adapter falls back to the base model in
  flash models, so any name works. One model per server.
- **Not found:** fallback for unknown adapters in non-flash models; a
  `Server` header on GETs; docs examples of `/info` or `/v1/models` bodies.

Samples in `tgi/`: `models.json` (code), `info.json` (code), `422.json`
(code), `health-503.json` (code), `chat.sse` (code), `chat-stream-error.sse`
(code). There is no `401.json`: the 401 body is empty.

Sources:

- [Launcher port, hostname, API key](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/launcher/src/main.rs#L768-L849)
- [Info struct](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/router/src/lib.rs#L260-L298)
- [/v1/models handler](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/router/src/server.rs#L165-L187)
- [Routes and auth layer](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/router/src/server.rs#L2203-L2244)
- [Chat stream](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/router/src/server.rs#L1196-L1248)
- [Mid-stream error event](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/router/src/infer/mod.rs#L445-L466)
- [Image sets PORT=80](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/Dockerfile#L147-L149)
- [Docs: quick tour](https://github.com/huggingface/text-generation-inference/blob/dfb3fbe78e0d1d69251bd33065591c61bafdfaa8/docs/source/quicktour.md#L10-L15)

## Jan

Read only: Jan v0.8.8 (commit `a7752d5be16f`), read on 2026-12-17.
Links below are at that commit. Bundled llama.cpp is b11669 (commit
`620d2225cc43`); llama.cpp links are at tag `b11669`.

- **Port:** 1337, changed in Settings > Local API Server. No env var or CLI
  flag. The server is off until the user clicks Start Server
  (`enableOnStartup: false`). The engine worker uses a random loopback port.
- **Listens on:** 127.0.0.1 by default. The UI only offers `127.0.0.1` or
  `0.0.0.0`. A non-loopback bind with no key only logs a warning.
- **Models:** `GET /v1/models` (also bare `/models`, since the prefix is
  stripped) lists every registered model, loaded or not, as
  `{"object":"list","data":[{id, object, created, owned_by}]}`. Order is
  llama.cpp, then MLX sessions (macOS), then remote provider models. Ids are
  the Jan model folder names, e.g. `qwen2.5-7b-instruct`.
- **Type and context:** not given. No `/api/tags`, `/api/ps` or `/api/v0`.
- **Loading:** no GET loads a model. `POST /v1/chat/completions`,
  `/completions`, `/embeddings` and `/messages` load an unloaded model.
- **Fingerprint:** `created: 1` and `owned_by` `"llama.cpp"` (with a dot),
  `"mlx"` or `"remote"`. `GET /openapi.json` is open and has `info.title`
  `"Jan API Server Endpoints"`. `GET /` is a Swagger UI page titled `API Docs`.
  Unknown paths give 404 plain text `Not Found`. Processes are `Jan-Desktop`
  and `jan-llama-worker --preset ... --port 0` (not `llama-server`). The worker
  port answers `{"error":{"message":"invalid api key","code":401}}` to any
  request without its random key. No official Docker image found.
- **With a key:** set in the app. Accepts `Authorization: Bearer <key>` or
  `X-Api-Key: <key>` (docs mention only Bearer). Missing or wrong key gets 401,
  plain text `Invalid or missing authorization token`, no Content-Type. Open
  with a key: `/`, `/openapi.json`, `/favicon.ico`, `/docs/swagger-ui*` files.
- **Streaming:** llama.cpp b11669 SSE passed through unchanged, `data: ...`
  then `data: [DONE]`. The first event is role only (`"content":null`). The
  last has `delta:{}`, `finish_reason` and a non-standard `timings` object.
  `model` in chunks is the absolute GGUF path, not the Jan id. A `:` ping comes
  after 30 s idle. A mid-stream error is `data: {"error":{...}}` with no
  `[DONE]`. A usage chunk (`choices:[]`) comes only with `include_usage`.
- **For the gateway:** `model` must equal a Jan model id, a remote model id or
  a `provider/...` prefix. The Host header must be localhost, a loopback or
  private IP, or a Trusted Host, else 403. A non-loopback `Origin` gets 403
  unless listed. Errors from the proxy are plain text. Upstream timeout is
  600 s by default. HTTP/1.1 only. Also serves Anthropic `POST /v1/messages`.
- **Not found:** a size limit on request bodies; whether the 600 s timeout
  cuts long streams (not tested).

Samples in `jan/`: `models.json` (code), `chat.sse` (code), `401.txt` (code),
`engine-models.json` (code, private worker list), `engine-worker-401.json`
(code, private worker port).

Sources:

- [Server defaults](https://github.com/janhq/jan/blob/v0.8.8/web-app/src/hooks/useLocalApiServer.ts#L54-L90)
- [Proxy: open paths and auth](https://github.com/janhq/jan/blob/v0.8.8/src-tauri/src/core/server/proxy.rs#L888-L956)
- [Proxy: /models handler](https://github.com/janhq/jan/blob/v0.8.8/src-tauri/src/core/server/proxy.rs#L1805-L1891)
- [Host header check](https://github.com/janhq/jan/blob/v0.8.8/src-tauri/utils/src/http.rs#L19-L55)
- [Worker command line](https://github.com/janhq/jan/blob/v0.8.8/src-tauri/plugins/tauri-plugin-llamacpp/src/engine/worker.rs#L238-L254)
- [llama.cpp chunk fields](https://github.com/ggml-org/llama.cpp/blob/b11669/tools/server/server-task.cpp#L1103-L1156)
- [Docs: Local API Server](https://github.com/janhq/jan/blob/v0.8.8/docs/src/pages/docs/desktop/api-server.mdx#L28-L106)

## KoboldCpp

Read only: KoboldCpp v1.126.2 (commit `bc74893ef2ea`), read on 2026-12-17.
Links below are at that tag. The HTTP server is Python code in
`koboldcpp.py`.

- **Port:** 5001, changed with `--port N` or a positional port
  (`koboldcpp model.gguf 5001`). No env var for port or host. In router mode
  (`--routermode`, needs `--admin`) a proxy holds the user's port and the real
  server moves to the first free port in 15001-15010. Docker image
  `koboldai/koboldcpp`, "intended for experts only" (docs).
- **Listens on:** all addresses by default (`--host ""`, IPv4 plus a v6-only
  IPv6 socket). `--host <ip>` limits it.
- **Models:** `GET /v1/models` and `GET /models` always list one entry, the
  loaded text model, with `owned_by: "koboldcpp"`, `root: "koboldcpp"` and
  `status.value: "loaded"`. The `id` is `koboldcpp/` plus the model file name
  without extension (for example `koboldcpp/qwen2.5-7b-instruct-q4_k_m`), or
  `koboldcpp/<X>` with `--hordemodelname X`. With no text model the id is
  `inactive`, still marked loaded. Router mode adds one entry per `.kcpps`
  config in `--admindir`, all marked loaded though only one runs.
  `GET /api/v1/model` gives `{"result": "koboldcpp/<name>"}`.
- **Type and context:** `GET /api/extra/version` has booleans `llm`,
  `txt2img`, `vision`, `tts`, `embeddings` and others.
  `GET /api/extra/true_max_context_length` gives `{"value": <ctx>}` (from
  `--contextsize`, default 16384). `GET /props` also has `n_ctx`.
- **Loading:** no GET loads or swaps a model. In router mode a POST to
  `/v1/chat/completions` or `/v1/completions` whose `model` names another
  admindir config makes the router reload.
- **Fingerprint:** `Server: KoboldCppServer 1` on every response (HTTP/1.0).
  `GET /api/extra/version` gives `"result": "KoboldCpp"` plus `version`, open
  without a key. `GET /ping` gives `{"status": "healthy"}`. There is no
  `/health`: unknown paths get 404 HTML "KoboldCpp HTTP Server is running, but
  this endpoint does not exist". It also answers llama-server style
  `GET /props` and 501 on `/slots`, and Ollama style `/api/tags`, `/api/ps` and
  `/api/version` (`{"version": "0.7.0"}`). So probe `/api/extra/version` or
  check the `Server` header before trusting `/props` or `/api/version`.
  Process `koboldcpp.py`, `koboldcpp.exe`, `koboldcpp-linux-x64` and variants.
- **With a key:** `--password KEY` or env `KCPP_PASSWORD`; send only
  `Authorization: Bearer <key>` (`--adminpassword` is accepted too).
  Generation POSTs with a missing or wrong key get 401
  `{"detail": {"error": "Unauthorized", "msg": "Authentication key is missing or invalid.", "type": "unauthorized"}}`.
  `GET /v1/models` stays open and still shows the real name. `/api/extra/version`
  (with `"protected": true`), `/props` and `/ping` stay open too.
  `GET /api/v1/model` gives `koboldcpp/protected-model` without the key.
- **Streaming:** SSE `data: <json>` with `json.dumps` spacing, ending with
  `data: [DONE]`. Chunk `id` is `chatcmpl-A<7 digits>`; no
  `system_fingerprint`. No role-only first chunk: every delta has
  `"role": "assistant"`. The finish chunk has `content: ""`. Reasoning is in
  `delta.reasoning_content`. A usage chunk (`choices: []`) comes before
  `[DONE]` only with `stream_options.include_usage`. Keep-alive `: keepalive`
  comments (padded to about 2 KB, every 50 s) only for tool-call requests. An
  error mid-stream gives a `data: {"error": ...}` chunk and then `[DONE]`.
  The stream sends `cache-control` twice (`no-cache` and `no-store`).
- **For the gateway:** the request `model` is ignored outside router mode;
  responses carry the loaded model name. One port also serves KoboldAI
  `/api/v1/generate`, Ollama `/api/chat` (NDJSON), Anthropic `/v1/messages`
  and image APIs. `--parallelrequests` (default 1) limits concurrency.
- **Not found:** the Swagger docs at `/api` were not read. `--autoswapmode`
  (router plus admin) changes the `/v1/models` id to the configured text
  model; its other effects were not studied.

Samples in `koboldcpp/`: `models.json` (code), `model.json` (code),
`model-protected.json` (code), `version.json` (code),
`true-max-context-length.json` (code), `props.json` (code),
`slots-501.json` (code), `ollama-version.json` (code), `ping.json` (code),
`401.json` (code), `headers.txt` (code), `chat.sse` (code),
`stream-error.sse` (code).

Sources:

- [Port and host flags, koboldcpp.py](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/koboldcpp.py#L15997-L16003)
- [Server header, koboldcpp.py](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/koboldcpp.py#L6466-L6468)
- [/api/extra/version fields, koboldcpp.py](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/koboldcpp.py#L1684-L1707)
- [/v1/models handler, koboldcpp.py](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/koboldcpp.py#L8038-L8048)
- [401 body, koboldcpp.py](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/koboldcpp.py#L7659-L7671)
- [Stream chunks, koboldcpp.py](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/koboldcpp.py#L7246-L7298)
- [README, port 5001](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/README.md#L128-L144)
- [README, Docker image](https://github.com/LostRuins/koboldcpp/blob/v1.126.2/README.md#L86-L87)

## Xinference

Read only: Xinference v5.0.0 (commit `a48bd176469e`), read on 2026-12-17.
Links below are at that commit.

- **Port:** 9997, changed with `--port`/`-p`. Workers have no REST port.
  The official compose file maps `${XINFERENCE_PORT:-9997}:9997`.
- **Listens on:** `127.0.0.1` for `xinference-local`; `0.0.0.0` for
  `xinference-supervisor`. `--host`/`-H` changes it. Compose and the docs
  examples use `-H 0.0.0.0` (docs).
- **Models:** `GET /v1/models` lists running (launched) models only. An
  entry appears as soon as its actor is created, and there is no state
  field, so listed does not mean ready. `GET /anthropic/v1/models` is a bare
  JSON array. The catalog of available models is
  `GET /v1/model_registrations/{model_type}`. The id is the model_uid:
  `model_name` by default, `<model_name>-<8 chars>` if taken, or any
  user-set uid. The Token Router (on by default) also adds virtual entries
  with `model_kind: "virtual"`.
- **Type and context:** `model_type` (`LLM`, `embedding`, `rerank`, `image`,
  `audio`, ...) and `model_ability`. LLMs give `context_length`; embedding
  and rerank give `max_tokens`.
- **Loading:** no GET loads. Loading is `POST /v1/models` or
  `POST /v1/models/instance`; `POST /v1/cache/models` downloads.
- **Fingerprint:** `owned_by: "xinference"`, `created: 0`, plus `address`,
  `accelerators`, `model_engine`, `replica` on each entry. Open even with
  auth: `GET /v1/cluster/auth` gives `{"auth":true}` or `{"auth":false}`;
  `GET /status` gives `{"uptime":...,"workers":{...}}`;
  `GET /v1/admin/setup/status` (auth on only). Responses carry
  `X-Request-ID`; CORS exposes `X-Xinference-Error-Code`. Processes
  `xinference-local`, `xinference-supervisor`, `xinference-worker`. Image
  `xprobe/xinference` (docs). JSON is compact (orjson).
- **With a key:** on by default since v3.0. `XINFERENCE_AUTH_ADVANCED=0`
  turns it off. On first run no admin exists and every guarded route
  returns 401 until setup. Send `Authorization: Bearer <key or JWT>`; keys
  start `sk-` or `xf-`. No key: 401
  `{"detail":"Could not validate credentials"}` with
  `WWW-Authenticate: Bearer scope="models:list"`. A wrong key counts as a
  failed attempt and can ban the client IP (429). Sending no key does not.
- **Streaming:** SSE with CRLF framing (`data: {...}\r\n\r\n`), ends with
  `data: [DONE]`. JSON has `", "` and `": "` spacing. On the vLLM path there
  is no role-only first chunk (role is added to the first content delta);
  the Transformers path sends a role-only first chunk. The finish chunk has
  `delta: {"content": ""}` and `usage`. With `include_usage`, `usage` is
  null on every chunk with choices, then a `choices: []` usage chunk. Pings
  only every 600 s. A mid-stream error is `data: {"error": "<text>"}` with
  no `[DONE]`.
- **For the gateway:** probe `/v1/cluster/auth` first. Never send a guessed
  key, as failures can ban 127.0.0.1. Keep only `model_type == "LLM"` for
  chat and skip virtual entries. Replies echo the base model_uid (replica
  suffix removed). A loading model can return 503 with `Retry-After: 30`.
  Non-stream errors are `{"detail": ...}`, not OpenAI style.
- **Not found:** the fields of `/status` `workers`; the ping text of the
  installed sse-starlette (only `>=1.6.5` is pinned); chunk details for the
  llama.cpp, SGLang and MLX engines.

Samples in `xinference/`: `models.json` (code), `anthropic-models.json`
(code), `401.json` (code), `cluster-auth.json` (code), `setup-status.json`
(code), `chat.sse` (code), `chat-include-usage.sse` (code),
`stream-error.sse` (code).

Sources:

- [CLI host and port flags](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/deploy/cmdline.py#L220-L323)
- [Auth on by default](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/constants.py#L163-L178)
- [/v1/models body](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/api/restful_api.py#L2407-L2440)
- [LLM entry fields](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/model/llm/llm_family.py#L290-L320)
- [Open routes](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/api/routers/admin.py#L2366-L2376)
- [401 and IP ban](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/api/oauth2/advanced/auth_service.py#L517-L605)
- [Stream end and errors](https://github.com/xorbitsai/inference/blob/v5.0.0/xinference/api/restful_api.py#L6900-L6954)

## mlx_lm.server

Read only: mlx-lm v0.32.2 (commit `93e6d4a6447b`), read on 2026-12-17.
Links below are at that tag. The old server in mlx-examples `llms/` has moved
to this repo (docs).

- **Port:** 8080, changed with `--port`. No env vars. No official Docker
  image. It is not Mac only: there are `cuda12` and `cpu` extras for Linux.
- **Listens on:** 127.0.0.1 by default, changed with `--host`.
- **Models:** `GET /v1/models` lists models on disk, not the loaded one.
  It scans the Hugging Face cache and lists a repo only if its `main` ref has
  `config.json`, `model.safetensors.index.json` and `tokenizer_config.json`.
  So a model saved as one `model.safetensors` file is not listed, even when
  it is being served. A `--model` that is a local path is added with its
  absolute path as `id`; otherwise `id` is the HF repo id, such as
  `mlx-community/Qwen2.5-7B-Instruct-4bit`. Entries have only `id`, `object`
  and `created` (handler time; the docs wrongly call it the model creation
  time). `GET /v1/models/<repo id>` filters to one repo.
- **Type and context:** not given.
- **Loading:** no GET loads a model. `/v1/models` only scans the disk (slow
  with a large cache). A POST whose `model` differs from the loaded one
  unloads it and loads the new one, which can download from Hugging Face.
- **Fingerprint:** `Server: BaseHTTP/0.6 Python/<version>` and HTTP/1.0, the
  Python stdlib default (shared with any Python `http.server`, so a hint, not
  proof). Only two GET routes: `/v1/models...` and `/health`, which gives
  `{"status": "ok"}` (200) or `{"status": "unavailable"}` (503), with Python
  `json.dumps` spacing. Any other GET (`/props`, `/api/extra/version`) gets
  404 with body `Not Found`. List entries have no `owned_by`. CORS headers
  are `*` by default. Process `mlx_lm.server`, `mlx_lm server` or
  `python -m mlx_lm.server`.
- **With a key:** no auth at all. There is no key option, every endpoint is
  open, and it never sends 401.
- **Streaming:** SSE `data: <json>` with `json.dumps` spacing, ending with
  `data: [DONE]`. No role-only first chunk: every delta has
  `"role": "assistant"`, and `content` is left out when empty. The finish
  chunk's delta is `{"role": "assistant"}`. Reasoning is in `delta.reasoning`.
  During prompt processing it sends `: keepalive <done>/<total>` comments. The
  usage chunk (only with `stream_options.include_usage`) has
  `"object": "chat.completion"` (not `.chunk`) and `choices: []`. A failure
  before streaming gives JSON `{"error": "<msg>"}` with 400, or 404 when
  generation cannot start (for example a bad model name). A failure mid-stream
  stops the stream with no error event and no `[DONE]`.
- **For the gateway:** `model` is honoured. Leave it out or send
  `"default_model"` to use `--model`; any other string is loaded as an HF repo
  id or local path, which evicts the current model and may download. Chunks
  echo the request `model` (literal `default_model` when absent), not the real
  id. POST needs a `Content-Length` header; chunked request bodies get 411.
  `max_tokens` defaults to 512.
- **Not found:** `/models` without `/v1`, `/props`, `/version`, or any context
  length or model metadata over HTTP.

Samples in `mlx-lm/`: `models.json` (code), `health.json` (code),
`health-503.json` (code), `error.json` (code), `headers.txt` (code),
`chat.sse` (code), `chat-with-usage-and-keepalive.sse` (code). There is no
401 sample because the server has no auth.

Sources:

- [CLI defaults, server.py](https://github.com/ml-explore/mlx-lm/blob/v0.32.2/mlx_lm/server.py#L1924-L1951)
- [GET routes and /health, server.py](https://github.com/ml-explore/mlx-lm/blob/v0.32.2/mlx_lm/server.py#L1787-L1812)
- [Model list, server.py](https://github.com/ml-explore/mlx-lm/blob/v0.32.2/mlx_lm/server.py#L1814-L1870)
- [Stream chunks and usage, server.py](https://github.com/ml-explore/mlx-lm/blob/v0.32.2/mlx_lm/server.py#L1453-L1743)
- [Model swap on POST, server.py](https://github.com/ml-explore/mlx-lm/blob/v0.32.2/mlx_lm/server.py#L477-L486)
- [Server docs, SERVER.md](https://github.com/ml-explore/mlx-lm/blob/v0.32.2/mlx_lm/SERVER.md#L163-L175)
- [Python Server header, http/server.py](https://github.com/python/cpython/blob/v3.12.8/Lib/http/server.py#L601-L634)

## TabbyAPI

Read only: TabbyAPI main (commit `9c601088440e`), read on 2026-12-17.
Links below are at that commit. No releases or tags, so main as of
2026-12-13; `pyproject.toml` says `0.0.1`.

- **Port:** 5000, changed with `network.port` in `config.yml` or `--port`.
  If the port is taken it exits; there is no fallback port. No env var was
  found. The Docker image exposes 5000.
- **Listens on:** `127.0.0.1` by default (`network.host`, or `--host`). The
  official Docker image runs `main.py --host 0.0.0.0`.
- **Models:** `GET /v1/models` (alias `/v1/model/list`) depends on the key.
  An API key sees only the loaded model; an admin key (or
  `disable_auth: true`) sees every model folder under `model_dir`. The id is
  the folder path relative to `model_dir` (for example `name/exl3/4.0bpw`).
  `GET /v1/model` gives the loaded card with `parameters` (id is the folder
  name only), or 503 `{"detail":"No models are currently loaded."}`.
  `/v1/model/embedding/list` and `/v1/model/draft/list` list other kinds.
- **Type and context:** `max_model_len` and `meta.n_ctx` give the loaded
  context; `meta.n_ctx_train` the trained one. In the admin list only the
  loaded entry has them set (others: `n_ctx: null`, `size: 0`). No type
  field; embedding models have their own endpoints.
- **Loading:** no GET loads. `POST /v1/model/load` (admin) loads. With
  `model.inline_model_loading: true` (off by default), a chat or completion
  POST with an admin key and another model name loads that model.
- **Fingerprint:** `GET /.well-known/serviceinfo` (no key) returns
  `"software":{"name":"TabbyAPI",...}`. `GET /health` (no key) returns
  `{"status":"healthy","issues":[]}`. `/openapi.json` has
  `info.title: "TabbyAPI"`. `/ui/` is a page titled `TabbyAPI Chat`. Cards
  have `owned_by: "tabbyAPI"` and `created` set to request time. Process
  `python3 start.py` or `python main.py`, next to `config.yml` and
  `api_tokens.yml`. Image `ghcr.io/theroyallab/tabbyapi`. Headers are
  uvicorn defaults.
- **With a key:** on by default. The first start writes random `api_key` and
  `admin_key` to `api_tokens.yml` and prints them. Send `x-api-key`,
  `x-admin-key` or `Authorization: Bearer`. No key: 401
  `{"detail":"Please provide an API key"}`; wrong key: 401
  `{"detail":"Invalid API key"}`. Open: `/health`,
  `/.well-known/serviceinfo`, `/openapi.json`, `/docs`, `/redoc`, `/ui`.
- **Streaming:** SSE with CRLF framing (`data: {...}\r\n\r\n`), ends with
  `data: [DONE]`. No role-only first chunk: `role` is merged into the first
  content delta. No `system_fingerprint`. The finish chunk adds `eos_reason`
  and a llama.cpp-style `timings` object. With `include_usage`, the finish
  chunk is sent with `finish_reason: null`, then a usage chunk that still
  has one choice. Pings `: ping - <UTC time>` every 15 s
  (`network.sse_ping_interval`). A mid-stream error is one
  `data: {"error":{"message":...,"trace":null}}` event with no `[DONE]`.
- **For the gateway:** do not treat admin-list entries as ready; check
  `max_model_len` or `GET /v1/model`. The request `model` is ignored unless
  inline loading is on; then a different name triggers a slow load (admin)
  or a 401 (API key). Send the loaded id. Parse CRLF and tolerate extra keys
  (`eos_reason`, `timings`, `prompt_progress`).
- **Not found:** env vars for host and port.

Samples in `tabbyapi/`: `models.json` (code), `models-admin.json` (code),
`model.json` (code), `model-503.json` (code), `health.json` (code),
`serviceinfo.json` (code), `401.json` (code), `401-wrong-key.json` (code),
`chat.sse` (code), `stream-error.sse` (code).

Sources:

- [Host and port defaults](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/common/config_models.py#L37-L57)
- [Health, serviceinfo, model list](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/endpoints/core/router.py#L81-L164)
- [ModelCard fields](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/endpoints/core/types/model.py#L13-L69)
- [Key checks and 401 text](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/common/auth.py#L203-L260)
- [Chat chunks](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/endpoints/OAI/utils/chat_completion.py#L212-L323)
- [Stream end and errors](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/endpoints/OAI/utils/chat_completion.py#L1174-L1194)
- [Docker command](https://github.com/theroyallab/tabbyAPI/blob/9c601088440e225979cc217473a767878beb024b/docker/Dockerfile#L56-L62)

## Aphrodite (now Sonar)

Read only: Sonar v0.26.0 (commit `f54857e82916`), read on 2026-12-17.
Links below are at that commit. Aphrodite Engine was renamed Sonar; the old
`aphrodite-engine` repos redirect to `dphnAI/sonar`. It is a vLLM fork.

- **Port:** 2242, changed with `--port`. No env var sets it (`SONAR_PORT` is
  an internal port base). `--uds <path>` serves on a Unix socket instead.
  Docker examples map `-p 2242:2242` (docs).
- **Listens on:** all IPv4 addresses by default (`--host` unset binds `""`).
  The README says `127.0.0.1:2242` (docs), but the code binds all.
  `--host 127.0.0.1` limits it.
- **Models:** `GET /v1/models` lists what is loaded: one card per
  `--served-model-name` (else the `--model` value), then loaded LoRA cards
  (`root` = adapter path, `parent` = base name). Nulls are kept. Kobold
  `GET /api/v1/model` gives `{"result":"sonar/<first served name>"}`.
- **Type and context:** `max_model_len` on base cards (null on LoRA cards).
  Kobold `GET /api/v1/config/max_context_length` gives the same number as
  `{"value":...}`. Model type is not given.
- **Loading:** no GET loads a model. LoRA loading is POST only, and only
  with `SONAR_ALLOW_RUNTIME_LORA_UPDATING=1`.
- **Fingerprint:** `owned_by: "sonar"` at this version (`"aphrodite"` in
  v0.10.0, `"pygmalionai"` in v0.6.7 and v0.9.1). Kobold model prefix
  `sonar/` (was `aphrodite/`). `/metrics` names start with `sonar:`;
  `system_fingerprint` is `sonar-<version>...-<hash8>`. `GET /version`
  gives `{"version":"0.26.0"}`, like vLLM. Pitfall: `GET /api/extra/version`
  is hard-coded `{"result":"KoboldCpp","version":"1.63"}`, so check the
  prefix or `owned_by` before calling it KoboldCpp. Process `sonar serve`,
  `sonar run`, or the deprecated `aphrodite serve|run`; child titles
  `SONAR::EngineCore`, `SONAR::APIServer_<n>`. The build script pushes
  `alpindale/aphrodite-openai` (entrypoint `sonar run`). No custom header.
- **With a key:** `--api-key` (several allowed) or `SONAR_API_KEY`. Only
  `/v1`, `/v2`, `/inference`, `/cohere` are guarded. A missing or wrong
  Bearer key gets 401 `{"error":"Unauthorized"}`. Open: `/version`,
  `/health`, `/ping`, `/load`, `/metrics`, `/docs`, `/openapi.json`,
  `/invocations`, and all Kobold `/api/...` routes, including generation
  (docs warn about this).
- **Streaming:** same as vLLM: standard SSE, compact JSON, `data: [DONE]`.
  Role-only first chunk; some fields sent as `null`; `stop_reason` on the
  last chunk. `system_fingerprint` on the last chunk, or on the usage chunk
  (`choices:[]`) with `include_usage`. Reasoning text is in `reasoning`, not
  `reasoning_content`. Mid-stream error is `data: {"error":{...}}` then
  `[DONE]`. Keep-alive comments only with `--sse-keep-alive-interval`.
- **For the gateway:** `model` must equal a served or LoRA name, else 404
  `NotFoundError`; an empty `model` uses the first served name
  (`SONAR_SKIP_MODEL_NAME_VALIDATION=1` turns the check off). The reply
  `model` is the served name. Handle both 401 and OpenAI error shapes.
- **Not found:** the Rust frontend; whether `alpindale/aphrodite-openai` is
  still pushed for v0.26.0; any docs example of these bodies.

Samples in `aphrodite/`: `models.json` (code, with a LoRA card),
`version.json` (code), `kobold-model.json` (code),
`kobold-max-context-length.json` (code), `kobold-extra-version.json` (code),
`401.json` (code), `404-model.json` (code), `chat.sse` (code),
`chat-include-usage.sse` (code), `chat-stream-error.sse` (code).

Sources:

- [Port flag](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/sonar/entrypoints/common/cli_args.py#L289-L292)
- [Socket bind](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/sonar/entrypoints/launchers/launcher.py#L513-L564)
- [ModelCard, owned_by sonar](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/sonar/entrypoints/serve/engine/protocol.py#L90-L118)
- [Kobold routes](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/sonar/entrypoints/openai/kobold/api_router.py#L131-L185)
- [Auth middleware](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/sonar/entrypoints/serve/middleware/authenticate.py#L11-L58)
- [Chat SSE](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/sonar/entrypoints/openai/chat_completion/serving.py#L478-L511)
- [Older owned_by "aphrodite" (v0.10.0)](https://github.com/dphnAI/sonar/blob/v0.10.0/aphrodite/endpoints/openai/protocol.py#L151)
- [Docs: README, default address](https://github.com/dphnAI/sonar/blob/f54857e82916469df96f262c681fbb443b5f8a7e/README.md#L53)

## LMDeploy

Read only: LMDeploy v0.18.0 (commit `110965c77064`), read on 2026-12-17.
Links below are at that commit.

- **Port:** 23333, changed with `--server-port`. No env var sets it. Docker
  examples map `-p 23333:23333` (docs). The multi-node router
  `lmdeploy serve proxy` defaults to port 8000.
- **Listens on:** all addresses by default (`--server-name 0.0.0.0`, also for
  the proxy). `--server-name 127.0.0.1` limits it.
- **Models:** `GET /v1/models` lists what is loaded: the base model, then one
  card per LoRA adapter (`--adapters name=path`, PyTorch backend). `id` =
  `root` = `--model-name`, else the model path as given (HF repo id or local
  path). Adapter cards have `parent: null`, so there is no link to the base.
  Nulls are kept. Also `GET /anthropic/v1/models`.
- **Type and context:** not given. No `max_model_len` or type field.
- **Loading:** no GET loads a model; weight changes are POST only. Never send
  `GET /terminate`: with `--allow-terminate-by-client` it kills the server
  (else 400). On the proxy, never send `GET /nodes/terminate_all`.
- **Fingerprint:** `owned_by: "lmdeploy"` plus a `permission` array with
  `modelperm-` ids and `allow_search_indices: true`. `GET /health` gives
  `{"status":"healthy","message":"Engine is healthy."}` (200 when healthy or
  sleeping, else 503). Unique paths `/is_sleeping`, `/distserve/engine_info`,
  `/anthropic/v1/models`; the proxy adds `GET /nodes/status`. `GET /` is the
  Swagger UI. Error bodies are flat `{"message","type","code","param",
"object":"error"}`, with no outer `error` key. No `/version` route, no
  LMDeploy header. Process `lmdeploy serve api_server <model>` or
  `python -m lmdeploy.serve.openai.api_server`. Image
  `openmmlab/lmdeploy` (docs).
- **With a key:** `--api-keys K1 K2 ...`. Every path is guarded except
  `/health`, `/docs`, `/redoc`, `/nodes` prefixes and OPTIONS, so `/`,
  `/openapi.json` and `/metrics` are guarded too. A missing or wrong Bearer
  key gets 401 `{"message":"Unauthorized.","type":"authentication_error",
"code":401,"param":null,"object":"error"}`. `/v1/messages` and
  `/v1/responses` use their own error formats.
- **Streaming:** SSE `data: ...` then `data: [DONE]`, no keep-alives. Chunks
  are `json.dumps` with spaces after `:` and `,`, and nulls are dropped
  (`finish_reason` only on the last chunk). Every delta has
  `role: "assistant"`; there is no separate role-only chunk unless the engine
  first yields no text. With `include_usage`, every chunk gets
  `"usage": null`, then a compact usage chunk with `choices: []`. Mid-stream
  error is `data: {"error": {...}}` then `[DONE]`. `finish_reason` can also
  be `parse_error`, `error` or `abort`.
- **For the gateway:** `model` is required and must equal a listed name, else
  404 "The model '<x>' does not exist." A non-base name picks that LoRA
  adapter. POSTs need `Content-Type: application/json` exactly. While
  sleeping, inference returns 503. The proxy on 8000 may list no models.

Samples in `lmdeploy/`: `models.json` (code, with a LoRA card), `401.json`
(code), `health.json` (code), `chat.sse` (code), `chat-include-usage.sse`
(code), `chat-stream-error.sse` (code).

Sources:

- [Port and bind defaults](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/cli/serve.py#L46-L52)
- [/v1/models route](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/serve/openai/endpoints/models.py#L16-L25)
- [ModelCard and error shapes](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/serve/openai/protocol.py#L11-L50)
- [/health and /terminate](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/serve/openai/endpoints/management.py#L26-L53)
- [Auth middleware](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/serve/utils/server_utils.py#L88-L142)
- [Chat SSE](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/serve/openai/chat_completions/serving.py#L229-L328)
- [Proxy defaults to port 8000](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/lmdeploy/cli/serve.py#L198-L199)
- [Docs: api_server and Docker](https://github.com/InternLM/lmdeploy/blob/110965c7706bbbeb31e21df5d7ef2531fe01c935/docs/en/llm/api_server.md#L22-L33)

## Docker Model Runner

Read only: docker/model-runner v1.2.10 (commit `bca21ba37186`), read on
2026-12-17. Links below are at that commit. Bundled llama.cpp is b12359
(commit `b1b770d90d94`). The repo has the daemon, the `docker model` CLI and
the CE image; Docker Desktop adds closed parts, so Desktop facts are (docs).

- **Port:** 12434, set with `MODEL_RUNNER_PORT` (the CE image sets it); without
  it the daemon uses a Unix socket only. `docker model install-runner --port`
  sets the host port. Docker Cloud uses 12435, TLS 12444/12445. On Desktop,
  host TCP is opt-in (docs).
- **Listens on:** all interfaces inside the container. The CE container is
  published on 127.0.0.1 by default (`--host`), plus the docker bridge gateway
  IP (e.g. 172.17.0.1) when Docker is not rootless.
- **Models:** `GET /v1/models` (same as `/engines/v1/models`) lists pulled
  models, `{"object":"list","data":[...]}`, `data` never null. Ids are OCI refs
  like `ai/smollm2:latest`, or a `sha256:` digest if untagged. `GET /models` is
  a native array. Loaded models: `GET /engines/ps` and Ollama-style
  `GET /api/ps`. `GET /api/tags` also works.
- **Type and context:** each `/v1/models` item has a `dmr` object with optional
  `context_window`, `architecture`, `parameters`, `quantization`, `size`. No
  model type; `mode` (`completion`, `embedding`, ...) is only in `/engines/ps`.
- **Loading:** no GET loads. Inference POSTs, `POST /engines/_configure`, POSTs
  with `X-Preload-Only: true` and Ollama `POST /api/chat|generate` do. Never
  send `GET /models/{name}?remote=true` (calls the registry) or
  `GET /models/{name}/export` (streams the model as tar).
- **Fingerprint:** `GET /` gives 200 plain text `Docker Model Runner is
running` (exact path only). `owned_by: "docker"` plus the `dmr` object.
  `GET /api/version` is hard-coded `{"version":"0.1.0"}` (not real Ollama) and
  `/api/tags` entries have `size: 0`. Unique paths `/engines/status`,
  `/engines/ps`, `/engines/df`. CE container `docker-model-runner`, image
  `docker/model-runner`, label `com.docker.model-runner.role=controller`.
  Child engine `llama-server` (Linux) or `com.docker.llama-server` (macOS).
- **With a key:** no API key; `Authorization` is ignored (also docs). A request
  with an `Origin` not on the allow-list (`DMR_ORIGINS` plus localhost) gets
  403 plain text `Origin not allowed`.
- **Streaming:** llama.cpp SSE passed through, `data: ...` then
  `data: [DONE]`. Role-only first chunk; the last has `delta:{}` and a
  `timings` object. `model` in chunks is the GGUF bundle path, not the
  requested name (derived, not observed). `:` ping after 30 s idle. Mid-stream
  error is `data: {"error":{...}}` with no `[DONE]`. Usage chunk only with
  `include_usage`. vLLM, SGLang and MLX backends not checked.
- **For the gateway:** `model` is required; unknown names get a plain-text 404.
  DMR errors are `text/plain`, llama.cpp errors are JSON. Max body 10 MiB. No
  write timeout; the first request blocks while loading. Do not forward a
  browser `Origin` or a `docker-model-cli/` User-Agent.
- **Not found:** Desktop's bind address, process name and `/` body; whether
  chat accepts short names like `smollm2`; exact `quantization` strings and
  release `/version` value.

Samples in `docker-model-runner/`: `models.json`, `native-models.json`
(`config.gguf` left out), `tags.json`, `ps.json`, `api-ps.json`,
`status.json`, `root.txt`, `api-version.json`, `version.json` (value
assumed), `chat.sse`. All (code).

Sources:

- [Root, /version and TCP bind](https://github.com/docker/model-runner/blob/bca21ba371860619d878d0d22fbf5401b6badd2b/pkg/server/server.go#L199-L277)
- [OpenAI model list shape](https://github.com/docker/model-runner/blob/bca21ba371860619d878d0d22fbf5401b6badd2b/pkg/inference/models/api.go#L30-L124)
- [Ollama layer and fixed version](https://github.com/docker/model-runner/blob/bca21ba371860619d878d0d22fbf5401b6badd2b/pkg/ollama/http_handler.go#L69-L248)
- [install-runner host and port](https://github.com/docker/model-runner/blob/bca21ba371860619d878d0d22fbf5401b6badd2b/cmd/cli/commands/utils.go#L215-L222)
- [CORS Origin check](https://github.com/docker/model-runner/blob/bca21ba371860619d878d0d22fbf5401b6badd2b/pkg/middleware/cors.go#L12-L58)
- [CE image env and entrypoint](https://github.com/docker/model-runner/blob/bca21ba371860619d878d0d22fbf5401b6badd2b/Dockerfile#L70-L89)
- [llama.cpp b12359 chunk fields](https://github.com/ggml-org/llama.cpp/blob/b12359/tools/server/server-task.cpp#L1114-L1167)
- [Docs: DMR API reference](https://github.com/docker/docs/blob/417deca5efe27f1f09f1010a2de7e456ba3b0cd1/content/manuals/ai/model-runner/api-reference.md)

## NVIDIA NIM

Read only: NVIDIA NIM 2.1.7, from NVIDIA's docs, read on 2026-12-17.
Links below are docs pages. NIM is closed source, so every fact here is from
the docs. NIM 2.x runs nginx in front of a bundled engine: vLLM 0.33.0 or
SGLang 0.5.23 in 2.1.7. Many bodies are that engine's (see vLLM and SGLang).

- **Port:** 8000, changed with env `NIM_SERVER_PORT`. Health endpoints can
  move to `NIM_HEALTH_PORT`. The engine listens on 8001 (`NIM_BACKEND_PORT`)
  on loopback inside the container. SageMaker mode uses 8080. The quickstart
  publishes `-p 8000:8000`.
- **Listens on:** the host bind is whatever `docker run -p` sets; a plain
  `-p 8000:8000` uses all host addresses (Docker default). The proxy's bind
  inside the container is not documented for 2.x (1.15.0 logged `0.0.0.0`).
- **Models:** `GET /v1/models` is passed to the engine, so it has the
  engine's shape (vLLM or SGLang) and lists the loaded model plus any LoRA
  adapters. The id is `NIM_SERVED_MODEL_NAME` if set, else the model name,
  e.g. `meta/llama-3.1-8b-instruct`. Model-free NIM derives it from
  `NIM_MODEL_PATH` (a local path stays a path).
- **Type and context:** set by `NIM_MAX_MODEL_LEN`. It shows in `/v1/models`
  only if the engine reports it (vLLM's `max_model_len`). Type is not given.
- **Loading:** no GET loads a model; the model is picked and downloaded at
  start. LoRA loads via `POST /v1/load_lora_adapter` or a directory watcher.
  `/v1/health/live` doesn't need the model; `/v1/health/ready` asks the
  engine's `/health` and returns 503 while the model loads.
- **Fingerprint:** `GET /v1/health/ready` or `/v1/health/live` returns
  `{"object":"health.response","message":"ready","status":"ready"}` with
  `Server: nginx/1.18.0 (Ubuntu)`. `GET /v1/version` returns
  `{"release":...,"openapi_spec":...}`; `GET /v1/metadata` has `profile_id`
  and `profile_name`. Unknown paths get 404
  `{"error":"Not Found","message":"The requested endpoint does not exist"}`.
  Metrics are at `/v1/metrics`. `/v1/models` alone can't tell it from vLLM
  (`owned_by: "vllm"`). Images `nvcr.io/nim/<org>/<model>:<ver>`; the startup
  log says `Starting vLLM v...` or `Starting SGLang v...`.
- **With a key:** no inbound key. `--api-key` and `--admin-api-key` are
  denied, and `x-api-key` is not checked; auth must be added outside. So there
  is no 401 body. `NGC_API_KEY` and `HF_TOKEN` are for downloads only.
  `NIM_SSL_MODE` can turn on TLS, so a plain-HTTP probe would fail.
- **Streaming:** standard SSE, `data: {...}` then `data: [DONE]`. The first
  chunk is role-only. The rest follows the engine, so expect vLLM's
  `system_fingerprint` or SGLang's `matched_stop`. 2.1.7 has a known issue:
  intermittent 502 from nginx keep-alive reuse with vLLM 0.33.0; the fix is
  `NIM_PROXY_UPSTREAM_KEEPALIVE_REQUESTS=1`.
- **For the gateway:** use the `/v1/models` id exactly. Don't add trailing
  slashes: nginx may 307 to a `Location` without the port. On SGLang images,
  a `:` in a name means `base:adapter`. Accept extra engine fields.
- **Not found:** the proxy bind address; host process names; whether vLLM's
  `/version`, `/health`, `/load` are reachable (probably 404); the item
  fields in `/v1/metadata`; a 2.x verbatim `/v1/models` body.

Samples in `nim/`: `models.json` (docs, verbatim from the 1.15.0 docs; 2.1.7
returns the engine's shape), `health-ready.json` (docs), `404.json` (docs),
`version.json` (docs shape, values filled in), `metadata.json` (docs shape,
values illustrative), `chat.sse` (docs, final chunk added).

Sources:

- [Architecture: nginx proxy and ports](https://docs.nvidia.com/nim/large-language-models/2.1.7/reference/architecture)
- [Quickstart: health headers and streaming](https://docs.nvidia.com/nim/large-language-models/2.1.7/get-started/quickstart)
- [Environment variables](https://docs.nvidia.com/nim/large-language-models/2.1.7/reference/environment-variables)
- [API reference: NIM endpoints](https://docs.nvidia.com/nim/large-language-models/2.1.7/reference/api-reference)
- [Denied arguments (no API key)](https://docs.nvidia.com/nim/large-language-models/2.1.7/reference/advanced-configuration)
- [Release notes 2.1.7: engines, 404 body, known issues](https://docs.nvidia.com/nim/large-language-models/2.1.7/about-nim-llm/release-notes)
- [Model-free NIM: model id](https://docs.nvidia.com/nim/large-language-models/2.1.7/deployment/model-free-nim)
- [1.15.0 getting started: /v1/models example](https://archive.docs.nvidia.com/nim/large-language-models/1.15.0/getting-started.html)

## MLC LLM

Read only: MLC LLM v0.26.dev0 (commit `8405e6974f9c`), read on 2026-12-17.
Links below are at that commit. No real release exists (only a 2023
`v0.1.dev0` prerelease), so this is the newest tag.

- **Port:** 8000, changed with `--port`. CLI flag only, no env var or config
  file. No official Docker image was found.
- **Listens on:** `127.0.0.1` by default; `--host` changes it. The ready line
  is `Uvicorn running on http://127.0.0.1:8000` (docs).
- **Models:** `GET /v1/models` lists only what was loaded at startup: the
  positional `model` plus an optional `--embedding-model`. Draft models
  from `--additional-models` are not listed. It is the only list endpoint.
  The id is the `model` argument exactly as typed: an `HF://...` link, an
  MLC model dir or a local path to `mlc-chat-config.json`.
- **Type and context:** not given. Entries have only `id`, `created`,
  `object`, `owned_by`.
- **Loading:** no GET loads, and there is no load or unload endpoint.
  Models are fixed when the process starts.
- **Fingerprint:** `owned_by: "MLC-LLM"`; `created` is the request time. No
  `/health`, `/version` or `/ping`: they return 404 `{"detail":"Not Found"}`.
  `GET /metrics` is plain text starting with `# NOTE: these metrics count
token in the unit of serving model's tokenization`, then tab-separated
  lines. `/openapi.json` lists `/microserving/prep_recv`,
  `/microserving/remote_send` and `/microserving/start_generate`. Chat chunks
  have `"system_fingerprint":""`. Process `mlc_llm serve <model>` or
  `python -m mlc_llm serve`. No custom headers.
- **With a key:** off by default; `--api-key K` turns it on (no env var,
  not in the docs). The `Bearer ` prefix is stripped from `Authorization`
  and compared. Missing or wrong key: 401 `{"detail":"Invalid API Key"}`.
  Only the OpenAI routes are guarded; `/metrics`, `/microserving/*`,
  `/debug/*`, `/docs`, `/redoc` and `/openapi.json` stay open.
- **Streaming:** standard SSE with LF framing, compact JSON, ends with
  `data: [DONE]`. Nulls are kept. No role-only first chunk:
  `"role":"assistant"` is in every delta. The finish chunk may have
  `content: ""`. With `include_usage`, a `choices: []` usage chunk follows,
  with `usage.extra: null`. No keep-alive lines. An error after the stream
  starts ends the connection with no error event and no `[DONE]`.
- **For the gateway:** with one chat model, any `model` value is accepted
  and echoed back in chunks (`null` if omitted), so use the listed id. If
  the request has `user`, the chunk `id` is that string. App errors are
  double-encoded: the body is a JSON string holding
  `{"object":"error","message":...,"code":N}`. Treat ids as private, since
  they can be local paths.
- **Not found:** an official Docker image; an in-stream error frame.

Samples in `mlc-llm/`: `models.json` (code), `chat.sse` (code),
`chat-include-usage.sse` (code), `401.json` (code), `health-404.json`
(code), `error-400.json` (code).

Sources:

- [Host, port and API key flags](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/cli/serve.py#L182-L217)
- [Server setup and routers](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/interface/serve.py#L60-L131)
- [Key check and /v1/models](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/serve/entrypoints/openai_entrypoints.py#L29-L126)
- [ModelResponse (owned_by)](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/protocol/openai_api_protocol.py#L121-L129)
- [Chat chunk building](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/serve/engine_base.py#L819-L887)
- [Double-encoded errors](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/protocol/error_protocol.py#L17-L30)
- [Metrics text](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/python/mlc_llm/serve/engine_base.py#L242-L270)
- [REST docs](https://github.com/mlc-ai/mlc-llm/blob/v0.26.dev0/docs/deploy/rest.rst)

## Lemonade

Read only: Lemonade Server v2026.51.5 (commit `f4080ebd4060`), read on
2026-12-17. Links below are at that commit. It is now a C++ server (`lemond`)
that starts backends such as llama.cpp `llama-server` and proxies to them.

- **Port:** 13305, changed with `lemond --port` or `port` in the config file.
  Builds before v10.1.0 used 8000 (docs). Each `llama-server` child gets a
  free port from 8001 up, on 127.0.0.1. Docker uses 13305.
- **Listens on:** `localhost` by default, so both 127.0.0.1 and ::1.
  `--host 0.0.0.0` or `host` in the config widens it, with a warning. The
  Docker image runs `./lemond --host 0.0.0.0`.
- **Models:** every route is served under `/v1/`, `/v0/`, `/api/v1/` and
  `/api/v0/`. `GET /v1/models` lists downloaded models (on disk, not
  loaded); `?show_all=true` lists the whole registry. Loaded models are in
  `GET /v1/health`: `model_loaded` and `all_models_loaded[]`. Ids are
  registry names like `Qwen3-0.6B-GGUF`, user-registered names, or cloud
  ids `<provider>.<upstream-id>`. Ollama-style `GET /api/tags` also exists.
- **Type and context:** `labels` (`chat`, `embeddings`, `reasoning`, ...) and
  `recipe` (`llamacpp`, `flm`, `cloud`, ...). `context_length` and
  `max_context_window` when known. In `/v1/health`, `all_models_loaded[].type`
  (`llm`, `embedding`, ...).
- **Loading:** no GET loads in the routes read. `POST /v1/chat/completions`
  downloads and loads a missing model, and with `max_loaded_models: 1` it
  evicts the loaded one. Never probe with POST.
- **Fingerprint:** `owned_by: "lemonade"` and `created: 1234567890` on every
  entry, plus `recipe`, `checkpoint`, `checkpoint_status`, `downloaded`.
  `GET /live` gives `{"status":"ok"}` and is always open. `GET /api/version`
  gives the fake Ollama `{"version":"0.16.1"}`, so an Ollama check may
  mis-tag it. Unknown route: 404 `{"error":{"message":"The requested endpoint
does not exist","path":...,"type":"not_found"}}`. Process `lemond` (CLI
  `lemonade`, tray `lemonade-tray`). Image
  `ghcr.io/lemonade-sdk/lemonade-server` (docs). A UDP beacon on port 13305
  sends `service: "lemonade"` (on by default). Keys are sorted
  alphabetically in JSON.
- **With a key:** off by default; env `LEMONADE_API_KEY` turns it on
  (`LEMONADE_ADMIN_API_KEY` for `/internal/*`). Send `Authorization: Bearer`.
  Missing or wrong key: 401 `{"error": "Invalid or missing API key"}`. The
  check is by path prefix (`/api/`, `/v0/`, `/v1/`, `/mcp`, `/metrics`), so
  unknown `/v1/...` paths also get 401. Open: `/live`, `/`, `/static`,
  `/status`, `/docs`.
- **Streaming:** llama.cpp bytes are passed through, so chunks are
  llama-server's: role-only first chunk (`"content": null`), `model` is the
  GGUF file path, last chunk has `delta: {}` and `timings` (docs). LF
  framing, ends with `data: [DONE]` (added if the backend left it out).
  `: ping` comments after 1 s of silence. A backend error is
  `data: {"error":{"message":...,"status_code":N,"type":"backend_error"}}`
  with no `[DONE]`. Usage chunk only with `include_usage` (docs).
- **For the gateway:** skip `recipe: "cloud"` entries; they go to paid
  APIs. Do not treat `downloaded: true` as loaded. Reply `model` is a file
  path, not the id, so treat it as private. A probe on 8001+ may hit a
  child `llama-server`; match it with `all_models_loaded[].backend_url`.
- **Not found:** every GET route was not audited; the `/api/ps` shape;
  whether local models send cost fields; a Server or version header.

Samples in `lemonade/`: `models.json` (code), `health.json` (docs),
`live.json` (code), `ollama-version.json` (code), `401.json` (code),
`401-admin.json` (code), `404.json` (code), `405.json` (code), `chat.sse`
(docs), `stream-error.sse` (code).

Sources:

- [Default port and host](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/resources/defaults.json#L36-L86)
- [Model entry fields](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/server/services/model_json.cpp#L58-L181)
- [Health handler](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/server/routes/lemonade/system/health.cpp#L146-L197)
- [/live](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/server/routes/lemonade/system/live.cpp#L46-L51)
- [Auth and 404 middleware](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/server/core/request_middleware.cpp#L117-L285)
- [Chat auto-load](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/server/routes/openai/text/chat_completions.cpp#L159-L160)
- [Streaming proxy](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/src/cpp/server/streaming_proxy.cpp#L176-L421)
- [Streaming docs example](https://github.com/lemonade-sdk/lemonade/blob/v2026.51.5/docs/api/openai.md#L173-L181)

## GPT4All (later)

Read only: GPT4All v3.10.0 (commit `228d5379cfb5`), read on 2026-12-17. Port
4891 on 127.0.0.1 only. Why later: no streaming (`"stream": true` gets 400);
unknown or unsupported fields such as `stream_options` or `tools` get 400;
with the API off the app still holds 4891 and answers 401 with an empty body
to every route; no release since 2025-02, so the project looks dormant. To
recognise and skip it: `/v1/models` items have `owned_by: "humanity"` and
`created: 0`. Samples in `gpt4all/` (all code): `models.json`,
`stream-error.json`, `get-chat-completions-405.json`, `server-disabled-401.txt`.
Sources: [server.cpp](https://github.com/nomic-ai/gpt4all/blob/v3.10.0/gpt4all-chat/src/server.cpp#L82-L188),
[listen and 401](https://github.com/nomic-ai/gpt4all/blob/v3.10.0/gpt4all-chat/src/server.cpp#L458-L476), [docs: API server](https://github.com/nomic-ai/gpt4all/blob/v3.10.0/gpt4all-bindings/python/docs/gpt4all_api_server/home.md).
