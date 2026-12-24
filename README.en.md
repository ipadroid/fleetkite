# FleetKite

[简体中文](README.md) · **English**

**FleetKite** is a lightweight, cross-platform desktop workbench for SSH, SFTP, and agentless Linux fleet operations. It uses Go and Wails and keeps workspace data encrypted locally.

Open it for everyday SSH and file work. When the same job needs to run on several servers, use read-only inspection, broadcast a command, or author a declarative playbook and preview its changes with `--check --diff`. The desktop app and the single-file `fleetkite` CLI share the same execution engine. The read-only MCP service helps AI assistants write and validate playbooks offline.

![FleetKite desktop workbench tour showing all ten sidebar screens](website/public/images/docs/desktop-workbench.gif)

The screenshots and GIF show the Chinese desktop interface with demo data.

## Why FleetKite?

- **Local workspace.** The Wails desktop app runs without an account or mandatory cloud sync. Move encrypted workspace data between devices with a `.fkbackup` file.
- **From SSH to batch automation.** Import an OpenSSH config or Ansible inventory, inspect several hosts, and turn saved commands into a reusable playbook. Open a failed host's terminal directly from its audit details.
- **Agentless execution.** FleetKite uses OpenSSH, SFTP, and standard Linux tools. It supports multi-hop `ProxyJump` and strict host key verification.
- **One engine for desktop and CI.** Export a project from the desktop app and run it with the CLI on a jump host or in CI.
- **Offline help for playbook authors.** Use `fleetkite mcp`, `validate`, and `schema` to look up supported arguments and check playbooks without connecting to remote hosts.

## Core capabilities

### 1. SSH terminal and SFTP workbench

- Use local and SSH terminal tabs in horizontal or vertical split panes, mark tabs with environment colours, and switch between hosts, tabs, commands, and macros with `⌘/Ctrl+K`. Temporary connections work without adding a host to the inventory.
- View resource metrics, highlight keywords, search terminal output, and record sessions. Save parameterised commands, broadcast to several sessions, and configure prompt-based auto-responses or multi-step interaction macros.
- Upload and download files or directories on a separate SSH channel with drag and drop and resume support. Follow the terminal's current directory, edit text files up to 1 MiB, or transfer files with ZMODEM (`rz` and `sz`).
- Configure per-host SOCKS5, HTTP CONNECT, or HTTPS CONNECT proxies, port forwarding (`-L`, `-D`, `-R`), SSH agent forwarding, keepalives, and automatic reconnection.

![Split SSH terminals with environment colours and an SFTP directory panel](website/public/images/docs/terminal-sftp-split.webp)

### 2. Inventory, credentials, and inspection

- Import static Ansible YAML or INI inventories and OpenSSH configurations. The preview shows what will be imported, keeps existing entries with matching addresses and ports, and preserves the configured SSH ports.
- Store named SSH credentials, assign one to several hosts, test a credential against an associated host, and verify the SHA-256 fingerprint on first contact.
- Inspect up to 32 Linux hosts or run ad hoc commands. Security audit offers Quick (8), Standard (16, default) and Production (24, eight optional) presets. Customize a read-only plan, run it or schedule a fixed version from the same page, compare risks and export offline HTML. Hardening playbooks require separate review and execution.

![Demo hosts, groups, and the inventory import action](website/public/images/docs/host-inventory.webp)

![Read-only inspection results for two hosts](website/public/images/docs/read-only-inspection.webp)

### 3. Playbook editing, diff preview, and execution audit

- Switch between the visual task editor and YAML. Organise tasks into multiple files and reuse roles with their own tasks, variables, handlers, and templates. Use nested `block`, `rescue`, and `always` steps.
- Use 27 built-in plugins and three runtime include directives for commands, files, SFTP, services, packages, users, cron, HTTP probes, Git, and Docker or Podman. The engine supports fact gathering, rolling batches, compensation, handlers, async polling, privilege escalation, and CEL conditions.
- Preview changes with `--check --diff`. Review events per host, configuration diffs, and failure details in Execution Audit, or export a standalone HTML report.
- Schedule runs with a five-field cron expression, preview the next five triggers, configure desktop or webhook notifications, and export a Linux crontab entry.

![Playbook workbench with a task list, YAML switch, and Diff Preview](website/public/images/docs/playbook-workbench.webp)

![Execution Audit showing the configuration diff from a dry run](website/public/images/docs/execution-audit.webp)

### 4. CLI, AI assistance, sandboxed plugins, and team access

- **CLI.** Produce JSON summaries, JSONL histories, or HTML reports. Inspect the CLI schema, diagnose failures, and encrypt sensitive values with `fleetkite vault`.
- **MCP.** Seven read-only offline tools expose plugin parameters, playbook validation, draft templates, and execution diagnostics to AI assistants.
- **External plugins.** Use JavaScript with Goja or compiled Go/Wasm with WASI. SHA-256 content addressing, project lock files, optional Ed25519 signatures, and explicit local approval control which packages run and what they can access. Development builds isolate Goja in worker processes, limit concurrent invocations of both runtimes, and add health checks and interruption recovery to container replacements.
- **Go SDK and team web console.** Embed the Go SDK or use `fleetkite-web` for read-only review and controlled execution with `viewer` and `operator` access and a local audit log.

## Quick start

### Desktop workbench

Install Go 1.25+, Node.js 22+, and the Wails v2 CLI, then run these commands from the repository root.

```sh
bash scripts/build-desktop.sh
# Output: wails-app/build/bin/ (FleetKite.app on macOS)
```

