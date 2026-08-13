# microchat

A lightweight terminal chat client for open models served through
[Hugging Face Inference Providers](https://huggingface.co/docs/inference-providers).
One HF token gets you every provider (Groq, Together, Fireworks, DeepInfra,
Cerebras, Novita, …) with no markup, and microchat always shows you who's
cheapest before you spend a cent.

- **Model picker** — live list of popular open models, ranked by Hub trending,
  with per-provider pricing/context/latency; the cheapest provider is
  preselected, `→` expands the full provider list.
- **Streaming chat** with Claude-Code-style controls (`esc` to interrupt,
  double `ctrl+c` to quit, `ctrl+z` undo, `↑` recalls previous messages).
- **Saved sessions** — every conversation is autosaved; `microchat -c`
  resumes the latest, `microchat -r` opens a picker.
- **Cost tracking** — token counts and dollar cost per response and per
  session in the status bar (`~` marks estimates when a provider omits usage).
- **Themeable** — built-in `dark`, `light`, and `hf` themes plus user themes
  in the config file.
- **Web tools** — models can call `web_search` and `fetch_url` (OpenAI-style
  function calling) to answer with live information. Works out of the box via
  DuckDuckGo; add a [Tavily](https://tavily.com) key for reliable,
  LLM-optimized results. Toggle per session with `/tools`.
- **Filesystem tools** — models can call `read_file`, `list_dir`, and
  `write_file`, gated by Claude-Code-style permission prompts: allow once,
  allow a directory for the session, or deny.
- **Image input** — `/attach photo.png` sends an image with your next message
  to vision models (marked `🖼 vision` in the picker).
- Markdown-rendered replies, `ctrl+y` copy, `ctrl+e` export to markdown.
- Remembers the last model you picked and starts there next launch.

Works on macOS and Linux. Single static binary, no runtime deps.

## Install

```sh
go install github.com/M-McCallum/microchat@latest
# or from a checkout:
make install
```

## Setup

Just run `microchat` — on first launch it opens a token screen. Create a
fine-grained token with the **"Make calls to Inference Providers"** permission
at [huggingface.co/settings/tokens](https://huggingface.co/settings/tokens/new?ownUserPermissions=inference.serverless.write&tokenType=fineGrained),
paste it in, and microchat validates it and stores it in
`~/.config/microchat/token` (mode 0600). Re-run the screen anytime with
`/token`.

Alternatively, any of these are picked up automatically (highest priority
first): `HF_TOKEN` / `HUGGING_FACE_HUB_TOKEN` env vars, `token = "hf_..."` in
the config file, or an existing `hf` CLI login.

## Usage

```sh
microchat              # new session with your default model
microchat -c           # continue the most recent session
microchat -r           # pick a session to resume
microchat -m org/model # start with a specific model
```

### Keys

| Key | Action |
|---|---|
| `enter` | send |
| `alt+enter` / `ctrl+j` | newline (or end a line with `\`) |
| `esc` | interrupt stream / clear input / back |
| `ctrl+q` | quit immediately, from anywhere |
| `ctrl+c` ×2 | quit (single press clears/interrupts) |
| `ctrl+d` | quit (empty input) |
| `ctrl+z` | undo in input |
| `↑` on empty input | recall previous messages |
| `ctrl+p` | model & provider picker |
| `ctrl+r` | session picker |
| `ctrl+s` | settings (temperature, max tokens, system prompt) |
| `ctrl+y` | copy last response |
| `ctrl+e` | export conversation to markdown |
| `ctrl+n` | new session |
| `?` | help |

Slash commands: `/model` `/resume` `/settings` `/tools` `/attach` `/clear` `/copy` `/export` `/token` `/quit` `/help`

### Images

On a vision model (`🖼 vision` in the picker), stage images with
`/attach <path>` — quoted or drag-dropped paths work, png/jpg/gif/webp up to
10 MB. Staged files show above the input and go out with your next message
(`esc` on an empty input unstages them). Attachments are stored in the
session, so resumed conversations keep their images.

### Tools

When the session's provider supports function calling (the `✓ tools` column in
the picker; a `⚒` shows in the status bar when active), models can search the
web, read pages, and work with local files. Tool requests, results, and their
token costs all appear in the transcript and session totals.

Filesystem access always asks first: a prompt shows the exact path and offers
**allow once**, **allow this directory for the session**, or **deny** (`esc`).
Read and write grants are tracked separately and reset when the session
changes. Configure under `[tools]`:

```toml
[tools]
enabled = true       # master switch (default true)
tavily_key = ""      # use Tavily instead of DuckDuckGo for web_search
max_rounds = 5       # tool-call rounds per user message
filesystem = true    # expose read_file / list_dir / write_file
```

DuckDuckGo needs no key but occasionally rate-limits; Tavily's free tier
(~1000 searches/month) is the reliable option.

## Config

`~/.config/microchat/config.toml` (all keys optional):

```toml
theme = "dark"                 # dark | light | hf | a [themes.*] name below
default_model = "openai/gpt-oss-120b"  # used until you pick a model in-app
default_provider = "cheapest"  # or a provider name like "groq"

[params]
temperature = 0.7
max_tokens = 4096
system_prompt = ""

[keys]                         # rebind any action
copy_response = "ctrl+b"

[themes.solar]                 # custom theme; unset roles inherit from dark
accent = "#b58900"
user = "#268bd2"
assistant = "#859900"
# roles: accent user assistant text dim border status_bg status_fg error spinner glamour
```

Sessions are stored in `~/.local/share/microchat/sessions/`, the trending
cache in `~/.cache/microchat/`. XDG variables are respected on both platforms.
