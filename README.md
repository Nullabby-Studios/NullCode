# NullCode

A minimal terminal coding agent for the Nullabby model family. Speaks any
OpenAI-compatible chat API (llama.cpp llama-server, vLLM, LM Studio, Ollama
/v1) and uses a one-line glyph directive protocol — plus optional native
OpenAI tool calling for frontier models.

## Install

One line per platform — the scripts download the latest release and install
into your user PATH. Both take an optional version (`install.sh v0.2.0`,
`install.ps1 -Version v0.2.0`).

**Windows** (amd64) — runs `setup.exe`, installs into
`%LOCALAPPDATA%\Programs\NullCode`:

```powershell
irm https://raw.githubusercontent.com/Nullabby-Studios/NullCode/main/install.ps1 | iex
```

**macOS** (amd64/arm64) and **Linux** (amd64/arm64) — installs into
`~/.local/bin` (override with `PREFIX=... `):

```sh
curl -fsSL https://raw.githubusercontent.com/Nullabby-Studios/NullCode/main/install.sh | sh
```

Manual, no script: grab an asset from
[Releases](https://github.com/Nullabby-Studios/NullCode/releases) —
`NullCode-*-setup.msi` or `setup.exe` / `nullcode.exe` for Windows,
`nullcode-<os>-<arch>` elsewhere (`chmod +x`, put it on your PATH).

## Build

```powershell
.\build.ps1          # dist\nullcode.exe, dist\NullCode-0.1.0-setup.msi, setup.exe (+ linux/darwin, amd64/arm64)
```

CI builds on every push to `main` and cuts a new version when the commit is
verified (tests + all platform builds pass): the latest `vX.Y.Z` tag's patch
is bumped, the commit is tagged, and a release is published with the Windows
MSI/setup.exe and the macOS/Linux binaries. Tag `vX.Y.Z` yourself for a
chosen version.

The `.msi` is a standard per-user Windows installer (WiX v5): it installs
`nullcode.exe` into `%LOCALAPPDATA%\Programs\NullCode` and adds that folder to
your user PATH. Install by double-clicking or `msiexec /i
NullCode-0.1.0-setup.msi`; uninstall from "Installed apps" (note: uninstall
currently leaves the PATH entry behind — harmless, remove it manually if you
care). Requires `dotnet tool install --global wix --version 5.0.2` to build.

`setup.exe` also embeds `nullcode.exe` and installs the same way
(`setup.exe -uninstall` removes it).

## Run

```powershell
.\dist\nullcode.exe
```

`nullcode -version` prints the build version, and the welcome screen shows
it too (releases inject it at build time; local `.\build.ps1` builds derive
it from git).

- First launch walks you through provider token, URL and model (saved to
  `%APPDATA%\nullcode\config.json`); `/connect` adds another provider.
- `/model` opens a modal with every connected provider's models grouped under
  provider headers, with a search bar. Picking a model from another provider
  switches the endpoint.
- `/` opens the command palette (`/help`, `/functions`, `/tools`, `/init`,
  `/sessions`, `/theme`, …). `/import` discovers provider configs left by
  other coding agents (Codex, Claude Code, Gemini CLI, Aider, Goose, Crush,
  OpenCode, Zed …) and adds the endpoints — plus the model ids each harness
  had configured, shown and confirmed in the dialog — to NullCode. `/sandbox
  user@host[:port]` (or the guided dialog) routes `⟦exec⟧` to that machine
  over ssh — key, password, or agent auth — `/sandbox off` returns to local.
- `/context` sets the context window: presets (`auto`, 8k…1m) or a custom
  bar (`/context 200k`, `… 1m`; max 1,000,000 tokens). Mouse reporting is off
  by default so click-drag selects text natively (`/mouse` toggles it back
  on); `Ctrl+Y` or `/copy` yanks the last reply to the system clipboard.
- The agent acts through one-line directives (`⟦exec⟧`, `⟦write⟧`,
  `⟦patch⟧`, `⟦done⟧`, …) or native tool calls — switchable with `/tools`.