1. Open **Assets → Hosts → More actions → Import host inventory** and select an OpenSSH config such as `~/.ssh/config`, or an Ansible inventory.
2. Select a host and run **Read-only inspection**, verifying its fingerprint on first contact. Open **Terminal** and double-click a host to start an SSH session.
3. Save regular commands in **Quick commands**. Select the ones you want to reuse and generate a playbook, or open **Playbook Workbench** to edit and preview it.

See [Getting started with the desktop workbench](USER_GUIDE.en.md#chapter-0-getting-started-with-the-desktop-workbench) for a walkthrough.

### Single-file CLI

The controller requires Go 1.25+. Managed Linux hosts need OpenSSH, SFTP for file transfers, and the tools used by the selected plugins such as `sudo`, `tar`, or `systemctl`.

Run these commands from the repository root.

```sh
go build -o ./fleetkite ./cmd

./fleetkite plugins list
./fleetkite plugins show shell

./fleetkite validate --config examples/ops-playbooks/01-system-inspection.yml --strict
./fleetkite inspect --config examples/ops-playbooks/01-system-inspection.yml

./fleetkite templates render facts --host 192.0.2.10 --user ops > facts.yml
./fleetkite run --config facts.yml --check --diff
./fleetkite run --config facts.yml --format json
```

Replace the sample address and user with your target's connection settings before running remotely. Verify the host key and add it to `~/.ssh/known_hosts` or the file set by `global.known_hosts_path`. FleetKite enables `strict_host_key_check` by default.

### AI-assisted playbook authoring

Use a stdio MCP client such as Claude Desktop or Cursor. Make `fleetkite` available on the MCP client process’s `PATH`, then add this configuration.

```json
{
  "mcpServers": {
    "fleetkite": {
      "command": "fleetkite",
      "args": ["mcp"]
    }
  }
}
```

Ask the assistant to look up the plugin parameters, draft an Nginx deployment playbook, and check it with `validate_playbook`. Review the result, then preview it from the desktop app or with `--check --diff`.

## How FleetKite differs from Ansible

FleetKite uses familiar concepts such as inventories, plays, roles, handlers, and facts, with its own syntax and execution engine.

| Topic | FleetKite |
| --- | --- |
| Tasks | Each task uses explicit `name`, `type`, and `args` fields. |
| Conditions | `when`, `assert.that`, `failed_when`, `changed_when`, and `until` use CEL. |
| Templates | `{{ var \| filter }}` uses FleetKite's built-in filters. The `template` plugin can also use `engine: gotmpl`. |
| Registered results | Result fields are available directly, such as `res.stdout` and `info.exists`. Loops also expose `.results`, `.changed`, and `.failed`. |
| Extensions | Use built-in plugins or sandboxed JavaScript and Wasm packages. Ansible Collections and Galaxy roles require adaptation. |

## CLI at a glance

| Command | Purpose |
| --- | --- |
| `fleetkite run` | Run a playbook with options including `--check`, `--diff`, `--limit`, `--tags`, and `--report-html`. |
| `fleetkite validate` | Check structure, host selectors, and known arguments offline. |
| `fleetkite inspect` | Preview target hosts, task order, dry-run support, and static warnings. |
| `fleetkite plugins` | List, describe, verify, install, lock, sign, approve, or revoke plugins. |
| `fleetkite schema` | Print machine-readable commands, defaults, exit codes, and task fields. |
| `fleetkite diagnose` | Explain failures from a JSON summary or JSONL history. |
| `fleetkite templates` | List or render offline read-only drafts such as `facts` and `file-stat`. |
| `fleetkite mcp` | Serve the offline MCP tools over stdio. |
| `fleetkite vault` | Encrypt or decrypt values using `FLEETKITE_VAULT_PASS`. |
| `fleetkite convert` | Parse a YAML or JSON playbook and print canonical JSON. |
| `fleetkite version`, `fleetkite help` | Show build information and CLI help. |

## Repository layout

| Path | Contents |
| --- | --- |
| `cmd/`, `internal/workflow/` | CLI, MCP, metadata, offline checks, and templates |
| `config/`, `executor/` | Playbook and inventory loading, execution, and reporting |
| `plugins/`, `pkg/` | Built-in plugins, external plugin runtimes, SSH, Vault, and expressions |
| `plugin-sdk/`, `sdk/` | Go/Wasm plugin SDK, embedding SDK, and web console |
| `wails-app/`, `website/` | Desktop application and product documentation site |
| `examples/`, `docs/` | Playbook and plugin examples, guides, and requirements |

## Further reading

- [Documentation index (Chinese)](docs/README.md) lists requirements, guides, design notes, and retrospectives.
- [English user guide](USER_GUIDE.en.md) covers desktop setup, playbook syntax, built-in and external plugins, the CLI, and MCP.
- [Operations playbook examples (Chinese)](examples/ops-playbooks/README.md)
- [External plugin authoring guide (Chinese)](docs/guides/PLUGIN_AUTHORING_GUIDE.md)
- [Go/Wasm plugin SDK (Chinese)](plugin-sdk/README.md)
- [Desktop app reference (Chinese)](wails-app/README.md)

## License

FleetKite's original source code is licensed under the [Apache License 2.0](LICENSE). Third-party components remain under their respective licenses; see [Third-party notices](THIRD_PARTY_NOTICES.md). This license does not grant rights to use the FleetKite name, logos, or other trademarks, except as permitted by Section 6 of the Apache License 2.0.
