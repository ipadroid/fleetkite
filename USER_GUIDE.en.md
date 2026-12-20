# FleetKite User Guide

[简体中文](USER_GUIDE.md) · **English**

Start with the desktop workbench to import hosts and set up your SSH workflow. The following chapters cover playbook execution, configuration and variables, all 27 built-in plugins and three include directives, external plugins, the CLI, and MCP.

## Contents

- [Chapter 0: Getting started with the desktop workbench](#chapter-0-getting-started-with-the-desktop-workbench)
  - [Step 1: Import an inventory](#step-1-import-an-inventory)
  - [Step 2: Manage SSH credentials centrally](#step-2-manage-ssh-credentials-centrally)
  - [Step 3: Inspect read-only and verify the first host key](#step-3-inspect-read-only-and-verify-the-first-host-key)
  - [Step 4: The daily terminal workflow](#step-4-the-daily-terminal-workflow)
  - [Step 5: Moving to batch operations](#step-5-moving-to-batch-operations)
  - [Back up a workspace, use the Vault, and export to CLI](#back-up-a-workspace-use-the-vault-and-export-to-cli)
  - [The same path on the command line](#the-same-path-on-the-command-line)
- [Chapter 1: Core concepts and execution order](#chapter-1-core-concepts-and-execution-order)
  - [The core objects and how they relate](#the-core-objects-and-how-they-relate)
  - [The end-to-end execution order](#the-end-to-end-execution-order)
  - [The pipeline for a single task](#the-pipeline-for-a-single-task)
  - [The differences that matter against Ansible](#the-differences-that-matter-against-ansible)
- [Chapter 2: Playbook structure and field reference](#chapter-2-playbook-structure-and-field-reference)
  - [Top-level fields](#top-level-fields)
  - [The global configuration](#the-global-configuration)
  - [The inventory](#the-inventory)
  - [Play fields](#play-fields)
  - [Role directories and path resolution](#role-directories-and-path-resolution)
  - [Task fields (tasks / handlers)](#task-fields-tasks--handlers)
- [Chapter 3: Variables, facts, templates, and expressions](#chapter-3-variables-facts-templates-and-expressions)
  - [Variable sources, scope and initialisation priority](#variable-sources-scope-and-initialisation-priority)
  - [Passing values across plays and referencing other hosts](#passing-values-across-plays-and-referencing-other-hosts)
  - [Built-in variables and the setup fact list](#built-in-variables-and-the-setup-fact-list)
  - [The register structure and how loops register](#the-register-structure-and-how-loops-register)
  - [Sensitive variables and the Vault](#sensitive-variables-and-the-vault)
  - [Template interpolation, the built-in filters and the gotmpl engine](#template-interpolation-the-built-in-filters-and-the-gotmpl-engine)
  - [CEL conditions and status overrides](#cel-conditions-and-status-overrides)
- [Chapter 4: Built-in plugins and orchestration directives](#chapter-4-built-in-plugins-and-orchestration-directives)
  - [Capability and behaviour at a glance](#capability-and-behaviour-at-a-glance)
  - [Plugin details](#plugin-details)
- [Chapter 5: External plugins](#chapter-5-external-plugins)
  - [The two ways to implement a plugin](#the-two-ways-to-implement-a-plugin)
  - [The packaging rules](#the-packaging-rules)
  - [The governance loop: install, lock, sign and approve](#the-governance-loop-install-lock-sign-and-approve)
  - [The permission list and the scope model](#the-permission-list-and-the-scope-model)
  - [Calling an external plugin from a playbook](#calling-an-external-plugin-from-a-playbook)
- [Chapter 6: CLI, MCP, and security practices](#chapter-6-cli-mcp-and-security-practices)
  - [Every subcommand](#every-subcommand)
  - [Exit codes and artifacts](#exit-codes-and-artifacts)
  - [The read-only AI / MCP service](#the-read-only-ai--mcp-service)
  - [Known host verification is enforced](#known-host-verification-is-enforced)
  - [The transfer boundaries](#the-transfer-boundaries)
  - [Credential protection and the Vault](#credential-protection-and-the-vault)
  - [The desktop app and the Go SDK](#the-desktop-app-and-the-go-sdk)

---

## Chapter 0: Getting started with the desktop workbench

Use FleetKite for daily SSH and SFTP work, then move the operations you repeat into quick commands and playbooks. The screenshots show the Chinese desktop interface with demo data.

### Step 1: Import an inventory

Go to Assets → Hosts → More actions → Import host inventory, and select or drop in your OpenSSH config file (such as `~/.ssh/config`) or a static Ansible YAML / INI inventory.

Tick the hosts you want in the preview and confirm. Existing records with the same address and port are kept; the import reuses the port given in the inventory, and 22 when none is given.

If you only need one machine for the moment, there is no need to store it: press `⌘/Ctrl+K` in the terminal and type `user@host[:port]` to connect directly. The in-memory credentials are wiped when the session closes.

![Four demo hosts and the Import host inventory action in the More actions menu](website/public/images/docs/host-inventory.webp)

### Step 2: Manage SSH credentials centrally

Save reusable usernames, passwords or local private key paths under Assets → SSH credentials. Passwords are encrypted in the local SQLite store, and you can pick an associated host while editing a credential to test the connection. Afterwards, select several hosts in the list and use "bulk associate credentials".

![A demo SSH key entry associated with two hosts](website/public/images/docs/ssh-credentials.webp)

### Step 3: Inspect read-only and verify the first host key

Select up to 32 Linux hosts and click "Read-only inspection".

When an unknown host key comes up, the interface shows its SHA-256 fingerprint. Check it against a trusted channel, then tick "trust" so the key is written to your `~/.ssh/known_hosts`. Choosing to skip leaves already-trusted hosts running, and the others show as connection failures in the results.

![First-contact SSH public key fingerprints for two demo hosts](website/public/images/docs/host-keys.webp)

Once the inspection finishes, you can see each machine's hostname, operating system, load and disk usage.

![Successful read-only inspection results, including system, load, and disk information for both hosts](website/public/images/docs/read-only-inspection.webp)

> [!NOTE]
> **Why the fingerprint matters**
>
> Verifying the fingerprint is the only step that confirms "the machine I reached is the machine I meant to reach". Skipping it means handing the host's identity entirely to the network path, which is why FleetKite enables `strict_host_key_check` by default and verifies jump hosts just as strictly.

### Step 4: The daily terminal workflow

Open the Terminal page to work:

- **Multi-tab and mixed split panes**: double-click a host in the group tree to open a tab, or mix a local terminal with SSH tabs; switch between left/right and top/bottom split panes in place, clone a session by double-clicking its tab, and right-click a session tab in the terminal tab bar to bind one of five environment colours (production red, staging orange, test blue, development green, ops purple).
- **Fast switching**: `⌘/Ctrl+K` switches between tabs, hosts, quick commands and interaction macros.
- **Non-blocking SFTP and ZMODEM**: open "SFTP files" in the right toolbar to manage remote directories; drag-and-drop uploads and downloads of large files or directories automatically use a separate SSH channel and support resuming, so the terminal stays responsive. Turn on "Follow CWD" to keep the panel in step with `cd`, double-click a plain text file (up to 1 MiB) to edit it inline and write it back with `⌘/Ctrl+S`, or use the terminal's native `rz` / `sz` (ZMODEM).
- **Awareness and safe troubleshooting**:
  - click the waveform icon in the status bar to expand the lightweight resource monitor, which samples CPU, memory, load, root-partition disk and NIC throughput every 5 seconds over a separate short-lived read-only session and never writes commands into your interactive PTY;
  - the appearance drawer turns on live keyword highlighting (`ERROR/FATAL`, `WARN`, `IPv4`, `HTTP 4xx/5xx`), heartbeat keepalive with auto-reconnect, and ANSI-stripped session recording;
  - to get through a bastion host, answer a jump-host prompt or run `sudo` automatically, configure multi-step interaction macros (Send-Expect) or auto-responses in the "Quick commands" drawer (auto-responses only fire while the remote side sits silently on a prompt, so rolling output cannot trigger them); configure SOCKS5 / HTTP / HTTPS proxies and persistent port forwarding (`-L` / `-D` / `-R`) per host.

![The quick launcher lists the local terminal, open tabs, hosts, and quick commands](website/public/images/docs/quick-launcher.webp)

![SSH split panes, environment colours, and the SFTP directory panel](website/public/images/docs/terminal-sftp-split.webp)

![The SFTP editor opens service.yml and saves it back to the remote host](website/public/images/docs/sftp-editor.webp)

### Step 5: Moving to batch operations

When the same investigation or deployment has to run on many machines, upgrade in four steps:

#### 1. Broadcast to several hosts

Click "Broadcast" in the terminal footer and select two or more connected sessions to send the same command to all of them.

#### 2. Turn quick commands into playbooks

Save the commands you repeat in the quick-command library (global, group and host scopes, with `{{param:default|a|b}}` placeholders), then tick one or more of them to generate a playbook draft in one click.

#### 3. Author visually and preview the diff

Open the playbook workbench and edit steps in the table and task drawer, or switch to the YAML source view at any time, or let an AI assistant generate and validate it offline through the [MCP service](#the-read-only-ai--mcp-service).

Click "Diff preview" in the top right to confirm the real changes with `--check --diff`, then click "Run now". The run dialog can add and skip tags; a tag can only be selected on one side.

**Development build · Editing playbooks safely**

Renaming a task in a flat playbook keeps top-level roles and handlers in place. The editor switches to YAML for values that could change during conversion, such as `0123`, `22.0` or integers outside JavaScript’s safe range. Edit the original source there. Quote a value only when it should be a string.

Saving checks built-in arguments and task controls offline. For example, a stopped container needs no image, and a standalone systemd daemon reload needs no unit name. HTTP accepts a list such as `[200, 204]`. For `get_url.headers`, enter a single header as text or use braces for a mapping. A task file saved through the project drawer records the selected external plugin version in the project lock. Approval remains separate. Templates and host-dependent checks still run at execution time.

When choosing a different version before the first save, check both version numbers and the first eight characters of each SHA-256 digest in the confirmation dialog. Cancel to keep your current version and draft. Filling an example into an existing draft also asks for confirmation before replacing matching fields.

**Development build · Run condition**. Edit `when` directly in the task or block form. In the main playbook and task file lists, click the `when` badge to open the editor. Reference variables directly in CEL without `{{ }}`. For example, enter `fleetkite_os_family == 'RedHat'` to run only on the Red Hat family. Leave the field empty to remove the condition. Existing booleans and nested lists keep their types when you edit other fields.

Saving checks the CEL syntax of `when`, `failed_when`, `changed_when` and `until`. A single `=` in a comparison blocks the save and points to the line and column inside the expression. Use `==` for equality. Variable availability and the result of each condition are determined at runtime.

**Playbook workspace**

Search playbooks and roles at the top of each list. Pin a project to keep it first. The buttons under each project duplicate, run, edit or delete it. A copy keeps the saved configuration, private tasks, roles, bundled files and plugin pins. It starts without schedules, webhooks or execution history.

The line on each card shows the last run. Green means success, red means failure or interruption, blue means queued or running, and gray means no runs. Use the pencil on the card to rename the project. Choose **More → Automation** to create or edit schedules and manage the webhook. If no schedule exists, the clock opens the creation form. A blue clock takes you to Scheduled Tasks and highlights all schedules for the project, including paused ones.

**Playbook preflight**. Open the status beside the last run or choose **More → Playbook preflight** after saving your drafts. The offline report checks target matches, task arguments, statically referenced roles and task files, plugin pins and approvals. The report groups errors, warnings and deferred checks. Use the file, task and field paths to locate invalid conditions. Review warnings such as privilege escalation and removal. Dynamic references and templated plugin arguments need runtime checks. Preflight does not contact hosts, verify logins or predict remote changes.

**Development build · Security audit**. Built-in audits skip disabled checks. Reports keep confirmed findings and show how many applicable checks finished on each host. A host needs at least one applicable check and all such checks must finish for it to receive a score. If one of eight checks times out, the report shows 7/8 and a dash (`—`) for the score. The average includes only scored hosts and shows their count. Historical reports keep their original scores. Listening on all interfaces does not establish internet reachability. An SSH log sample may cover less than 24 hours. A log read error does not count as zero failures.

**Development build · Start an audit**

1. Open **Security audit → Start audit**. The default **Standard audit** has 16 checks. Choose **Quick audit** for eight daily checks. Both use the workspace switches, thresholds and allowed ports. Standard adds file permissions, account policy, OS lifecycle, time synchronization, mandatory access control, audit logging, filesystem health and reboot status.
2. Select up to 32 Linux hosts individually, by group or across the inventory. Click **Start audit** and review the plan and hosts. Verify the SSH fingerprint on first connection. Read-only checks never apply remediation. The page shows the current step, elapsed time and completed host count. The report opens when the audit finishes.
3. To repeat the audit, choose **Schedule**. The same task dialog used in Scheduled Tasks opens on this page with the selected scope and fixed version. Set the timing and notifications, then save to return to the audit page. Group membership and the full inventory are resolved at each scheduled run.
4. Open **Reports** to review risks, incomplete checks and redacted evidence, or export offline HTML. Reports compare runs of the same plan by asset and check ID. Only an explicit pass resolves a risk. Version and coverage changes appear separately.

**Customize a plan**

Open **Plans** and choose **Customize** beside a preset. Toggle checks directly, expand a row to change its parameters or edit YAML. Choose **Save draft only** for a single-host trial. **Save and use** creates a fixed version locally and returns to host selection. Execution requires confirmation. Draft edits leave existing schedules unchanged. To roll back, select an earlier version in the scheduled task.

To check Nginx, install and approve `examples/plugins/service-status` in Plugin Manager. Add a service check and select its exact version. Saving validates IDs, conditions, arguments, pins and permissions offline, including disabled checks. External plugins can request only `facts.read` and `service.status`. Missing versions, digest mismatches and revoked approvals block execution. Security audits accept read-only plans. Run general projects in the playbook workbench.

**Production audit** (24 checks) adds eight checks to the standard plan. All eight start disabled. Review the permitted target before enabling a check. Set `audit.enabled` explicitly in YAML. Use `when` to scope assets. Each check and target pair can be enabled once per plan. Failed reads remain incomplete. Existing plans, schedules and external plugin permissions stay unchanged.

| Check | Configuration |
| --- | --- |
| Certificate expiry · `certificate_expiry` | Set `target` to an absolute path to a local PEM certificate (.pem or .crt). Only the expiry date is checked. The warning window (`limit`) is 1–3650 days, default 30. |
| Container policy · `container_policy` | Use `docker:NAME` or `podman:NAME`. Checks local running, privileged, health, host network and PID settings. Reports omit environment variables. |
| Critical service · `critical_services` | Select a specific `.service` unit. Set `expected` to `active` or `inactive`. |
| Backup freshness · `backup_freshness` | Specify an absolute directory path. Checks the latest modification time of nonempty regular files directly under it. Set `limit` to 1–87600 hours, default 24. Verify recoverability separately. |
| Kernel policy · `kernel_policy` | Select one parameter in the form. Quote its numeric `expected` value in YAML, for example `"1"`. |
| Startup drift · `startup_drift` | Takes a digest of enabled systemd service and timer names. Omit `target`. |
| Log anomalies · `log_anomalies` | Select a non-SSH service unit. Counts errors and higher-priority events over 1–1440 minutes (`limit`, default 60). |
| SSH authorization drift · `ssh_authorization_drift` | Specify an absolute path ending in `/authorized_keys`. The host computes a digest of the public key fingerprint set. Reports omit key text and comments. |

For startup and SSH authorization drift, omit `expected` on the first trial. Review the reference digest in the report evidence, verify the baseline independently, then copy its 64 lowercase hexadecimal characters into `expected` and rerun. The check remains incomplete until confirmation. Use separate scopes for assets with different baselines.

System resources, time synchronization, filesystem health, reboot hints, critical services, backup freshness and log anomalies contribute to Health. The other checks contribute to Security. High CPU alone is advisory. Each dimension shows a dash when no check applies or a check is incomplete. The combined score deducts each applicable finding once and is withheld if any check is incomplete. Past reports retain their scores.

Update checks use local metadata without refreshing repositories. Missing timestamps or metadata older than seven days leave the check incomplete. Offline lifecycle data covers [Ubuntu standard security maintenance](https://ubuntu.com/about/release-cycle) and [Rocky Linux major releases](https://docs.rockylinux.org/releases/). The 2026-12-20 snapshot is valid through 2027-06-30. Unknown versions, expired data and uncertain end dates leave support status unconfirmed.

For `args.check: system_health`, the defaults for `disk_medium_percent` and `disk_high_percent` are 80 and 90. The defaults for `mem_medium_percent` and `mem_high_percent` are 85 and 95. Use integers from 1 to 100 with medium below high. At the defaults, 84% disk usage is a medium risk.

Each check needs a unique `audit.id`. The execution condition `when` can read only `host.id`, `host.name`, `host.ip`, `host.port` and `host.user`. For external checks, `audit.pass_when` can read only the plugin’s returned data as `result`. Both conditions use boolean CEL expressions without templates. For `args.unit: nginx.service`, the condition `result.exists && result.activeState == 'active'` records a stopped or missing service at `audit.severity`. A failed query or missing required result field leaves the check incomplete. The report keeps confirmed risks and withholds the host score.

**Development build · Version changes and edit conflicts**. Before switching an existing plugin version or upgrading multiple projects, review the affected tasks, added permissions and approval status. A known argument incompatibility blocks the switch for that project. Approvals do not carry over to a different digest. When saving a playbook, task file or role file, review any changes to the original content and keep a copy of edits you need before reloading.

In Plugin Manager, check the version and the first 12 characters of the SHA-256 digest before switching versions, revoking approval, unlinking a project, or uninstalling a package. Unlinking leaves task files unchanged. Remove or replace references before the next run.

Switching to the terminal keeps your draft open. If you open a different project from the terminal or leave the editor for another page, choose Cancel or press Esc to keep unsaved changes. Deleting a host group or an unused SSH credential also requires confirmation.

![The playbook workbench shows the task list and the switch to YAML](website/public/images/docs/playbook-workbench.webp)

![The diff preview dialog with Check Mode and Diff Mode enabled and the target limited to staging](website/public/images/docs/diff-preview.webp)

#### 4. Review the audit and jump straight to a terminal

Every playbook and ad-hoc command lands in the execution audit, with filtering by project and status, per-host events, change diffs and an offline HTML report. If a host failed, click it in the audit's host progress to open its SSH terminal.

![The Changes tab in the execution audit shows the configuration change predicted by the preview](website/public/images/docs/execution-audit.webp)

### Back up a workspace, use the Vault, and export to CLI

- **Workspace backup.** In System Settings → Data and Storage, export an encrypted `.fkbackup` with the database, encryption keys, quick commands, macros, project assets, roles, audit history, recordings, installed plugins, and approvals. Restore it on another device and switch workspaces. SSH private keys and `known_hosts` stay with the machine that manages them.
- **Vault.** In Global Configuration → FleetKite Vault, set the workspace passphrase and generate a `$FLEETKITEVAULT$...` value that the CLI can also read.
- **CLI export.** In the playbook details, use More actions → Export CLI Configuration to package the playbook, its effective inventory, roles, and local dependencies. Unzip the package and run it with the single-file CLI.

### The same path on the command line

The same playbooks run directly from the shell:

```sh
# build the single-file CLI
go build -o ./fleetkite ./cmd

# list the built-in plugins and the full parameters of one of them
./fleetkite plugins list
./fleetkite plugins show shell

# validate syntax, host matching and arguments offline (no SSH connection)
./fleetkite validate --config examples/ops-playbooks/01-system-inspection.yml --strict

# preview the changes and their diff (dry run) before running for real
./fleetkite run --config facts.yml --check --diff
./fleetkite run --config facts.yml --format json
```

> [!WARNING]
> **Before running a remote playbook**
>
> Make sure the `strict_host_key_check: true` that is on by default can match the target host's key fingerprint from `~/.ssh/known_hosts` (or `global.known_hosts_path`). If the playbook does not connect to a remote host for now, set `connection: local` on the play or turn `gather_facts` off.

---

## Chapter 1: Core concepts and execution order

A FleetKite playbook is organised around six core layers. Once these six objects are clear, what remains is field-level detail.

### The core objects and how they relate

```mermaid
flowchart LR
  Inventory["Inventory"] --> Playbook["Playbook"]
  Playbook --> Play["Play"]
  Play --> Role["Optional roles"]
  Play --> Tasks["Tasks"]
  Role --> Tasks
  Tasks -->|"Changed and notifies"| Handlers["Handlers"]
  Tasks -->|"Successful and defines compensate"| Compensation["Compensation stack"]
```

- **Inventory / Servers**: the addresses, SSH port, account, authentication, jump hosts, group membership and host/group variables of the managed machines; static inventories, `group_vars/`, `host_vars/` and external dynamic inventory scripts are all supported.
- **Playbook**: a YAML or JSON file with the global run settings (`concurrency`, `global`), top-level variables (`vars`), the inventory, and an ordered list of `plays`. If `plays` is omitted and `tasks` / `roles` / `handlers` are written at the top level, the loader wraps them into a single play named `Default Play` targeting `all`.
- **Play**: maps a set of roles and tasks onto a subset of hosts (`hosts`), and controls that stage's batch rolling strategy (`serial`), local connection mode (`connection`), whether host facts are gathered automatically (`gather_facts`) and the stage's variables (`vars`).
- **Roles**: reusable directory-based units (`roles/<name>/`) holding `tasks/`, `handlers/`, `vars/`, `templates/` and other assets. A role is loaded statically from a play's `roles:` list, or called at run time as a task through `include_role`.
- **Tasks**: the smallest unit of execution. The `type` selects a built-in plugin, an external plugin (`publisher/name`) or a run-time include directive (`include_tasks` / `include_vars` / `include_role`); or the task is a structured block made of `block` / `rescue` / `always`.
- **Handlers**: named tasks declared under `handlers:`. One is activated only when a task in the same play ended as `changed` and named it in `notify`, and the whole set runs once the play's tasks have all succeeded.
- **VariableStore**: the run-time key/value store isolated per `(Play, Host)`, holding global, inventory, play and command line variables, facts, `register` results and `set_fact` values.

### The end-to-end execution order

A run started from the command line or the SDK executes in exactly these steps.

#### 1. Configuration loading and static expansion

- The playbook is read; external dynamic inventory scripts are executed and their hosts and groups merged; `group_vars/` and `host_vars/` next to the playbook are loaded.
- IP bracket ranges in `servers` and hyphen ranges and nested subgroups in `inventory` are expanded.
- If the playbook contains `plays` they are used as they are; if it uses top-level `tasks` / `roles` / `handlers`, a `Default Play` is generated (`hosts: all`, inheriting the top-level `gather_facts`).
- Each play's static `roles` list is resolved: every role's `vars/main.yml` is merged into the global `vars` in declaration order, and the role's `tasks` and `handlers` are **prepended to the play's own `tasks` / `handlers`**.
- The project's `plugins.lock.json` and the local `trust.json` are checked; when a task references an external plugin, the fingerprint and the approval are enforced.

#### 2. Plays advance one after another

- The plays in a playbook run strictly **serially, in list order** (all batches of `Play 1` complete before `Play 2` starts).
- Before each play starts, the executor takes a read-only snapshot of the global `hostvars` left by the previous stage and of the locally cached facts.
- `play.hosts` is intersected with the target limit given on the command line or in the desktop app. The full inventory remains available for `delegate_to` and `hostvars`. Separate IPv6 addresses from other selectors with commas. If no play in the whole playbook matches a host, the CLI returns `3` (`no_targets`).

#### 3. `serial` batching and concurrency inside a play

- With `serial` set (an integer, a percentage or a list of progressive batch sizes), the target hosts advance in batches. **The breaker rule**: when any host in a batch fails or is unreachable, that batch is settled and the remaining batches are marked as aborted. Failed, unreachable and breaker-skipped hosts are removed from the targets of later plays, while healthy targets carry on.
- Hosts in a batch run concurrently, bounded by the top-level `concurrency` or the CLI `--concurrency` (default `5`). When a play contains `run_once` or dynamic task/role includes, the hosts in a batch advance in step with the top-level tasks.

#### 4. What one host does inside one play

- A fresh `VariableStore` is created for the host, and static variables, facts left by earlier plays, `play.vars`, command line variables, the built-in connection variables and the `hostvars` snapshot are injected by priority.
- **Gathering facts (`gather_facts`)**: when `play.gather_facts` is `true` (on by default) and the task was not excluded by `--skip-tags always`, a read-only `setup` runs automatically before any role task or play task (it also runs in `--check` mode and under `connection: local`).
- **Tasks run in order**: the prepended role tasks first, then the play's own `tasks`. An `include_tasks` / `include_vars` / `include_role` reads its file at that point in the run and expands in place.
- **Handlers fire**: only when every task of that host in the play (including `block/rescue/always`) ended successfully does the executor walk the play's `handlers` in definition order (including handlers added dynamically by `include_role`), checking the notified flags; a notified handler that does not match `--skip-tags` runs **at most once**.
- **Failure rollback `compensate`**: if the host ultimately failed in the play, and the failure was not an external cancellation (`Ctrl+C`) or a `--check` dry run, the executor runs the `compensate` actions registered by the tasks that succeeded earlier, in **LIFO order** (the last one completed compensates first).

### The pipeline for a single task

Every task goes through the same fixed sequence of control fields:

1. **Tag selection (`tags` / `--tags` / `--skip-tags`)** decides whether the task (or block) runs at all; the tags of a parent `block`, `include_tasks` or `include_role` are inherited by their children.
2. **Loop expansion (`loop`) and condition evaluation (`when`)**:
   - an ordinary non-looping task evaluates `when` first; when it is false the task is skipped and any existing `register` value is kept.
   - with a `loop`, the collection is resolved into a list of items first, then each iteration has `item` (and optionally `index` / `value` from `loop_control.indexed_items`) injected before `when` is evaluated for that iteration; the previous `item`, `index` and `value` bindings are restored when the loop finishes or exits early. Dictionaries are ordered by key.
3. **`run_once`** picks, in target order, the first host that still takes part in the task and evaluates `when` and `loop` with that host's variables. The other hosts in the batch wait and receive the registered result and any facts the task wrote. If the first host's condition is false, the whole batch skips the task; a declared `register` is marked `skipped: true` in the shared result. An unignored failure is passed on to the other hosts in the batch.
4. **Connection and routing resolution**: `task.connection` → `play.connection` → `server.connection` → the default `ssh` decides between SSH and a local `local` run on the controller; with `delegate_to`, the target host is looked up in the inventory and its `ip` / `user` and SSH connection are used temporarily.
5. **Argument templating and redaction** expands the templates in `args` and registers the sensitive fields for log redaction.
6. **Privilege escalation (`become`)** is applied from the task or inherited configuration, wrapping the rendered command. Enabling it on a `connection: local` task is an error.
7. **Plugin execution, retries and async**:
   - with `async > 0` a detached `nohup setsid` job is started on the remote host; `poll == 0` returns `fleetkite_job_id` immediately, `poll > 0` polls until the job finishes or times out.
   - with `until`, the task is retried according to `retries` (default `3`) and `delay` (default 5 seconds), and the condition reads the result fields of the current attempt. Without a `register`, `result` is bound only inside that condition.
   - every synchronous action uses the task's `timeout`, the default task timeout given at startup, or the inherited connection/task default. Delegation and async combine with `loop`: each item evaluates its condition before it runs.
   - in `--check` mode, plugins that can be predicted safely perform a read-only comparison and return `ok` / `changed` without touching the target; plugins that cannot, and async tasks, are skipped (`status: skipped`).
8. **Result registration and status override**:
   - the returned `status`, `msg` and plugin `Data` are flattened into the `register` variable.
   - if the task was not skipped, did not fail and was not a dry run, its `compensate` closure is pushed onto the play's compensation stack for that host.
   - if `failed_when` / `changed_when` are defined, `result.*` and `result_<field>` are injected into the context, the expression is evaluated again, and the `register` variable is **refreshed** so it holds the final state.
9. **Notifications and error handling**:
   - a handler name is recorded only when the final status is `changed` and the task succeeded.
   - a failure with `ignore_errors: true` is logged as a warning and the run continues; otherwise the error is returned upwards, which triggers an outer block's `rescue` / `always` or the play-level `compensate` rollback.

### The differences that matter against Ansible

| Dimension | Common Ansible usage | What FleetKite actually does |
| --- | --- | --- |
| **Task shape** | `shell: echo hi` or `ansible.builtin.file:` | `name`, `type` and `args` are all required |
| **Condition language** | Jinja2 (`ansible_os_family == 'Debian'`, `res is failed`) | **CEL expressions** (`fleetkite_os_family == 'Debian'`, `res.status == 'failed'`) |
| **Template syntax** | Full Jinja2 with `{% if %}` and many Python filters | Only `{{ var \| filter }}` interpolation with a limited filter set (no `{% if %}`); for conditionals or loops use the `template` plugin with `engine: gotmpl` |
| **Result objects** | `stat` returns `res.stat.exists`; `loop` returns `res.results[]` | Every field is flattened (`res.exists`, `res.rc`). Loops also provide `res.results`, and the top level keeps the fields of the last execution |
| **Local execution** | `delegate_to: localhost` / `local_action` | Set `connection: local` on the play or the task; the target need not exist in the inventory |
| **Extension mechanism** | Python modules and Galaxy Collections | 27 built-in plugins plus sandboxed **JavaScript plugins (Goja)** and **Go-compiled Wasm plugins (WASI)** |

---

## Chapter 2: Playbook structure and field reference

FleetKite supports playbooks in YAML and JSON, and offers three top-level shapes:

1. **The standard multi-play playbook (recommended)**: a top-level mapping with `servers` / `inventory`, `global`, `vars` and `plays[]`.
2. **The flat single-stage form**: `roles`, `tasks` and `handlers` written at the top level (with `plays` omitted); the engine assembles them into one play named `Default Play` targeting `all`.
3. **A bare list of plays**: a top-level YAML list of `- name: ... / hosts: ... / tasks: ...` entries (used with an inventory, a default target, or `connection: local`).

### Top-level fields

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `concurrency` | `integer` | `5` | The upper bound on hosts running at the same time inside a batch; a value `<= 0` falls back to `5`. The CLI's `--concurrency` overrides it |
| `gather_facts` | `boolean` | `true` | Only used by the flat form (no `plays`), passed through to the generated `Default Play` |
| `global` | `object` | `{}` | Global defaults for connections, SSH security, escalation, logging, transfer safety, inventory scripts and redaction |
| `vars` | `object` | `{}` | Playbook-level variables (overridden by higher-priority sources such as `inventory`, `play.vars` and the CLI's `-e`) |
| `servers` | `array` | `[]` | The host list, with IP bracket ranges expanded (such as `192.0.2.[1-10]`) |
| `inventory` | `object` | `{}` | Groups of hosts (`group -> { hosts, vars }`); the `all` group sets defaults for every host |
| `roles` | `array<string>` | `[]` | The roles loaded by the default play in the flat form (with `plays`, put them in each `play.roles`) |
| `tasks` | `array<Task>` | `[]` | The main task list in the flat form |
| `handlers` | `array<Task>` | `[]` | The handler list in the flat form |
| `plays` | `array<Play>` | `[]` | The ordered list of plays |

```yaml
concurrency: 5
global:
  default_user: ops
  default_key_path: ~/.ssh/id_ed25519
  known_hosts_path: ~/.ssh/known_hosts
  strict_host_key_check: true

vars:
  app_env: prod

inventory:
  web:
    hosts:
      - 192.0.2.10-12
    vars:
      http_port: 8080

plays:
  - name: Deploy the application
    hosts: web
    serial: 1
    gather_facts: true
    roles:
      - common
    tasks:
      - name: Print the host's system information
        type: debug
        args:
          msg: "Deploying to {{ ip }} ({{ fleetkite_os_family }})"
```

### The `global` configuration

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `default_port` | `integer` | `22` | The default SSH port (`1–65535`) |
| `default_user` | `string` | `root` | The default SSH user |
| `default_password` | `string` | `""` | The default SSH password (accepts a Vault `$FLEETKITEVAULT$...` value) |
| `default_key_path` | `string` | `""` | The default private key path |
| `default_key_passphrase` | `string` | `""` | The default key passphrase (accepts a Vault value) |
| `default_root_password` | `string` | `""` | The default escalation password (also the fallback for `become_password`; accepts Vault) |
| `use_ssh_agent` | `boolean` | `false` | Whether to sign with the local `SSH_AUTH_SOCK` agent |
| `proxy_jump` | `array` | `[]` | The global jump-host chain (up to **8 hops**). Each entry is a `"user@host:port"` string or an object with `{ host, port, user, password, key_path, key_passphrase, use_ssh_agent, known_hosts_path }` |
| `strict_host_key_check` | `boolean` | `true` | Whether to verify the key fingerprints of the target and the jump hosts strictly |
| `known_hosts_path` | `string` | `~/.ssh/known_hosts` | The path to the `known_hosts` file |
| `become` | `boolean` | `false` | Whether escalation is on by default |
| `become_method` | `string` | `sudo` | The escalation method: `sudo` or `su` |
| `become_user` | `string` | `root` | The account to escalate to |
| `become_password` | `string` | `""` | The escalation password (accepts Vault; falls back to `default_root_password` / `server.root_password` when `sudo` has none) |
| `log_file` | `string` | `""` | The path of the persistent log file (rotated and compressed by default) |
| `log_level` | `string` | `info` | The log level: `debug`, `info`, `warn`, `error` |
| `max_log_size` | `integer` | `100` | The maximum size of one log file in MB |
| `max_log_files` | `integer` | `10` | How many historical log files to keep |
| `transfer_security` | `object` | see below | Limits on file transfers and external plugin directories |
| `inventory_script` | `object` | see below | Limits on dynamic inventory scripts |
| `connection_pool` | `object` | see below | SSH connection pool settings |
| `sensitive` | `object` | `{}` | Extra redaction rules: `keywords` (exact key names) and `patterns` (substring matches) |

`transfer_security` holds `allow_path_traversal` (`false`), `require_absolute` (`true`), `max_file_size` (default `104857600`, that is 100 MiB) and `allowed_directories` (the remote paths that may be written to or downloaded from).

`inventory_script` holds `timeout` (seconds, default `30`), `max_output_size` (bytes, default 1 MiB), `allow_subdirs` (`false`), `allowed_dirs` (the directories a script may live in) and `require_executable`.

`connection_pool` holds `max_idle_time` (default `"5m"`), `max_pool_size` (default `100`) and `cleanup_interval` (default `"1m"`).

### The inventory

> [!WARNING]
> **Development build host-configuration migration notes**
>
> - Set `global.default_port`, `servers[].port` and connection variables `port` or `default_port` in `inventory`, `group_vars` and `host_vars` to integers from 1 to 65535. Omit the port to inherit it, with 22 as the final default. Quoted ports and 0 are invalid.
> - Use unquoted `true` or `false` for connection flags. Use a string for `plays[].hosts`, a string list for `servers[].groups` and a list for each inventory group's `hosts`.
> - A `servers[].ip` pattern can contain up to 5 bracket ranges and expand to at most 1000 addresses. Each hyphenated IPv4 range in `inventory` can cover up to 65536 addresses. Use ascending ranges and omit leading zeros in IPv4 octets. Invalid or oversized ranges stop loading.
>
> After updating your configuration, run `fleetkite validate --config playbook.yml` to verify it offline.
>
> ```yaml
> global:
>   default_port: 2222
>   strict_host_key_check: true
> servers:
>   - ip: "192.0.2.[1-3]"
>     groups: [web]
> plays:
>   - hosts: web
>     gather_facts: false
>     tasks:
>       - type: debug
>         args: {msg: "{{ ip }}"}
> ```

#### `servers[]` fields

| Field | Type | Description |
| --- | --- | --- |
| `ip` | `string` | The target IP or hostname; bracket ranges such as `192.0.2.[1-5]` are expanded (up to 1000 addresses per pattern in development builds) |
| `port` | `integer` | Overrides the global default port |
| `user` | `string` | Overrides the global default user |
| `password` | `string` | Overrides the login password (accepts Vault) |
| `key_path` | `string` | Overrides the private key path |
| `key_passphrase` | `string` | Overrides the key passphrase (accepts Vault) |
| `root_password` | `string` | Overrides the escalation password (accepts Vault) |
| `use_ssh_agent` | `boolean` | Overrides whether the SSH agent is used |
| `proxy_jump` | `array` / `null` | Overrides the global jump hosts; setting it to `[]` explicitly disables the inherited chain |
| `connection` | `string` | The default connection for this host: `ssh` (default) or `local` |
| `explicit_ssh_auth` | `boolean` | Forbids falling back to the inherited global credentials |
| `groups` | `array<string>` | The groups this host belongs to |
| `vars` | `object` | Inline variables for this host |

#### The `inventory` group format

```yaml
inventory:
  all:
    vars:
      env_name: staging
  web:
    hosts:
      - 192.0.2.10                          # a single IP or hostname
      - 192.0.2.20-25                       # a shorthand range on one subnet
      - 192.0.2.30-192.0.2.32               # a full start-to-end range
      - "192.0.2.40":                       # inline variables for one host
          user: deploy
          http_port: 9000
    vars:
      role: web-node
  prod:
    hosts:
      - web                                 # another group (expanded, with cycle detection)
```

Alongside `inventory`, the connection keys can also be set through group variables or `host_vars`: `user` / `default_user`, `port` / `default_port`, `password` / `default_password`, `key_path` / `default_key_path`, `key_passphrase` / `default_key_passphrase`, `root_password` / `default_root_password`, `connection` and `use_ssh_agent`.

#### `group_vars/` and `host_vars/`

If `group_vars/` and `host_vars/` exist next to the playbook (or under `--base-dir`), FleetKite loads the matching YAML or JSON files automatically, reading `<name>.yml` → `<name>.yaml` → `<name>.json` in that order; several variable files with the same name in one directory are also supported:

- `group_vars/all.yml` applies to every host;
- `group_vars/<group_name>.yml` applies to the members of that group;
- `host_vars/<ip>.yml` (or the asset name) applies to that host.

When a host belongs to several groups that define the same variable, the group that sorts later alphabetically wins, and `validate` / `inspect` report the conflict in their `warnings`.

#### Dynamic inventory scripts (`inventory_script`)

When `global.inventory_script.allowed_dirs` enables it and a script is configured, FleetKite can run a local inventory script (a Python or shell script printing JSON), bounded by `timeout` (30 s by default) and `max_output_size` (1 MiB by default).

#### The host selector syntax

A play's `hosts` and the CLI's `--limit` share one selector language:

- everything: `all` or `*`
- union (comma or colon separated): `web,db` or `web:192.0.2.10`
- intersection (`&`): `prod:&web` (hosts in both `prod` and `web`)
- exclusion (`!`): `all:!canary`, `web:!192.0.2.12`
- wildcards and exact ports: `web*`, `192.0.2.*`, `192.0.2.10:2222`

### Play fields

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `name` | `string` | — | The play's name, shown in logs, summaries and HTML reports |
| `hosts` | `string` | — | Required. The host selector (such as `all` or `web,&prod`) |
| `connection` | `string` | `""` | The default connection for this play: `ssh` or `local` |
| `gather_facts` | `boolean` | `true` | Whether to gather host facts before the roles and tasks run (equivalent to a leading read-only `setup`, carrying the implicit `always` tag) |
| `serial` | `int` / `string` / `array` | unlimited | How many hosts advance per batch: an integer (`2`), a percentage (`"25%"`, rounded down to at least one host) or a progressive list (`[1, "20%", "100%"]`). A failure in any batch aborts the batches after it |
| `vars` | `object` | `{}` | Play-level variables, valid only while this play runs |
| `roles` | `array<string>` | `[]` | The roles loaded statically by this play |
| `tasks` | `array<Task>` | `[]` | The play's task list, appended after the statically loaded roles' tasks |
| `handlers` | `array<Task>` | `[]` | The play's handler list, appended after the statically loaded roles' handlers |

### Role directories and path resolution

A standard role lives in `roles/<role_name>/` next to the playbook (or in the project's private workspace):

```text
roles/nginx_proxy/
├── tasks/
│   ├── main.yml       # the entry point for a static reference or a default include_role (must exist)
│   └── reload.yml     # a split-out task file
├── handlers/
│   └── main.yml       # loaded by default when present
├── vars/
│   └── main.yml       # the default role variables
├── templates/
│   └── site.conf.tpl  # template files
└── files/
    └── cert.pem       # files uploaded as-is
```

**The lookup rules that matter**:

1. **Role directory priority**: when a project-private role space exists, the private `roles/<name>/` is searched first and the workspace's public `roles/<name>/` is the fallback.
2. **Variable scope differs**:
   - listed statically in a play's `roles:`, `vars/main.yml` is merged into the global `vars` at load time, and the role's `tasks` and `handlers` are prepended to the play;
   - called dynamically through an `include_role` task, the role's variables are merged into the current host's `VariableStore` **when that step is reached**, and the role's handlers are registered into the current play at that moment, before the role's `tasks` run.
3. **Relative paths inside a role differ**:
   - `include_tasks` inside a role searches, in order: **the directory of the current task file** → **`roles/<name>/tasks/`** → **the role root**;
   - `include_vars` inside a role searches, in order: **`roles/<name>/vars/`** → **the directory of the current task file** → **the role root**;
   - **local files and templates (`template.src`, `transfer_file.local_path`, a local `unarchive.src`) always resolve relative to the role root `roles/<name>/`**.

### Task fields (`tasks` / `handlers`)

Each entry in a task or handler list must be an object. Use a list of strings for `roles`, `tags` and `notify`, even for a single value. Errors identify the position, for example `plays[0].tasks[1].tags`. In a dynamic include, FleetKite checks the entire file's structure and execution controls before running the first action. A role publishes its variables and handlers only after its files pass these checks. Failures during execution do not undo earlier actions.

**Retry compatibility.** Inline tasks, roles and included files now interpret `until: false` as a condition that never succeeds. A successful action may run repeatedly until all attempts are exhausted. Omit `until` to run it once.

**Development build.** If FleetKite cannot evaluate `failed_when`, `changed_when` or `until`, the task and its register report `failed`. The task stops even with `ignore_errors: true`. FleetKite does not replay the action for this error. Check for effects of the first attempt before rerunning. In an `until` loop, an engine error with a result now updates `register` to `failed` with a redacted message. If the parent cancels the loop or the final attempt produces no result, FleetKite restores the previous binding.

**Development build · Writes and retries.** With `until`, FleetKite tracks writes by external plugins and the built-in actions listed below, including `http`. An error after a write, or an unknown write outcome with an unmet condition, stops the task and records a failure in the register. Neither `ignore_errors: true` nor `failed_when: false` permits another attempt. Check the target before rerunning.

- **Packages, services and accounts.** For `apt`, `yum`, `dnf`, `service`, `systemd` and `user`, a failed query before the first write can be retried. A nonzero exit from a mutation can mean partial success. Check the package, unit or account before rerunning. A successful `daemon-reload` counts as a write even if the next query fails.
- **Git.** The `git` action tracks `clone`, `fetch` and `checkout`. After a successful fetch, a failed revision lookup stops retries even if the working tree is unchanged.
- **Files.** The `file` action stops before making changes if a path or attribute query fails. With `transfer_file`, `template` or `get_url`, verify the destination after a failure. A recursive upload may have updated only some entries. If permission changes failed after replacement, check the contents, owner and mode. Single-file SFTP uploads fall back to ordinary rename only when the server explicitly reports that it does not support POSIX rename.
- **Text and archives.** Retries stop if `lineinfile` creates a backup but replacement fails, or if `unarchive` fails partway through extraction. Check the backup, destination contents and permissions. A failed remote `creates` probe prevents extraction on that attempt.
- **Scheduled jobs.** A failed `cron` read leaves the table intact. FleetKite starts a new table only when it can confirm that the target user has none. If the exit status is lost after submission, check the target user’s table with `crontab -l` before rerunning.
- **Containers.** A failed `docker` or `podman` inspection alone can be retried. A failure after a mutation stops retries even if rollback succeeded. Check container IDs and health before rerunning.
- **Synchronous `shell`.** A missing exit status or signal termination stops retries. With `expect_pairs`, a prompt provides no per-command exit status, so an unmet condition stops the task. Ordinary commands with a confirmed nonzero exit code can still be retried. They may already have made changes. Separate writes from read-only polling.
- **Asynchronous `shell` in development builds.** A positive `poll` requires a positive `async`. Launch once with `poll: 0` and put `until`, `retries` and `delay` on a separate `async_status` query. The launch rejects `until`, nonzero `retries` or `delay`, `failed_when`, `changed_when` and nonempty `notify`. Move result checks and notifications to a subsequent task.
- **Polling results.** With `poll > 0`, a polling failure sets the register to `status: failed` even with `ignore_errors: true`. The job ID and any confirmed exit code remain available. If the output read fails, `stdout` is absent. Canceling the parent run preserves the previous binding. Both polling paths accept only decimal exit codes from 0 to 255 without signs, padding or extra lines.

**Plugin arguments in development builds.** Quote numeric strings such as `minute: "0"` in `cron` and `mode: "0644"` in `lineinfile` and `unarchive`. Omit unused fields instead of setting them to `null`. Cron strings must fit on one line and contain no NUL. Use booleans for `disabled`, `create`, `backup` and `remote_src`. The strings `true`, `false`, `yes`, `no`, `1` and `0` also work, regardless of case. Templates for these flags and `state` must resolve to valid values before execution.

**Argument errors and retries in development builds.** The executor checks rendered arguments before calling a built-in plugin. A failed check, an unresolved local source path, or an external plugin argument template or schema error stops the task immediately, even with `until`. The plugin has no result for `failed_when` or `ignore_errors` to override. Transient runtime failures still follow the existing retry and write rules.

**Migrating to development builds.** Quote `file.mode` (for example, `"0644"`) and use a boolean for `stat.follow`. Supply a nonblank expression or a nonempty list of nonblank expressions for `assert.that`.

Use ports 1 through 65535 for `wait_for`. To probe a host without a specific port, omit `port`. The first reachable port among 22, 80 and 443 counts as a match. Set `timeout: 0` to check once. For `expect`, use a positive timeout in seconds and string values in `responses`. Invalid or duplicate prompt patterns after rendering prevent dispatch. Once the interactive command has been sent, an error or unmet `until` condition stops retries.

**Interactive commands and validation in development builds.** Each `shell.expect_pairs` entry needs a `prompt` regular expression and a string `answer`. To send only Enter, use `answer: ""`. FleetKite checks the patterns and `end_prompt` before sending the command. Detached tasks have no interactive terminal. Omit both options and password-based `su`, or run synchronously. Pass the returned `fleetkite_job_id` to `async_status.jid` when polling.

- Use strings for `debug.msg`, `debug.var` and `fail.msg`. The `fail` plugin accepts only strings for `args.when`. Use task-level `when` for a boolean condition.
- `setup` takes no user arguments. Assign at least one variable with `set_fact`. The `cacheable` flag only controls caching.
- Use 1 to 600 whole seconds for `http.timeout`. Supply 1 to 100 codes from 100 to 599 for `status_code`. Decimal strings are accepted. Fractional values fail validation.

- Use valid booleans for `force` in `get_url` and `git`. Set `get_url.args.timeout` to positive whole seconds or a decimal string, such as `30` or `"30"`. Supply headers as a map of strings or one `"Key: Value"` line.
- Use lists of strings for `user.groups`, `transfer_file.exclude` and `template.delimiters`. Omitting `groups` preserves existing supplementary groups. An explicit `[]` clears them. Only recursive uploads support `exclude` and `compression: gzip`. Quote permission modes, for example `mode: "0644"`.

Development builds distinguish a failure before dispatch from a lost commit reply. If `text.ensure` fails while staging an SFTP file, or a command such as `fs.write` or `archive.extract` cannot open a session, `until` can retry if the invocation has no earlier writes. Check the destination if a rename loses its reply or if `fs.mkdir`, `fs.absent` or `fs.symlink` returns an invalid response after dispatch. A later read failure in the same invocation preserves earlier write records.

For example, a server may have processed a POST even if it returns 503. If the script handles the response or `status_code` accepts 503, a false `until` condition still cannot trigger another request. With no `until` or a satisfied condition, the plugin’s successful result stands. Read-only requests and confirmed successful writes can still repeat. For non-idempotent operations, write once and poll with a separate read-only task.

These fields sit at the root of the task object, **level with `name` / `type` / `args`, not inside `args`**:

| Field | Type | Description |
| --- | --- | --- |
| `name` | `string` | The task's description, shown in logs and reports; handlers match `notify` by this name |
| `type` | `string` | A plugin name (such as `shell`, `file` or `publisher/tls-check`) or an include directive (`include_tasks` / `include_vars` / `include_role`); omitted inside a `block` |
| `args` | `object` | The arguments passed to the plugin or directive |
| `when` | `string` / `boolean` / `array` | A CEL condition or a list of conditions (list items are combined with `AND`) |
| `tags` | `array<string>` | Task tags; the built-in special tags are `always` (still runs under a normal `--tags`, unless `--skip-tags always`) and `never` (runs only when selected explicitly) |
| `loop` | `array` / `object` / `string` | A list, a mapping, or a template string naming a list or mapping variable (such as `"{{ sites }}"`) |
| `loop_control` | `object` | `{ indexed_items: true, label: "..." }`. With `indexed_items` on, `index` and `value` are available |
| `register` | `string` | The variable name the task's result is registered under |
| `ignore_errors` | `boolean` | When `true`, a failure of this task does not stop the play (a warning is printed) |
| `changed_when` | `string` / `boolean` | A CEL expression overriding the `changed` / `ok` reporting (such as `changed_when: "false"`) |
| `failed_when` | `string` / `boolean` | A CEL expression overriding the failure decision (may use `result.*` and `result_<field>`) |
| `until` | `string` / `boolean` | The CEL condition a retry loop waits for; used with `retries` and `delay` |
| `retries` | `integer` | The maximum number of attempts with `until` (default `3`) |
| `delay` | `integer` | The seconds between retries with `until` (default `5`) |
| `async` | `integer` | The timeout of the remote background task in seconds (`> 0` enables it; currently for `shell` tasks with a `command`); skipped in `--check` mode |
| `poll` | `integer` | The seconds between background-task polls; `0` returns `fleetkite_job_id` immediately (fire-and-forget) |
| `notify` | `array<string>` | The handlers to notify when this task ends as `changed` |
| `diff` | `boolean` | When the CLI runs with `--diff`, a task can set this to `false` to suppress its diff (pair it with `no_log: true` for secrets) |
| `no_log` | `boolean` | When `true`, the task's output, diff and desktop detail records are suppressed, and its result is not written to the cross-play fact cache |
| `run_once` | `boolean` | Run once on the first available host of each `serial` batch, sharing the result and the facts with the rest of the batch |
| `timeout` | `string` / `integer` | The time limit of one attempt, such as `500ms`, `2m` or a whole number of seconds. Takes precedence over the run's default task timeout |
| `delegate_to` | `string` | Run this task on another inventory host instead (using that host's connection, with `ip` and `user` temporarily replaced) |
| `connection` | `string` | Overrides the connection mode: `ssh` or `local` |
| `become` | `boolean` | Overrides the global escalation switch (`true` / `false`) |
| `become_method` | `string` | Overrides the escalation method: `sudo` or `su` |
| `become_user` | `string` | Overrides the account to escalate to |
| `become_password` | `string` | Overrides the escalation password (accepts Vault) |
| `block` | `array<Task>` | The main task block, nestable. Subtasks inherit tags, escalation, connection, delegation and `ignore_errors`, and may override them. A block itself does not support `loop` |
| `rescue` | `array<Task>` | Runs when a task in the `block` fails; if every `rescue` task succeeds, the exception is caught and the play continues |
| `always` | `array<Task>` | Cleanup tasks that always run when leaving the block, whether the block and the rescue succeeded or not |
| `compensate` | `array<Task>` | Rollback steps attached to an ordinary task; if the play fails later, the registered compensations run in LIFO order |

- Use booleans for `no_log`, `become`, `run_once` and `ignore_errors`. An explicit `ignore_errors: false` overrides the parent setting. Inline tasks, dynamic includes and static roles accept a positive duration or positive integer seconds for `timeout`.
- Use integers for `retries` and `delay`. Nonpositive values use the defaults of 3 attempts and 5 seconds, respectively. The maximum delay is 9,223,372,036 seconds. Use nonnegative integer seconds for `async` and `poll`. Only `shell` accepts a positive `async`.
- Dynamic task and role includes share a depth limit of 64 and reject cycles in the active call chain. Retries publish cached facts and notifications only after final success. A `run_once` block shares committed facts with participating hosts in its batch. Later uncached assignments to the same variable affect only the current play.
- The SSH pool counts established connections and pending dials toward `max_pool_size`. Each active lease owns one connection until release. A full pool can evict an idle connection. If every slot is in use, acquisition fails immediately.

#### `run_once` and `serial`

Without `serial` the whole play is one batch. With `serial: 2`, four hosts split into two batches and the task runs at most twice. The first available host of each batch decides whether to run; later tasks in the same batch can read the registered value on any of its hosts.

```yaml
- name: Read the release marker for this batch
  type: shell
  run_once: true
  args:
    command: "printf '%s' release-2026"
  register: release_marker

- name: Verify the release marker
  type: assert
  args:
    that: ['release_marker.stdout == "release-2026"']
```

Work that must happen exactly once across the whole playbook belongs on one specific inventory host, or in its own play.

#### Task timeouts

A task timeout can be set in the desktop task form, or as the default for a run in the project dialog. The CLI uses `--task-timeout 2m`; the older `--timeout` remains the fallback for the SSH connection limit and synchronous actions. A task timeout applies to every attempt. External plugins stay bounded by a 60-second cap. For asynchronous tasks, `async` bounds the remote process while the explicit or default task timeout bounds how long the controller starts and waits for it.

---

## Chapter 3: Variables, facts, templates, and expressions

### Variable sources, scope and initialisation priority

Every play creates a separate `VariableStore` for each host, and the initial variables are written in exactly this order, **from low to high** (a later row **overwrites** an earlier one with the same key):

| Priority (low to high) | Source | Scope / notes |
| --- | --- | --- |
| **1 (lowest)** | The playbook's top-level `vars` plus the `vars/main.yml` of the play's static `roles` | Global scope; a later role's `vars/main.yml` is merged into `GlobalVars` |
| **2** | Inventory host and group variables (`TargetVars`) | Merged in order: `group_vars/all` and `inventory.all.vars` → the member groups' `inventory.<group>.vars` and `group_vars/<group>` in alphabetical group order → `host_vars/<ip\|name>` → inline host variables in `inventory.<group>` → `servers[].vars` |
| **3** | This host's fact cache from earlier plays | Keys that earlier plays stored in the global fact cache through `setup` (including `gather_facts`) and `set_fact` with an explicit `cacheable: true` |
| **4** | The current `play.vars` | Valid only inside the current play |
| **5** | Command line variables (`--var-file`, `-e`, `--extra-vars`) | Applied in the order they appear on the command line, the highest static external injection |
| **6 (reserved connection keys)** | The connection variables injected at run time | `ip`, `user`, `inventory_hostname`, `port`, `key_path` (when set), `password` (sensitive), `root_password` (sensitive) and the read-only `hostvars` |

**Changes made while the play runs** (they update the current host's `VariableStore` in the order they happen):

1. the automatic `gather_facts` at the start of the play (writes `fleetkite_*`);
2. the `setup` plugin inside a task (writes or refreshes `fleetkite_*`);
3. the `set_fact` plugin (writes into the current `VariableStore` immediately; with `cacheable: true` it is also persisted into the cross-play fact cache);
4. any task's `register` (writes that task's result object under the given name);
5. the optional `output_var` of the `expect` plugin;
6. `include_vars` and `include_role` (its `vars_from`), merged in when the run reaches that task.

### Passing values across plays and referencing other hosts

> [!WARNING]
> **Every play rebuilds the VariableStore**
>
> In FleetKite every play rebuilds the `VariableStore` for each host:
> - a `register` variable from an earlier play, an ordinary `set_fact` (without `cacheable: true`) and the earlier play's `play.vars` do **not** carry over into the next play.
> - only **the `fleetkite_*` facts gathered by `setup`** and **the variables a `set_fact` explicitly marked `cacheable: true`** go into the global fact cache, where later plays restore them and expose them through `hostvars`.

#### When `hostvars` is built and how it is keyed

In development builds, reads return detached maps and lists. Editing them leaves subsequent reads unchanged. Individual host fields can use the snapshot index. Reading the whole inventory still copies every host, so fetch individual fields when working with large inventories.

Before **each** play starts, the executor takes a snapshot of the global facts:

- **Scope**: a host's dynamic `set_fact` inside a play therefore does not appear live in another host's `hostvars` within the same play. Cross-host cooperation needs two plays: **play 1 (collect, compute and cache) → play 2 (read the other hosts' data through `hostvars`)**.
- **Structure**: under `hostvars[label]` each host has its static target variables (`TargetVars`, with sensitive fields removed), `inventory_hostname` and `port`, plus a `facts` object holding everything cached through `setup` or `set_fact cacheable: true`.
- **The index key (`label`)**:
  - when the host's IP is unique in the `servers` list, it can be reached both as `hostvars["192.0.2.10"]` and as `hostvars["ops@192.0.2.10:22"]`;
  - when several targets share an IP, registered assets use `hostvars["asset:<asset ID>"]` and the rest use `hostvars["endpoint:user@ip:port"]`. IPv6 addresses are bracketed in the endpoint form.
- **Filtering**: facts and `hostvars` drop sensitive fields (such as `password`, `secret` and `token`), nested `hostvars`, Vault ciphertext and any string holding a known sensitive value. Lists keep their positions, with sensitive items replaced by `null` or an empty string.

```yaml
plays:
  - name: Play 1 - each database node caches a status marker
    hosts: db
    tasks:
      - name: Read the cluster identifier
        type: shell
        args:
          command: "hostname -s"
        register: host_short
        changed_when: "false"

      - name: Cache the fact for later plays and for hostvars
        type: set_fact
        args:
          db_node_name: "{{ host_short.stdout }}"
          cacheable: true

  - name: Play 2 - the application hosts read the primary database
    hosts: app
    tasks:
      - name: Show the primary database
        type: debug
        args:
          msg: "Primary DB={{ hostvars['192.0.2.20'].inventory_hostname }}, name={{ hostvars['192.0.2.20'].facts.db_node_name }}, OS={{ hostvars['192.0.2.20'].facts.fleetkite_os_family }}"
```

### Built-in variables and the `setup` fact list

#### The executor's built-in variables

- `ip`: the IP or address of the host currently connected to (temporarily switched to the delegation target under `delegate_to`);
- `user`: the SSH login user;
- `port`: the SSH port;
- `inventory_hostname`: the host's original `ip` field in the inventory (unchanged by `delegate_to`);
- `key_path`: the private key in use, when one is configured;
- `hostvars`: the snapshot of other hosts' facts and static variables;
- `item`: the element of the current loop iteration; when `loop` is a mapping, `item` is `{ key: "...", value: ... }`; with `loop_control.indexed_items: true`, `item` becomes `{ index: 0, value: ... }` and `index` and `value` are also provided directly.

#### The `fleetkite_*` variables gathered by `setup`

| Variable | Example / structure | Description |
| --- | --- | --- |
| `fleetkite_id` | `"ubuntu"` / `"rocky"` | The `ID` from `/etc/os-release` (and other lower-cased keys such as `fleetkite_version_id` and `fleetkite_pretty_name`) |
| `fleetkite_os_family` | `"Debian"` / `"RedHat"` / `"SUSE"` / `"Archlinux"` / `"Alpine"` | The normalised distribution family |
| `fleetkite_architecture` | `"x86_64"` / `"aarch64"` / `"arm64"` | From `uname -m` |
| `fleetkite_kernel` | `"6.8.0-45-generic"` | From `uname -r` |
| `fleetkite_hostname` | `"web-01"` | From `hostname` |
| `fleetkite_date_time.iso8601` | `"2026-11-27T05:10:00Z"` | The target's time |
| `fleetkite_processor_vcpus` | `4` | The number of logical CPU cores |
| `fleetkite_processor_count` | `4` | The number of processor threads |
| `fleetkite_processor` | `["Intel(R) Xeon..."]` | The CPU model names |
| `fleetkite_memtotal_mb` / `fleetkite_memfree_mb` | `4096` / `1820` | Total and available memory in MiB (from `/proc/meminfo`) |
| `fleetkite_swaptotal_mb` / `fleetkite_swapfree_mb` | `2048` / `2048` | Total and free swap in MiB |
| `fleetkite_mounts` | `[{ device, size_total, size_available, mount }]` | The mounted filesystems, with sizes in MiB |
| `fleetkite_default_ipv4` | `{ interface, gateway, address }` | The default-route interface, gateway and IPv4 address (from `ip route`) |

### The `register` structure and how loops register

1. **Flattened**: `register: my_res` produces a flat object holding `status`, `msg` and every field the plugin returned:
   - the common fields are `my_res.status` (`"ok"` / `"changed"` / `"failed"` / `"skipped"`) and `my_res.msg`;
   - the plugin's own fields sit at the first level, for example `my_res.rc`, `my_res.stdout`, `my_res.stdout_lines[0]`, `my_res.exists`, `my_res.status_code` and `my_res.json`. **Do not** add a `.data` or `.stat` layer the way Ansible does.
2. **Loop results** — once the loop finishes, `my_res.results` holds the processed items in execution order, each with its `item`, its status and the plugin data. Items whose condition was false are marked `skipped: true`. An unignored failure ends the loop, and the results already processed are still readable in a `rescue`. The top level keeps the fields of the last execution that actually ran, and adds the summary booleans `changed` and `failed`.
   - Read the first item's output with `my_res.results[0].stdout`; a delegated or asynchronous loop can read each item's result, for example `jobs.results[0].fleetkite_job_id`.
   - A dry run can produce skipped results, so a task that depends on a file another task produced should check the status first.

### Sensitive variables and the Vault

FleetKite protects credentials in several layers:

1. **Automatically recognised sensitive keys**:
   - exact key names: `password`, `root_password`, `secret`, `api_key`, `token`, `private_key`, `auth` (plus whatever `global.sensitive.keywords` adds);
   - fuzzy substring matches: any variable name containing `password`, `secret`, `token`, `key`, `auth`, `credential`, `passphrase` or `cookie` (plus `global.sensitive.patterns`).
   - In development builds, each runner snapshots `global.sensitive` at creation. Loading another playbook leaves those rules unchanged. Compensation uses a detached copy of the variables and the same redaction rules as the completed task.
2. **Masked output versus safe retrieval**:
   - the executor's runtime logs, error messages and the `debug` plugin's plain template view replace sensitive keys with `***MASKED***`; reading an exact sensitive key directly returns an empty string.
   - the `template`, `expect`, `transfer_file` and `http` plugins, when they render a target file or a credential header, take the **real plaintext out of the Vault** through a safe resolver in memory, and immediately register that plaintext with the log redactor so it cannot leak into a log or a diff.
3. **Vault encryption**: `fleetkite vault encrypt` with `FLEETKITE_VAULT_PASS` in the environment produces a `$FLEETKITEVAULT$...` value that is safe to store in a playbook, an inventory or `group_vars`.

### Template interpolation, the built-in filters and the `gotmpl` engine

#### The default `{{ ... }}` interpolation and every available filter

FleetKite uses a light interpolation in task arguments and in the `template` plugin with `engine: default`. It supports dotted access into nested mappings and array subscripts (such as `{{ fleetkite_mounts[0].mount }}` and `{{ cmd_res.stdout_lines[1] }}`), and ships exactly these **14 filters** (no other Jinja2 filter is available):

| Filter | Example | Effect |
| --- | --- | --- |
| `default('val')` | `{{ http_port \| default('8080') }}` | Returns `'val'` when the variable is undefined or an empty string |
| `upper` / `lower` | `{{ env \| upper }}` | Upper-cases or lower-cases a string |
| `trim` | `{{ res.stdout \| trim }}` | Removes leading and trailing whitespace |
| `int` / `string` / `bool` | `{{ port_str \| int }}`, `{{ flag \| bool }}` | Type conversion (`bool` understands `true/yes/1` and `false/no/0`) |
| `replace('old','new')` | `{{ host \| replace('.','-') }}` | Replaces every occurrence (note that the single quotes sit directly against the comma) |
| `dirname` / `basename` | `{{ cfg_path \| dirname }}` | The parent directory or the file name of a path |
| `first` / `last` | `{{ items \| first }}` | The first or last element of an array |
| `map(attribute='k')` | `{{ fleetkite_mounts \| map(attribute='mount') }}` | Collects one key from a list of objects into an array |
| `json_query('path')` | `{{ api_res.json \| json_query('items[0].id') }}` | Extracts a sub-value from an object or a JSON string by dotted path, `[idx]` and `*` |

> [!NOTE]
> **What interpolation and the filters do not do**
>
> - The default interpolation keeps the original text `{{ missing_var }}` when it meets an undefined variable without a `default(...)` (while external plugins get a strict check that refuses unresolved placeholders).
> - The `template` plugin with `engine: default` does **not** support `{% if %}` or `{% for %}` blocks; a template file that needs conditionals or loops wants `engine: gotmpl`.

#### The `gotmpl` engine of the `template` plugin

Setting `args.engine: gotmpl` (with the optional `delimiters: ["[[", "]]"]` to avoid clashing with `{{ }}` inside the file itself) enables Go's standard `text/template` engine, with `missingkey=error` on by default so a missing field fails immediately. The built-in helpers are:

`upper`, `lower`, `trim`, `quote`, `basename`, `dirname`, `replace`, `split`, `join`, `default`, `indent`, `toJson`, `toYaml`.

### CEL conditions and status overrides

`when`, `assert.that`, `failed_when`, `changed_when` and `until` are all evaluated by the **CEL (Common Expression Language)** engine:

- **Flattened attributes are referenced directly**: nested mappings are injected into the environment as dotted paths, so `when: "fleetkite_os_family == 'Debian' && fleetkite_processor_vcpus >= 2"` and `assert.that: ["probe.status_code == 200", "file_stat.exists"]` both work.
- Use `'worker' in group_names` for list membership and `'owner' in labels` for a map key. With a string on the right, `'error' in result.stdout` tests for a substring. You can also write `result.stdout contains 'error'`. Quoted text is left intact. When a nested field and a literal dotted variable name coincide, the nested field takes precedence.
- **`failed_when` and `changed_when` get their own context**: the current task's not-yet-committed result is available directly, in two forms:
  1. as object properties: `result.rc != 0`, `"'ERROR' in result.stdout"`, `result.status == 'failed'`;
  2. as underscore shorthands: `result_rc != 0`, `result_msg`, `result_status`, `"'FATAL' in result_stdout"`.
- **`until` variables**: when `until` is used without a `register`, the executor registers the result under the default name `result`; the condition may then use `health.status_code == 200` or reach the top-level keys of the current attempt directly (such as `rc == 0` or `exists`).

---

## Chapter 4: Built-in plugins and orchestration directives

FleetKite ships **27 plugins** and **3 orchestration directives** (the same set `fleetkite plugins list` prints).

The parameter tables use the engine’s published schema. Run `fleetkite plugins show <name>` to check the parameters for the version you are running.

### Capability and behaviour at a glance

| Name | Category | `--check` preview | `--diff` | `connection: local` | `become` | Typical `register` fields |
| --- | --- | --- | --- | --- | --- | --- |
| `include_tasks` | Orchestration | Inherits its subtasks | Depends on the subtasks | Supported | Inherited by the subtasks | — |
| `include_vars` | Orchestration | Inherited / loaded normally | — | Supported | — | — |
| `include_role` | Orchestration | Inherits its subtasks | Depends on the subtasks | Supported | Inherited by the subtasks | — |
| `shell` | Command execution | Skipped | — | Supported | Supported | `stdout`, `stdout_lines`, `rc` |
| `async_status` | Async query | Supported (read-only) | — | SSH only | — | `fleetkite_job_id`, `finished`, `rc`, `stdout` |
| `expect` | Interactive command | Skipped | — | SSH only | Supported | `command`, `output` (plus `error` on failure) |
| `setup` | Fact collection | Supported (read-only) | — | Supported | — | the whole `fleetkite_*` fact set |
| `set_fact` | Variable registration | Supported | — | Supported | — | `set_facts`, `cacheable` |
| `debug` | Debug output | Supported | — | Supported | — | `msg` / `var`, `value` / `variables` |
| `assert` | Assertion | Supported | — | Supported | — | `msg`, `evaluated`, `successful` (plus `failed`, `failed_messages` on failure) |
| `fail` | Explicit failure | Supported | — | Supported | — | `msg` |
| `file` | Path management | Supported | — | Supported | Supported | `status`, `msg` |
| `stat` | File metadata | Supported (read-only) | — | Supported | — | `exists`, `path`, `size`, `perms`, `user`, `group`, `mtime`, `isdir`, `isreg`, `checksum`, `md5` |
| `lineinfile` | Line editing | Supported | Supported | Supported | Supported | `diff` (with `--diff`) |
| `transfer_file` | SFTP transfer | Supported | Supported | SSH only | Supported | `diff` (for a single text file with `--diff`) |
| `template` | Template rendering | Supported | Supported | Supported | Supported | `diff` (with `--diff`) |
| `unarchive` | Archive extraction | Supported | — | Supported | Supported | `src`, `dest` |
| `get_url` | Remote download | Supported | — | Supported | Supported | `url`, `dest` |
| `http` | HTTP request | Read-only methods only | — | Supported | — | `status_code` (plus `json`, `content`) |
| `wait_for` | Port / file wait | Supported (read-only) | — | Supported (files and TCP) | — | `status`, `msg` |
| `user` | Linux account | Skipped | — | SSH only | Supported | `stdout` |
| `cron` | Scheduled task | Supported | — | SSH only | Supported | `status`, `msg` |
| `apt` | Debian package | Supported | — | SSH only | Supported | `status`, `msg` |
| `yum` / `dnf` | Red Hat package | Supported | — | SSH only | Supported | `status`, `msg` |
| `service` | Generic service | Supported | — | SSH only | Supported | `status`, `msg` |
| `systemd` | Systemd unit | Skipped | — | SSH only | Not supported (connect as a privileged user) | `status`, `msg` |
| `git` | Git checkout | Skipped | — | SSH only | — | `status`, `msg` |
| `docker` / `podman` | Container | Skipped | — | SSH only | — | `status`, `msg` |

### Plugin details

- **Orchestration directives** · [`include_tasks`](#include_tasks), [`include_vars`](#include_vars), [`include_role`](#include_role)
- **Command execution and async tasks** · [`shell`](#shell), [`async_status`](#async_status), [`expect`](#expect)
- **Facts, variables, and assertions** · [`setup`](#setup), [`set_fact`](#set_fact), [`debug`](#debug), [`assert`](#assert), [`fail`](#fail)
- **Files, templates, and transfers** · [`file`](#file), [`stat`](#stat), [`lineinfile`](#lineinfile), [`transfer_file`](#transfer_file), [`template`](#template), [`unarchive`](#unarchive), [`get_url`](#get_url)
- **HTTP and wait conditions** · [`http`](#http), [`wait_for`](#wait_for)
- **Users and scheduled tasks** · [`user`](#user), [`cron`](#cron)
- **Packages and services** · [`apt`](#apt), [`yum`](#yum), [`dnf`](#dnf), [`service`](#service), [`systemd`](#systemd)
- **Git and containers** · [`git`](#git), [`docker`](#docker), [`podman`](#podman)

#### `include_tasks`

Load a YAML task list from the local filesystem and expand it in place when the run reaches this step.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `file` | string | yes | — | Task file. Relative paths are based on the current task source. |


**`register` fields**: —

**Example**:

```yaml
- name: Load distribution-specific package installation tasks
  type: include_tasks
  when: "fleetkite_os_family == 'Debian'"
  args:
    file: "tasks/debian_setup.yml"
```

#### `include_vars`

Read a YAML mapping and merge it into the current host's VariableStore for the current play.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `file` | string | yes | — | Variable file. Relative paths are based on the current task source. |


**`register` fields**: —

**Example**:

```yaml
- name: Load variables for the current environment
  type: include_vars
  args:
    file: "vars/{{ app_env }}.yml"

- name: Read a variable from the included file
  type: debug
  args:
    msg: "Loaded API endpoint: {{ api_base_url }}"
```

#### `include_role`

Call a role's tasks at run time, merging its variables and handlers into the current play.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Role name. |
| `tasks_from` | string |  | `main` | Task file under roles/&lt;name>/tasks/ without requiring a .yml/.yaml suffix. |
| `vars_from` | string |  | — | Variable file under roles/&lt;name>/vars/. |
| `handlers_from` | string |  | — | Handler file under roles/&lt;name>/handlers/. |


**`register` fields**: —

**Example**:

```yaml
- name: Run the database backup role
  type: include_role
  when: "'db' in group_names_hint"
  args:
    name: postgres
    tasks_from: backup
    vars_from: prod
    handlers_from: main
```

#### `shell`

Run a command on the remote host, or on the controller under `connection: local`.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `command` | string | yes | — | Remote command. |
| `expect_pairs` | array of objects |  | — | Synchronous SSH only. Each entry needs a prompt regex and a string answer. |
| `end_prompt` | string |  | `[#$]\s*$` | Synchronous SSH completion pattern. Omit for detached jobs. |


**`register` fields**: Synchronous runs return `rc` (exit code), `stdout` (combined stdout and stderr), and `stdout_lines` (one entry per line). An async launch returns `fleetkite_job_id`, `pid`, `started`, and `output_file`. When `poll > 0`, polling adds `finished`, `rc`, and `stdout`.

**Example**:

```yaml
- name: Print the Nginx version without reporting a change
  type: shell
  changed_when: "false"
  args:
    command: "nginx -v 2>&1"
  register: nginx_ver

- name: Check the command output
  type: assert
  args:
    that:
      - "nginx_ver.rc == 0"
      - "'nginx/' in nginx_ver.stdout"
```

#### `async_status`

Query the status and output of a detached async task on the target.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `jid` | string | yes | — | Job ID returned by an async task with poll: 0 (fleetkite_async_&lt;nanoseconds>). |


**`register` fields**: While running, returns `fleetkite_job_id` and `finished: false`. On completion, returns `fleetkite_job_id`, `finished: true`, `rc`, and `stdout`.

**Example**:

```yaml
- name: Wait for the asynchronous build to finish
  type: async_status
  args:
    jid: "{{ reindex_job.fleetkite_job_id }}"
  register: job_state
  until: "job_state.finished == true"
  retries: 20
  delay: 2
```

#### `expect`

Answer known prompts of an interactive command with regular expressions.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `command` | string | yes | — | Remote command. |
| `responses` | object | yes | — | Map regular expressions to string responses. |
| `timeout` | integer or string |  | `30` | Positive timeout in seconds. |
| `end_prompt` | string |  | — | Completion prompt pattern. |
| `chdir` | string |  | — | Remote working directory. |
| `output_var` | string |  | — | Variable to receive output. |


**`register` fields**: `command` (rendered command) and `output` (interactive terminal output). Failures also include `error`.

**Example**:

```yaml
- name: Initialise test credentials interactively
  type: expect
  no_log: true
  args:
    command: "/usr/local/bin/init-tool.sh"
    chdir: "/opt/tool"
    timeout: 60
    responses:
      "Enter passphrase:": "{{ tool_vault_secret }}"
      "Confirm \\(yes/no\\):": "yes"
```

#### `setup`

Collect Linux system facts into the `fleetkite_*` variables.

**Arguments**:

_No arguments._


**`register` fields**: The full `fleetkite_*` fact set. These keys are also written directly into the current host’s variable store, so expressions like `{{ fleetkite_os_family }}` work without `register`.

**Example**:

```yaml
- name: Collect or refresh system facts
  type: setup
  register: sys_facts
```

#### `set_fact`

Define variables at run time, optionally persisting them into later plays.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `cacheable` | boolean |  | `false` | Allow the assigned facts to be cached. |
| `*` | any |  | — | Supply at least one fact. Each name becomes a variable and keeps its value type. |


**`register` fields**: `set_facts` (names of the variables written) and `cacheable` (boolean).

**Example**:

```yaml
- name: Derive the log directory and cache host state
  type: set_fact
  args:
    app_port: 8443
    log_dir: "/var/log/{{ fleetkite_hostname }}"
    deploy_ready: true
    cacheable: true
```

#### `debug`

Print a message, a variable's value, or the whole variable snapshot.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `msg` | string |  | — | Message. |
| `var` | string |  | — | Variable name or dotted path. |
| `verbosity` | integer or string |  | `0` | Nonnegative integer. Positive values skip the message. |


**`register` fields**: `var` and `value` when `var` is set, `msg` when `msg` is set, or `variables` when neither is provided.

**Example**:

```yaml
- name: Print the detected primary IP address
  type: debug
  args:
    var: fleetkite_default_ipv4.address
```

#### `assert`

Require one or more CEL expressions to be true.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `that` | string or array of strings | yes | — | One CEL expression or a list of expressions. |
| `success_msg` | string |  | — | Message on success. |
| `fail_msg` | string |  | — | Message on failure. |
| `quiet` | boolean |  | — | Suppress the default success message. |


**`register` fields**: `msg`, `evaluated` (total), and `successful` (passed). Failures add `failed` (failed count) and `failed_messages`.

**Example**:

```yaml
- name: Check minimum hardware requirements
  type: assert
  args:
    that:
      - "fleetkite_processor_vcpus >= 2"
      - "fleetkite_memtotal_mb >= 1800"
    fail_msg: "Host {{ ip }} has insufficient CPU or memory for deployment"
```

#### `fail`

Fail the task with an explicit message.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `msg` | string |  | — | Failure message. |
| `when` | string |  | — | Plugin-local condition. Prefer task-level when. |


**`register` fields**: `msg`。

**Example**:

```yaml
- name: Stop on unsupported distributions
  type: fail
  when: "fleetkite_os_family != 'Debian' && fleetkite_os_family != 'RedHat'"
  args:
    msg: "Unsupported operating system family: {{ fleetkite_os_family }}"
```

#### `file`

Manage paths and their permissions.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `path` | string | yes | — | Remote filesystem path. |
| `state` | string |  | `file`, `directory`, `touch`, `absent` | Desired state or operation. |
| `mode` | string |  | — | Octal mode as a quoted string, for example '0644'. |
| `owner` | string |  | — | Remote owner. |
| `group` | string |  | — | Remote group. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Create the application runtime directory
  type: file
  become: true
  args:
    path: "/opt/demoapp/{{ item }}"
    state: directory
    mode: "0755"
    owner: ops
    group: ops
  loop:
    - conf
    - logs
```

#### `stat`

Read file and directory metadata and checksums.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `path` | string | yes | — | Remote filesystem path. |
| `get_checksum` | boolean |  | — | Calculate SHA-256. |
| `get_md5` | boolean |  | — | Calculate MD5. |
| `follow` | boolean |  | — | Follow symbolic links. |


**`register` fields**: When the path is missing, returns `exists: false` and `path`. When present, returns `exists`, `path`, `name`, `size` in bytes, `perms`, `user`, `group`, `mtime`, `atime`, `isdir`, `isreg`, `islnk`, `ischr`, `isblk`, `isfifo`, and `issock`. Regular files also return `checksum` (SHA-256) or `md5` if requested.

**Example**:

```yaml
- name: Check whether the configuration file exists and get its checksum
  type: stat
  args:
    path: /etc/demoapp/app.conf
    get_checksum: true
  register: cfg_stat
```

#### `lineinfile`

Ensure a line is present in a file, or remove matching lines.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `path` | string | yes | — | Remote filesystem path. |
| `line` | string |  | — | Required when state is present. |
| `regexp` | string |  | — | Go regular expression for the target line. |
| `state` | string |  | `present`, `absent` | Desired state or operation. |
| `create` | boolean |  | — | Allow creating a missing file. |
| `backup` | boolean |  | — | Save the previous content before replacing the file. |
| `insertafter` | string |  | — | Insertion pattern or EOF. |
| `insertbefore` | string |  | — | Insertion pattern or BOF. |
| `mode` | string |  | — | Octal mode as a quoted string, for example '0644'. |
| `owner` | string |  | — | Remote owner. |
| `group` | string |  | — | Remote group. |


**`register` fields**: `diff` when `--diff` is enabled and a real or predicted change occurs.

**Example**:

```yaml
- name: Disable SSH password authentication
  type: lineinfile
  become: true
  args:
    path: /etc/ssh/sshd_config
    regexp: "^#?PasswordAuthentication\\s+"
    line: "PasswordAuthentication no"
    backup: true
  notify:
    - Reload the SSH service
```

#### `transfer_file`

Upload or download a file over SFTP.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `local_path` | string | yes | — | Controller-side path. |
| `remote_path` | string | yes | — | Absolute path on the target. |
| `direction` | string |  | `upload`, `download` | Desired state or operation. |
| `recursive` | boolean |  | — | Upload a workspace directory. |
| `compression` | string |  | `none`, `gzip` | Use gzip only for recursive uploads where saving bandwidth matters. |
| `exclude` | array of strings |  | — | Exclude matching names or workspace-relative paths during recursive upload. |
| `mode` | string |  | — | Octal mode as a quoted string, for example '0644'. |
| `owner` | string |  | — | Remote owner. |
| `group` | string |  | — | Remote group. |


**`register` fields**: `diff` for single text file uploads when `--diff` is enabled.

**Example**:

```yaml
- name: Sync the static site files
  type: transfer_file
  args:
    local_path: dist/web
    remote_path: /var/www/demoapp
    direction: upload
    recursive: true
    compression: gzip
    exclude:
      - "*.map"
      - ".DS_Store"
```

#### `template`

Render a controller-side template to a remote file.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `src` | string | yes | — | Local template source. |
| `dest` | string | yes | — | Remote destination. |
| `mode` | string |  | — | Octal mode as a quoted string, for example '0644'. |
| `owner` | string |  | — | Remote owner. |
| `group` | string |  | — | Remote group. |
| `engine` | string |  | `default`, `gotmpl` | Desired state or operation. |
| `delimiters` | array of strings |  | — | Custom opening and closing Go template delimiters. |


**`register` fields**: `diff` when `--diff` is enabled and a change occurs.

**Example**:

```yaml
- name: Generate the application configuration
  type: template
  become: true
  args:
    src: templates/app.conf.tmpl
    dest: /etc/demoapp/app.conf
    engine: gotmpl
    delimiters: ["[[", "]]"]
    mode: "0640"
  notify:
    - Restart DemoApp
```

#### `unarchive`

Extract an archive into a remote directory.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `src` | string | yes | — | Archive path. |
| `dest` | string | yes | — | Remote destination directory. |
| `remote_src` | boolean |  | — | Read src on the target instead of uploading it. |
| `creates` | string |  | — | Skip when this remote path already exists. |
| `extra_opts` | string |  | — | Additional archive tool options. |
| `mode` | string |  | — | Octal mode as a quoted string, for example '0644'. |
| `owner` | string |  | — | Remote owner. |
| `group` | string |  | — | Remote group. |


**`register` fields**: `src` and `dest` after a successful extraction that changed the target.

**Example**:

```yaml
- name: Extract the release unless the VERSION file already exists
  type: unarchive
  args:
    src: fixtures/demoapp-pkg.tar.gz
    dest: /opt/demoapp
    creates: /opt/demoapp/VERSION
```

#### `get_url`

Download a URL to the target.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `url` | string | yes | — | HTTP or HTTPS URL. |
| `dest` | string | yes | — | Remote destination file. |
| `checksum` | string |  | — | Expected checksum, for example sha256:&lt;hex>. |
| `force` | boolean |  | — | Download even if the destination already exists. |
| `timeout` | integer or string |  | `30` | Positive whole seconds. Development builds also accept decimal strings. |
| `headers` | object or string |  | — | Map of headers or a single header line. |
| `mode` | string |  | — | Octal mode as a quoted string, for example '0644'. |
| `owner` | string |  | — | Remote owner. |
| `group` | string |  | — | Remote group. |


**`register` fields**: `url` and `dest` after a successful download that changed the target.

**Example**:

```yaml
- name: Download the release archive and verify its SHA-256 checksum
  type: get_url
  args:
    url: "https://releases.example.test/app-1.2.0.tar.gz"
    dest: /tmp/app-1.2.0.tar.gz
    checksum: "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
    mode: "0644"
```

#### `http`

Send an HTTP(S) request from the controller or the target.

In development builds, `until` stops retrying `POST`, `PUT`, `PATCH` and `DELETE` after an error following dispatch. Even when `status_code` accepts a non-2xx response, an unmet condition stops the task because the write outcome is unknown. Use `GET` for polling.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `url` | string | yes | — | HTTP(S) endpoint. Do not put credentials in the URL. |
| `method` | string |  | `GET`, `HEAD`, `OPTIONS`, `POST`, `PUT`, `PATCH`, `DELETE` | Desired state or operation. |
| `location` | string |  | `control`, `target` | Desired state or operation. |
| `headers` | object |  | — | Map from header name to string value. |
| `status_code` | integer or string or array of status codes |  | `200` | One to 100 HTTP codes from 100 to 599. Decimal strings are accepted. |
| `timeout` | integer or string |  | `10` | Whole seconds from 1 to 600, also accepted as decimal text. |
| `body_format` | string |  | `text`, `json` | Desired state or operation. |
| `return_content` | boolean |  | — | Expose raw response content in the registered result. |
| `json_body` | any |  | — | JSON body for a write method. |


**`register` fields**: `status_code` (integer), plus `json` or `content` when requested and available.

**Example**:

```yaml
- name: Probe the local service readiness endpoint
  type: http
  args:
    url: "http://127.0.0.1:8080/healthz"
    location: target
    method: GET
    status_code: [200, 204]
    body_format: json
    return_content: true
  register: api_health
```

#### `wait_for`

Wait for a TCP port or a file condition to be met.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `host` | string |  | — | Endpoint for TCP checks. Defaults to 127.0.0.1 from the target. |
| `port` | integer or string |  | — | TCP port from 1 to 65535. |
| `path` | string |  | — | Remote file to check. |
| `state` | string |  | `started`, `stopped`, `present`, `absent` | Desired state or operation. |
| `timeout` | integer or string |  | `300` | Nonnegative seconds. Zero checks once. |
| `delay` | integer or string |  | — | Nonnegative initial delay in seconds. |
| `search_regex` | string |  | — | Required file content pattern. |
| `exclude_regex` | string |  | — | Forbidden file content pattern. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Wait up to 30 seconds for the application port to open
  type: wait_for
  args:
    host: 127.0.0.1
    port: 8080
    state: started
    delay: 1
    timeout: 30
```

#### `user`

Create, update, or remove a Linux account.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Target account name. |
| `state` | string |  | `present`, `absent` | Desired state or operation. |
| `uid` | integer or string |  | — | Numeric user ID. |
| `group` | string |  | — | Primary group. |
| `groups` | array of strings |  | — | Supplementary groups. Omit to preserve existing membership. |
| `shell` | string |  | — | Login shell. |
| `home` | string |  | — | Home directory. |
| `comment` | string |  | — | Account description. |
| `create_home` | boolean |  | `True` | Create the home directory. |
| `remove` | boolean |  | — | Also remove the home directory when the account is removed. |
| `password` | string |  | — | Account password hash. Prefer a Vault reference. |


**`register` fields**: `stdout` when a command that changes the account runs.

**Example**:

```yaml
- name: Create a read-only deployment account
  type: user
  become: true
  args:
    name: app_runner
    state: present
    shell: /usr/sbin/nologin
    create_home: true
```

#### `cron`

Manage a named crontab entry.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | FleetKite crontab entry name. |
| `job` | string |  | — | Command required when state is present. |
| `minute` | string |  | `*` | Cron minute. |
| `hour` | string |  | `*` | Cron hour. |
| `day` | string |  | `*` | Day of month. |
| `month` | string |  | `*` | Cron month. |
| `weekday` | string |  | `*` | Day of week. |
| `user` | string |  | — | Crontab owner. Omit for the current user. |
| `state` | string |  | `present`, `absent` | Desired state or operation. |
| `disabled` | boolean |  | — | Keep the entry commented out. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Clean up temporary files every day at 02:30
  type: cron
  become: true
  args:
    name: clean-demoapp-tmp
    user: root
    minute: "30"
    hour: "2"
    job: "/usr/bin/find /opt/demoapp/tmp -type f -mtime +7 -delete"
    state: present
```

#### `apt`

Install or remove a Debian-family package.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Package name. apt also accepts a local .deb path on the target. |
| `state` | string |  | `present`, `absent` | Desired state or operation. |
| `update_cache` | boolean |  | — | Refresh package metadata before a change. Accepts booleans and yes/no. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Install curl and jq on Debian or Ubuntu
  type: apt
  become: true
  when: "fleetkite_os_family == 'Debian'"
  loop:
    - curl
    - jq
  args:
    name: "{{ item }}"
    state: present
```

#### `yum`

Install or remove a Red Hat-family package using YUM.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Package name. |
| `state` | string |  | `present`, `absent` | Desired state or operation. |
| `update_cache` | boolean |  | — | Refresh package metadata before a change. Accepts booleans and yes/no. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Install common utilities on Rocky Linux
  type: yum
  become: true
  when: "fleetkite_os_family == 'RedHat'"
  args:
    name: tar
    state: present
```

#### `dnf`

Install or remove a Red Hat-family package using DNF.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Package name. apt also accepts a local .deb path on the target. |
| `state` | string |  | `present`, `absent` | Desired state or operation. |
| `update_cache` | boolean |  | — | Refresh package metadata before a change. Accepts booleans and yes/no. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Install common utilities on Rocky Linux
  type: dnf
  become: true
  when: "fleetkite_os_family == 'RedHat'"
  args:
    name: tar
    state: present
```

#### `service`

Manage a service and its startup state.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Remote service or systemd unit name. |
| `state` | string |  | `started`, `stopped`, `restarted`, `reloaded` | Desired state or operation. |
| `enabled` | boolean |  | — | Whether to enable startup at boot. Omit to leave it unchanged. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Start cron and enable it at boot
  type: service
  become: true
  args:
    name: cron
    state: started
    enabled: true
```

#### `systemd`

Manage a systemd unit and reload its definitions.

Arguments are validated before an optional daemon reload. As with `service`, all required active and enabled queries must succeed before unit changes begin. A failed query stops the task and leaves any completed daemon reload in effect. Explicit restart and reload requests do not depend on the current active state.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Remote service or systemd unit name. |
| `state` | string |  | `started`, `stopped`, `restarted`, `reloaded` | Desired state or operation. |
| `enabled` | boolean |  | — | Whether to enable startup at boot. Omit to leave it unchanged. |
| `daemon_reload` | boolean |  | — | Reload systemd unit definitions. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Reload unit configuration and start the service
  type: systemd
  args:
    name: demoapp.service
    daemon_reload: true
    state: started
    enabled: true
```

#### `git`

Clone or update a Git checkout on the target. An unexpected directory probe result or a failure to read the existing origin stops the task.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `repo` | string | yes | — | Repository URL or remote-local path. |
| `dest` | string | yes | — | Remote checkout directory. |
| `version` | string |  | `HEAD` | Git branch, tag or revision. |
| `force` | boolean |  | — | Reset local changes before updating. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Check out the release branch
  type: git
  args:
    repo: "https://git.example.test/team/app.git"
    dest: /opt/app-src
    version: release-1.0
    force: false
```

#### `docker`

Start, stop, or remove a Docker container.

For Docker and Podman, an image change first creates a candidate while the original stays in place. Expect a brief interruption during the switch. In development builds, FleetKite checks readiness before removing the original. The candidate must be `running` under the requested name. When the image defines a health check, it must also be `healthy`. FleetKite polls `starting` once per second for up to 60 seconds or the remaining task time, whichever is shorter. Verify application readiness separately for images without a health check. On failure it attempts to restore the original name and running or stopped state. The task still fails. Paused and auto-remove (`--rm`) containers cannot be replaced.

The controller needs write access to `$FLEETKITE_DATA_DIR/container-recovery` (default `~/.fleetkite/container-recovery`). After an interruption, use the same data directory, SSH address and user, engine and container name. The next non-check operation verifies full IDs before applying the requested state. It attempts to restore the old instance before commit or rechecks the new instance and removes the backup after commit. On conflicting identities or an invalid journal, inspect names, `fk-old-`, `fk-new-` and IDs with `docker ps -a --no-trunc` or `podman ps -a --no-trunc`. Separate controllers do not share locks or journals.

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Container name. |
| `image` | string |  | — | Container image. Provide for state started. |
| `state` | string |  | `started`, `stopped`, `absent` | Desired state or operation. |
| `ports` | array of strings |  | — | Published port mappings. |
| `env` | object |  | — | Container environment values. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Run an Nginx reverse proxy container
  type: docker
  args:
    name: edge-nginx
    image: nginx:alpine
    state: started
    ports:
      - "8080:80"
    env:
      NGINX_ENV: prod
```

#### `podman`

Start, stop, or remove a Podman container. Image changes follow the same [replacement and recovery rules as Docker](#docker).

**Arguments**:

| Argument | Type | Required | Default | Description |
| --- | --- | --- | --- | --- |
| `name` | string | yes | — | Container name. |
| `image` | string |  | — | Container image. Provide for state started. |
| `state` | string |  | `started`, `stopped`, `absent` | Desired state or operation. |
| `ports` | array of strings |  | — | Published port mappings. |
| `env` | object |  | — | Container environment values. |


**`register` fields**: `status`、`msg`。

**Example**:

```yaml
- name: Run an Nginx reverse proxy container
  type: podman
  args:
    name: edge-nginx
    image: nginx:alpine
    state: started
    ports:
      - "8080:80"
```

---

## Chapter 5: External plugins

Development builds allow up to four Goja workers and four Wasm instances at once. Queue time counts toward the 60-second deadline. Goja must be able to start the current executable. Each call gets a fresh VM. The parent checks approvals and performs remote operations. Each worker uses a 96 MiB Go memory target and checks heap objects every 10 ms, exiting above 128 MiB. Short spikes can exceed this threshold.

On Linux, each Goja worker also sets both `RLIMIT_AS` limits to at most its starting virtual address space plus 512 MiB. Stricter inherited limits remain in force. If the worker cannot read `/proc/self/statm` or apply the limit, it exits before running the plugin. This caps virtual address space, not resident memory (RSS). Other platforms retain the Go heap checks.

When the 27 built-in plugins do not cover a particular cloud provider API, an internal configuration format, a webhook notification or a bespoke inspection, an external plugin package extends the task types **without recompiling the FleetKite core**.

Every external plugin goes through the same zero-trust execution flow. Plugin code that has not been authorised is **never** executed.

### The two ways to implement a plugin

| Dimension | JavaScript script plugins (Goja runtime) | Go / Wasm compiled plugins (WASI runtime) |
| --- | --- | --- |
| **Where it fits** | Lightweight script logic, webhook notifications, cloud APIs, configuration file generation, quick custom inspections | Complex, strongly typed business logic; anything that needs the Go standard library; single-file offline cross-platform distribution |
| **Entry file** | A plain JS script (such as `index.js`) exporting `module.exports = function (host, args) { ... }` | A `plugin.wasm` compiled with `GOOS=wasip1 GOARCH=wasm` (calling `fkplugin.ServeTyped`) |
| **`manifest.yaml` declarations** | `runtime.type: goja`; `apiVersion: fleetkite.io/v1` (base capabilities) or `fleetkite.io/v1.5` (adds `assets/`, `std.*` and extended asset capabilities) | `runtime.type: wasm-wasi`, `runtime.entry: plugin.wasm`; `apiVersion: fleetkite.io/v2` (the full host surface) |
| **Package size limits** | Each non-executable member such as `manifest.yaml` is `<= 512 KiB`; metadata and `assets/` (at most 64 files) together stay `<= 4 MiB` | `plugin.wasm <= 32 MiB`; metadata and `assets/` are bounded by the same 4 MiB |
| **Host sandbox** | No Node, filesystem or direct network access; every outside effect must go through the frozen `host.*` surface, and only after local scope approval | No host filesystem and no network sockets; the core is reached through a limited host ABI with budget control |

### The packaging rules

A valid plugin package is a **directory** or a **ZIP** with the same structure, whose root holds a `manifest.yaml` (unknown fields are rejected; exactly one YAML document):

```yaml
apiVersion: fleetkite.io/v1.5          # protocol and capability level: fleetkite.io/v1 | fleetkite.io/v1.5 | fleetkite.io/v2
kind: Plugin                            # always Plugin
id: fleetkite/feishu-webhook            # format: <publisher>/<name> (lower-case letters, digits, hyphens)
version: 0.1.0                          # strict SemVer
title: Feishu bot notification
description: Sends a text message to an approved Feishu webhook.
runtime:
  type: goja                            # goja or wasm-wasi
  entry: index.js                       # *.js for goja, always plugin.wasm for wasm-wasi
permissions:
  - http.request                        # the minimal permission set the plugin declares
argsSchema:                             # JSON Schema Draft-07; the root must be an object with additionalProperties: false
  type: object
  additionalProperties: false
  required: [text]
  properties:
    text: { type: string, minLength: 1 }
    secret: { type: string, x-sensitive: true }   # x-sensitive: true redacts it end to end
examples:                               # at least one valid example, tried against argsSchema during install and verification
  - name: Send the deployment notification
    args: { text: "Deploy succeeded" }
```

An argument marked `x-sensitive: true` is redacted end to end and never echoed in a log or a diff.

### The governance loop: install, lock, sign and approve

Run these commands from the playbook project root. `./my-plugin` is the package directory, and `./scopes.json` is the approval file described in the next section.

```sh
# 1. (optional) verify the package's integrity and signature offline
fleetkite plugins verify ./my-plugin

# 2. (publisher, optional) generate an Ed25519 key and sign a directory or ZIP
fleetkite plugins keygen --out ~/publisher.key --pub-out ~/publisher.pub
fleetkite plugins sign ./my-plugin --key ~/publisher.key --output ./my-plugin-signed.zip

# 3. install into the local content-addressed cache ($FLEETKITE_DATA_DIR/plugins/cache/<sha256>)
fleetkite plugins install ./my-plugin-signed.zip

# 4. bind the version and full SHA-256 digest in the project (writes plugins.lock.json)
fleetkite plugins lock acme/my-plugin --project .

# 5. approve that SHA-256 and its minimal scope on this machine (writes the local trust.json)
fleetkite plugins trust acme/my-plugin --scopes ./scopes.json

# to withdraw the approval:
fleetkite plugins revoke acme/my-plugin
```

> [!WARNING]
> **A signature is not an approval**
>
> - `signature.json` (Ed25519) only verifies the publisher's key fingerprint; it does not replace the local permission approval. A tampered package or a broken signature is refused outright, with no downgrade path.
> - Every version upgrade (a change in the content SHA-256) requires `plugins lock` and `plugins trust` to run again, even when the `id` and `version` fields are unchanged.

### The permission list and the scope model

#### The full capability permissions

- **Base read-only and restricted text**: `facts.read`, `service.status`, `text.ensure`;
- **Extended files and services**: `fs.read`, `fs.manage`, `service.ensure`;
- **Network and outbound requests**: `http.request` (limited to preset allowlisted aliases, methods and query keys; HTTPS or unauthenticated loopback HTTP), `net.probe`;
- **Controlled fixed commands and package artifacts**: `cmd.query`, `cmd.change` (only the Core's pre-approved command profiles, such as `disk-usage`, `ufw-status`, `ufw-allow-port`, `firewalld-state`, `firewalld-add-runtime-port` and `systemd-daemon-reload`), `pkg.query`, `pkg.ensure`, `artifact.fetch`, `archive.extract` (which requires `artifact.fetch`).

#### Modifier permissions

These do not provide a `host.*` function of their own; they act as capability gates:

- `text.ensure.become` (requires `text.ensure`), `fs.become` (requires `fs.read` / `fs.manage` / `archive.extract`);
- `cmd.validate` (requires `fs.manage`; currently the pre-write validator for `host.fs.write`, such as `json`, `yaml` and `nginx-site`).

#### Built-in helpers that need no extra permission

- `host.log` (progress logging), `host.sleep` (a cancellable wait of `0–30000` milliseconds, usable in check mode), `host.bundle.readAsset` (reads a locked `assets/` file as read-only UTF-8 text);
- the `std.*` pure-computation library (YAML / TOML / INI / Base64 codecs, Bcrypt / SHA-256 / HMAC-SHA256, SemVer, CIDR, path normalisation and bounded Go template rendering), bounded by `<= 64 KiB` of input, four bcrypt calls per task, and a budget.

#### The `scopes.json` approval file

```json
{
  "textRoots": [
    {
      "target": { "address": "192.0.2.10", "port": 22, "user": "ops" },
      "become": { "method": "sudo", "user": "root" },
      "roots": { "site": "/etc/nginx/fleetkite-sites" }
    }
  ],
  "httpEndpoints": {
    "webhook": { "method": "POST", "url": "https://hooks.example.test/services/T00/B00", "location": "control" }
  },
  "probeEndpoints": {
    "tls": { "host": "api.example.test", "port": 443, "location": "target", "tls": true }
  },
  "serviceUnits": {
    "nginx.service": ["reload"]
  },
  "commandProfiles": ["ufw-status", "ufw-allow-port"],
  "firewallPorts": [{ "port": 8443, "protocol": "tcp" }],
  "packages": ["nginx"],
  "artifactSources": {
    "release": {
      "url": "https://example.test/tool.tar.gz",
      "sha256": "<64 lower-case hex>",
      "format": "tar.gz",
      "redirectHosts": ["cdn.example.test"]
    }
  }
}
```

### Calling an external plugin from a playbook

```yaml
global:
  transfer_security:
    # with fs.* / text.ensure / archive.extract, the remote root must be allowlisted
    allowed_directories:
      - /etc/nginx/fleetkite-sites

plays:
  - name: Apply and verify the custom site plugin
    hosts: all
    become: true
    tasks:
      - name: Render and reload the site configuration
        type: fleetkite/nginx-site
        args:
          root: site
          path: healthz.conf
          serverName: localhost
          listenPort: 18080
        register: site_out

      - name: Print the summary of the managed operations
        type: debug
        args:
          var: site_out.host_operations
```

> [!NOTE]
> **How external plugins are constrained**
>
> External plugin tasks currently run only under `connection: ssh`; `connection: local` is refused by the executor. If a plugin contains a target file that was not pre-approved, or an argument that exceeds its limits, the run is refused before it starts.

See the [plugin authoring guide (Chinese)](docs/guides/PLUGIN_AUTHORING_GUIDE.md) for step-by-step JavaScript and Go/Wasm projects and the host API reference.

---

## Chapter 6: CLI, MCP, and security practices

### Every subcommand

| Command | Typical use | Arguments and behaviour |
| --- | --- | --- |
| `run` | `fleetkite run --config playbook.yml [options]` | `--config` (defaults to `config.yml`; `-` reads stdin, up to 16 MiB), `--base-dir`, `--format text\|json`, `--limit`, `--tags`, `--skip-tags`, `-e` / `--extra-vars` (repeatable; accepts `k=v`, JSON or `@file`), `--var-file` (repeatable; loads a YAML or JSON mapping), `--concurrency`, `--timeout` (default `30s`), `--task-timeout` (defaults to `--timeout`), `--log` (a file or `stdout`; in JSON mode the console log goes to stderr), `--level`, `--check` (dry run), `--diff` (show file change diffs), `--strict`, `--json-summary` (`"-"` is the same as `--format json`), `--history` (append a JSONL history entry), `--report-html` (write a standalone HTML report) |
| `validate` | `fleetkite validate --config playbook.yml [--strict] [--inline]` | Validates offline, without opening an SSH connection; `--inline` validates only the given text (no local directories or inventory are resolved); `--strict` turns unknown plugin arguments from warnings into errors; `--format json` is supported |
| `inspect` | `fleetkite inspect --config playbook.yml [--limit ...] [--tags ...]` | Parses offline: the hosts each play matches (with their effective port and user), the order of the steps, the dry-run behaviour markers (`supported` / `skipped`) and static warnings |
| `plugins` | `fleetkite plugins <action> [args]` | `list` / `show NAME` / `verify SRC` / `install SRC` / `keygen --out KEY [--pub-out PUB]` / `sign SRC --key KEY [--output OUT.zip]` / `lock ID [--project DIR]` / `trust ID [--roots F \| --scopes F] [--yes]` / `revoke ID`. Accepts `--version`, `--sha256` and `--format json` |
| `schema` | `fleetkite schema [--format json\|text]` | Returns machine-readable metadata (`schema_version: 1`): every command and subcommand, the defaults of all execution options, the exit code semantics and the complete set of task fields |
| `diagnose` | `fleetkite diagnose --input summary.json [--format json\|text]` | Reads a `run` JSON summary or the last record of a `--history` JSONL file and classifies the failure (`ssh_host_key`, `ssh_auth`, `ssh_connection`, `check_mode_dependency`, `assertion`, `permission`, `missing_path`, `timeout`, `task_failed`, `no_targets` and others), with a suggested fix |
| `templates` | `fleetkite templates list \| show NAME \| render NAME --host IP --user USER` | Prints the built-in read-only draft templates offline (`facts` and `file-stat`, no credentials); `file-stat` needs `--path`; `--port` defaults to `22` |
| `mcp` | `fleetkite mcp` | Serves the read-only MCP tool set over standard input and output (stdio, 4 MiB per line) |
| `convert` | `fleetkite convert playbook.yml` | Parses a local playbook and prints it as canonical JSON (**note**: the output may contain the resolved plaintext connection settings) |
| `vault` | `FLEETKITE_VAULT_PASS=... fleetkite vault encrypt\|decrypt VALUE\|-` | Reads the passphrase from the environment and encrypts or decrypts a `$FLEETKITEVAULT$...` value with PBKDF2-HMAC-SHA256 + AES-256-GCM |
| `version` | `fleetkite version [--format text\|json]` | Prints the build version and the Git revision |
| `help` | `fleetkite help [command]` | The global help, or the help of one command |

> [!NOTE]
> **Path conflict detection**
>
> `--config`, `--var-file`, `--json-summary`, `--history`, `--report-html` and `--log` are checked against each other for path conflicts (including the real path after symlinks are resolved): two outputs or an input and an output may never write to the same physical path.

### Exit codes and artifacts

The CLI keeps a stable exit code contract across all commands (`fleetkite schema` prints it):

| Exit code | Meaning | Usual cause |
| --- | --- | --- |
| `0` | Success | The validation passed, or every target host finished |
| `1` | Execution failed | A host was unreachable, or a task failed without being ignored or caught |
| `2` | Invalid usage or input | A bad argument, invalid YAML or structure, or a failed config / plugin lock check |
| `3` | No matching targets | After `play.hosts` and `--limit` filtering, no host needs to run |
| `4` | Artifact write failed | The tasks succeeded but `--json-summary`, `--history` or `--report-html` could not be written or encoded |
| `130` | Cancelled | A `SIGINT` / `SIGTERM` (Ctrl+C) interrupted the run |

#### The structured report

**Development build metrics.** Run `fleetkite run --config playbook.yml --level debug`. At completion, `RUN_METRICS` lists action attempts, retries, peak concurrency, cumulative attempt time, elapsed time and SSH pool activity. Attempts include compensation. Their time excludes retry delays and can exceed elapsed time when actions overlap. `CEL_CACHE` counts hits and misses across the process since the last cache reset.

Development builds also log `PLUGIN_RUNTIME scope=process` with active calls, concurrency limits, total executions and failures for Goja and Wasm. Calls canceled while queued are excluded. `goja_heap_exits` counts exits triggered by the heap budget. `goja_as_policy` indicates platform support for the address space policy. `goja_as_setup_failures` counts exits caused by failure to apply it. These process-wide metrics omit plugin names and arguments and leave JSON reports unchanged.

The report written by `--format json` and `--json-summary` (`schema_version: 2`):

- **Top-level status**: `status` (`success` / `failed` / `stopped` / `no_targets`), `check_mode`, `total_servers`, `success_servers`, `failed_servers`, `unreachable_servers`, `stopped_servers`;
- **Counters**: `statistics` (`total_plays`, `total_tasks`, `start_time`, `end_time`, `duration_ms`) and `tasks` (`ok`, `changed`, `failed`, `skipped`, `compensation_ok`, `compensation_failed`, `compensation_skipped`);
- Each successful `block`, `include_tasks`, `include_vars`, or `include_role` counts as one `ok`. Child tasks report their own changes. A false condition counts as `skipped`. If `include_role` fails with `ignore_errors: true`, the task counts as `failed` and the host continues.
- **Per-host detail**: `servers[]` holds `ip` / `port` / `user` / `status` / `unreachable` / `plays[]` / `errors[]`.

#### Common artifact combinations

```sh
# dry run, then write a structured summary
fleetkite run --config playbook.yml --check --diff --json-summary summary.json

# append a JSONL history entry for diagnose to read
fleetkite run --config playbook.yml --format json --history history.jsonl

# produce a standalone HTML report
fleetkite run --config playbook.yml --report-html report.html

# attribute the failure
fleetkite diagnose --input summary.json
```

### The read-only AI / MCP service

Running `fleetkite mcp` registers FleetKite as a standard stdio MCP tool backend. It exposes **7 strictly read-only (`ReadOnlyHint: true`) offline tools** and **never opens an SSH connection or changes a remote host on its own**. This is the recommended way to lower the cost of learning the syntax: let an AI assistant look up the real plugin parameters, write a playbook and validate it offline, and only then hand it to the desktop app or the CLI for a dry run.

1. `list_plugins` — every built-in plugin, the three include directives and the installed external plugins, with their `--check` support;
2. `describe_plugin` — a plugin's full argument schema, defaults, descriptions, manifest permissions and example YAML;
3. `describe_cli` — the CLI's commands, options, exit codes and the structure of the common task fields;
4. `validate_playbook` — offline static syntax and argument validation of the given text (the equivalent of `validate --inline`);
5. `diagnose_execution` — takes the summary object from `run --format json` and returns the root-cause classification and the actions to take;
6. `list_templates` — the built-in read-only draft templates and the arguments they accept;
7. `prepare_template` — generates a YAML draft offline from the given arguments, for a human to review.

#### Registering it with an MCP client

Use a stdio MCP client such as Claude Desktop, Cursor, or Claude Code. Make `fleetkite` available on the MCP client process’s `PATH`, then add this configuration.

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

#### Prompts that work well

- **Writing a playbook**: *"Call the FleetKite MCP tools `list_plugins` and `describe_plugin` to check the arguments, then write me a playbook that installs Nginx on Ubuntu and Rocky hosts, renders the site configuration and reloads the service. Validate it offline with `validate_playbook` until it reports no errors."*
- **Attributing a failure**: *"Pass this `fleetkite run --format json` output to `diagnose_execution` and tell me what went wrong and how to fix it."*


### Known host verification is enforced

`strict_host_key_check` is `true` by default, and it verifies not only the target machine but **every `ProxyJump` jump host** against `known_hosts` as strictly (jump hosts are never trusted automatically on first use).

On the first connection to an unknown host, the desktop app shows the SHA-256 fingerprint for you to check; the CLI fails and prints the fingerprint instead. Once you confirm it, the key is written to the local `~/.ssh/known_hosts` (or the path in `global.known_hosts_path`).

When a recorded host key changes, the connection is refused and the record has to be updated after you have verified the host through the server's own console.

### The transfer boundaries

- Every remote SFTP upload and download **refuses path traversal, refuses non-absolute remote paths**, and limits a single file to `100 MiB` by default;
- A single file is committed atomically through a **temporary sibling + `Chmod` + `PosixRename`**, so a half-written file can never damage a live configuration;
- Recursive directory uploads stay inside a safe workspace path (at most 4096 entries, no symbolic links, no parent directory writable by others);
- In production, set `global.transfer_security.allowed_directories` to restrict which remote roots may be written at all.

```yaml
global:
  transfer_security:
    allow_path_traversal: false
    require_absolute: true
    max_file_size: 104857600      # 100 MiB
    allowed_directories:
      - /etc/nginx/fleetkite-sites
      - /opt/demoapp
```

### Credential protection and the Vault

#### Automatic redaction

FleetKite recognises two kinds of sensitive keys on its own:

- **exact key names**: `password`, `root_password`, `secret`, `api_key`, `token`, `private_key`, `auth` (plus whatever `global.sensitive.keywords` adds);
- **fuzzy substrings**: any variable name containing `password`, `secret`, `token`, `key`, `auth`, `credential`, `passphrase` or `cookie` (plus `global.sensitive.patterns`).

Recognised keys are replaced with `***MASKED***` in logs, error messages and `debug` output. The `template`, `expect`, `transfer_file` and `http` plugins, when they render a target file or a credential header, instead take the **real plaintext out of the Vault** in memory, and immediately register that plaintext with the log redactor so it cannot leak into a log or a diff.

When you need a stricter boundary, state it on the task:

```yaml
- name: Change a configuration file that holds a secret
  type: template
  no_log: true                  # no log, no diff, no desktop detail record
  diff: false                   # no diff even when --diff is on globally
  args:
    src: templates/secret.conf.tmpl
    dest: /etc/demoapp/secret.conf
```

#### The Vault

```sh
export FLEETKITE_VAULT_PASS="strong-passphrase"
fleetkite vault encrypt "my-db-secret"
# prints something like $FLEETKITEVAULT$eyJ2IjoidjIi...
```

Put the ciphertext into `vars` or `servers[].password` and the playbook runs as usual; the safe resolver decrypts it in memory at run time.

```yaml
servers:
  - ip: 192.0.2.10
    user: ops
    password: "$FLEETKITEVAULT$eyJ2IjoidjIi..."
```

Once the desktop app's workspace passphrase is set under Global configuration → FleetKite Vault, the values it produces are **fully interchangeable** with the CLI's.

### The desktop app and the Go SDK

- **The desktop client** (macOS / Linux / Windows) is built on Wails v2 and React, and provides the asset library and group tree, encrypted SSH credentials, the visual playbook, multi-file task and four-directory role editors, the live execution audit, non-blocking SFTP and ZMODEM channels, and the multi-tab, split-pane SSH terminal. See [the desktop workbench](#chapter-0-getting-started-with-the-desktop-workbench).
- **The Go SDK and the team web console**: an integrator can import the `sdk/` module into their own Go service to drive the executor, or run `fleetkite-web` to give a team read-only review and controlled execution.
