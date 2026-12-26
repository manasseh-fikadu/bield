# Local inference

Bield can find the model runners on your machines, such as Ollama, LM Studio, vLLM and llama.cpp's server, list their models on the **Inference** page, and serve all of them at one OpenAI-compatible address, `/v1` on Bield. A client is set up once, with Bield's address and an API token, and picks a model by name. Bield sends each request to a machine that has the model, over the tailnet.

Bield uses the runners you already run. Admins can [start and stop](#starting-and-stopping-a-runner) one that is a systemd service or a Docker container. Bield doesn't install runners, or download or load models.

## Turning it on

It's off until an admin turns on **Find local model runners** in Settings, under Inference. The setting is for the whole tailnet (`inference.find`). While it's off, the agents ask no port anything, and turning it off drops everything they reported.

Each machine needs [the agent](agent.md), version 1.7.0 or newer. It looks for runners at most every 60 seconds (`INFERENCE_INTERVAL`), so a runner you start shows up within a minute or so. On Windows, `agent.ps1` finds running runners the same way, but not stopped ones, and it can't name a runner's Docker container.

The machine Bield runs on needs an agent too, though Bield measures that machine itself. While finding runners is on, Bield lets an agent enroll there and ignores its metrics. The Inference page says when that machine has no agent, with a button for admins to install one.

[AI usage](coding.md#what-it-sends) says exactly what the agent sends about runners, and `--inference-print` shows it for a machine without sending anything. The agent never sends a process's arguments, its environment, a model's files or a runner's configuration.

## Which runners

The agent asks the usual ports of these runners on `127.0.0.1` (or `::1`), plus any port of a process it knows by name:

Ollama, LM Studio, vLLM, SGLang, llama.cpp's server, llamafile, llama-swap, LocalAI, text-generation-webui, TGI, Jan, KoboldCpp, Xinference, MLX LM, TabbyAPI, Aphrodite, LMDeploy, Docker Model Runner, NVIDIA NIM, MLC LLM and Lemonade.

Another server that answers `GET /v1/models` the way OpenAI's API does shows up as **OpenAI-compatible**. It only asks GETs that change nothing and load no model, and it sends no key. A runner on a port it doesn't look at, under a process name it doesn't know, isn't found until an admin [adds the port](#a-runner-on-another-port).

Ollama, llama.cpp's server, vLLM, llama-swap, LocalAI, KoboldCpp and Docker Model Runner have been run for real. The others were worked out from their source code and docs, and [`agent/testdata/inference/README.md`](../agent/testdata/inference/README.md) has what was found for each.

Bield leaves out what looks like a proxy to paid cloud APIs, such as LiteLLM, Open WebUI or AnythingLLM, by the name of its process, service or container. It never sends requests there.

### A runner on another port

The agent can miss a runner that listens on its own port and starts through a wrapper script. An admin can add the port: open the machine's page, choose **Edit**, and put it in **Extra ports for model runners**, with commas between ports. From the command line:

```sh
bield devices set desktop --runner-ports 9000,9001
```

A machine can have 10 extra ports. The agent hears of them with its next heartbeat, and treats them as it does the usual ones: it only asks GETs that change nothing, only on the machine's own loopback address, and with no key. It still leaves out proxies to paid cloud APIs.

This needs agent 1.8.0 or newer. An older one ignores the ports, and the Inference page says which machines to update.

## The Inference page

The page lists each machine's runners and their models: whether each model is loaded or only available, its type, context length, size and quantization. Search, and filter by machine, runner or state. Viewers see the models, but not the ports, processes, services or containers. Under a machine's name is how busy its [GPUs](agent.md#gpus) are and how much of their memory is free, if its agent is 1.9.0 or newer.

Each runner says how Bield reaches it, or why it can't:

| Shown | When |
| --- | --- |
| **served here** | The runner is on the machine Bield runs on. Bield connects to it on `127.0.0.1`. |
| **served over SSH** | Bield has [SSH access](ssh.md) to the machine, and connects to the runner on that machine's `127.0.0.1` through it. |
| **served on the tailnet** | Bield has no SSH access there, and the runner listens on every address, so Bield connects to the machine's tailnet address. |
| **set up SSH for this machine** | The runner listens only on loopback, and Bield has no SSH access to reach it. |
| **it needs its own key** | The runner asks for a key to list its models. Bield doesn't send one. |
| **it isn't running**, **it's starting**, **it answers with an error** | Bield sends it nothing until it's back. |

A machine whose agent hasn't reported for 90 seconds drops out of `/v1` until it reports again.

### Starting and stopping a runner

Admins have a **Start** or **Stop** button on a runner that is a systemd service or a Docker container. Bield asks first, and names the service or container:

- **Services**: Bield runs `systemctl start` or `systemctl stop` over [SSH](ssh.md#stopping-what-runs), so it needs SSH access to the machine, also when that's the machine Bield runs on. A system service needs root, or sudo without a password.
- **Containers**: Bield uses Docker, so it works wherever the [Docker page](docker.md) does.

Any other runner has no button, and the page says why. That's one started by hand or by a desktop app such as LM Studio, one on Windows, one on a Mac, whether launchd or Docker runs it, and an OpenAI-compatible server Bield doesn't know by name.

The page shows the new state at once. A runner Bield started says **Starting** until its agent finds it answering, which can take a minute or more, and longer if it loads a model first. If it doesn't start, it shows as stopped again: after a couple of minutes for a service the agent knows by its name, such as `ollama.service`, and otherwise after 10. The agent doesn't see stopped containers, or stopped services with other names, so Bield only lists those it stopped itself, and forgets them when it restarts. Start a container from the Docker page then, and a service on its machine.

The agent says which service or container a runner is. It doesn't need root for that from version 1.8.0. An older agent only knows it for runners of its own user, so for most containers, and for Ollama as its install script sets it up, update the agent. Before Bield starts or stops it, it asks the machine what that service or container runs, and refuses if neither its name nor its command or image is a model runner's. A service that starts its runner through a script with another name can be refused for that reason, and its machine's page can still stop it.

Each start and stop is in the activity log, with who did it.

## Using `/v1`

Bield's `/v1` is at the address you open Bield at, such as `https://bield.example.ts.net/v1`, or at your Public URL if you set one. It has:

- `GET /v1/models` and `GET /v1/models/{model}`
- `POST /v1/chat/completions`, `/v1/completions` and `/v1/embeddings`, streamed or not
- `POST /v1/responses`, OpenAI's Responses API, which Codex uses
- `POST /v1/messages` and `/v1/messages/count_tokens`, Anthropic's Messages API, which Claude Code uses

Bield passes each request on in the API it came in and doesn't translate between them, so the runner has to have that API. [Codex and Claude Code](#codex-and-claude-code) says which do.

Make an [API token](cli.md#api-tokens) for each client. A viewer token is enough, since using a model changes nothing in the fleet:

```sh
bield tokens create my-editor --role viewer --days 90
```

Then use it as the API key of any OpenAI client:

```sh
curl https://bield.example.ts.net/v1/chat/completions \
  -H "Authorization: Bearer $BIELD_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"model": "llama3.2:3b", "messages": [{"role": "user", "content": "Hello"}]}'
```

```python
from openai import OpenAI

client = OpenAI(base_url="https://bield.example.ts.net/v1", api_key="bield_...")
reply = client.chat.completions.create(
    model="llama3.2:3b",
    messages=[{"role": "user", "content": "Hello"}],
)
print(reply.choices[0].message.content)
```

A POST to `/v1` needs one of Bield's API tokens. Being signed in to Tailscale isn't enough there, and another API's key is refused. A GET of `/v1/models` also works without a token, for anyone who can view Bield.

### Codex and Claude Code

Both can use a model on your machines through Bield. Pick a model that can call tools, and give it as long a context as its machine has room for. [Ollama](https://docs.ollama.com/integrations/claude-code) advises 64K tokens or more, which you set there with `OLLAMA_CONTEXT_LENGTH`.

For Codex, add a provider to `~/.codex/config.toml`, with the model's context length, and put the token in `BIELD_TOKEN`:

```toml
model = "qwen3-coder:30b"
model_provider = "bield"
model_context_window = 65536

[model_providers.bield]
name = "Bield"
base_url = "https://bield.example.ts.net/v1"
env_key = "BIELD_TOKEN"
wire_api = "responses"
```

For Claude Code, the address has no `/v1`, and the token goes in `ANTHROPIC_AUTH_TOKEN`:

```sh
export ANTHROPIC_BASE_URL=https://bield.example.ts.net
export ANTHROPIC_AUTH_TOKEN="$BIELD_TOKEN"
export ANTHROPIC_DEFAULT_OPUS_MODEL=qwen3-coder:30b
export ANTHROPIC_DEFAULT_SONNET_MODEL=qwen3-coder:30b
export ANTHROPIC_DEFAULT_HAIKU_MODEL=qwen3-coder:30b
export CLAUDE_CODE_MAX_CONTEXT_TOKENS=65536
export CLAUDE_CODE_DISABLE_1M_CONTEXT=1
claude
```

The last two tell Claude Code the model's context length. Without them it takes a model it doesn't know to have far more room, and sends more than fits.

The runner needs the API each tool uses. Ollama 0.14.0 and newer has both, and so do llama.cpp's server, vLLM, llama-swap, LocalAI, KoboldCpp, Docker Model Runner and LM Studio 0.4.1 and newer. With one that doesn't, Codex or Claude Code shows a 404 from the runner. Counting tokens is optional: some runners, such as Ollama, can't, and Claude Code then estimates them.

Bield keeps no state, so a request to the Responses API that continues an earlier one with `previous_response_id` can reach another machine, which doesn't know it. Codex sends the whole conversation each time. For other clients, pick the machine with `@`.

### Model names

A model goes by the name its runner gives it, such as `llama3.2:3b` for Ollama, and `GET /v1/models` lists every name. Each entry has a `bield` field with the machines that have it, the runner, whether it's loaded and its type.

When several machines have a model, Bield sends a request to one where it's loaded, then to the runner with the fewest requests under way. To pick the machine, add `@` and its name, as in `llama3.2:3b@desktop`. The machine's name is the one Bield shows, in any case.

If Bield can't reach the runner it picked, it tries another machine with the model once, as long as it hasn't sent the client anything yet. A model no machine has gets a 404 with `model_not_found`, and one Bield can't serve gets a 503 that says why, such as "set up SSH for desktop". Errors come in the shape OpenAI's clients expect, or Anthropic's under `/v1/messages`.

### What goes where

Bield sends the runner the request body as it came, with only `model` changed to the runner's own name for it. The runner gets no `Authorization` header, cookie or anything else of the client's but `Content-Type` and `Accept`, and for Anthropic's API `anthropic-version` and `anthropic-beta`. The client gets the runner's answer as it comes, and a stream is passed on chunk by chunk.

Bield doesn't log or keep prompts or replies. For each request, its log has who sent it, with which token, to which model and machine, and how it ended and how long it took.

## Limits

| Limit | What happens past it |
| --- | --- |
| 16 MiB a request body | 413 |
| 64 MiB of request bodies on their way to runners at once | 429, with `Retry-After: 5` |
| 32 requests under way to one runner | 429 once every runner with the model has 32 |
| 128 requests under way on Bield | 429 |
| 2 minutes to send the request body | 408 |
| 10 minutes with nothing from the runner | 504, or the stream ends |

A request body over 64 KiB is dropped from Bield's memory as soon as its runner has it, so it isn't sent to another machine if that runner then goes away.
