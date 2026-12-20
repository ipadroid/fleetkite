export namespace executor {

	export class ErrorSummaryJSON {
	    play_index: number;
	    play: string;
	    error: string;

	    static createFrom(source: any = {}) {
	        return new ErrorSummaryJSON(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.play_index = source["play_index"];
	        this.play = source["play"];
	        this.error = source["error"];
	    }
	}
	export class ExecutionStatistics {
	    total_plays: number;
	    total_tasks: number;
	    start_time: string;
	    end_time: string;
	    duration: string;
	    duration_ms: number;

	    static createFrom(source: any = {}) {
	        return new ExecutionStatistics(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total_plays = source["total_plays"];
	        this.total_tasks = source["total_tasks"];
	        this.start_time = source["start_time"];
	        this.end_time = source["end_time"];
	        this.duration = source["duration"];
	        this.duration_ms = source["duration_ms"];
	    }
	}
	export class TaskCounts {
	    ok: number;
	    changed: number;
	    failed: number;
	    skipped: number;
	    stopped: number;
	    compensation_ok: number;
	    compensation_failed: number;
	    compensation_skipped: number;
	    compensation_stopped: number;

	    static createFrom(source: any = {}) {
	        return new TaskCounts(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.changed = source["changed"];
	        this.failed = source["failed"];
	        this.skipped = source["skipped"];
	        this.stopped = source["stopped"];
	        this.compensation_ok = source["compensation_ok"];
	        this.compensation_failed = source["compensation_failed"];
	        this.compensation_skipped = source["compensation_skipped"];
	        this.compensation_stopped = source["compensation_stopped"];
	    }
	}
	export class PlaySummaryJSON {
	    index: number;
	    name: string;
	    status: string;

	    static createFrom(source: any = {}) {
	        return new PlaySummaryJSON(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.index = source["index"];
	        this.name = source["name"];
	        this.status = source["status"];
	    }
	}
	export class ServerSummaryJSON {
	    asset_id?: number;
	    name?: string;
	    ip: string;
	    port?: number;
	    user: string;
	    status: string;
	    unreachable?: boolean;
	    plays: PlaySummaryJSON[];
	    errors?: ErrorSummaryJSON[];

	    static createFrom(source: any = {}) {
	        return new ServerSummaryJSON(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.asset_id = source["asset_id"];
	        this.name = source["name"];
	        this.ip = source["ip"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.status = source["status"];
	        this.unreachable = source["unreachable"];
	        this.plays = this.convertValues(source["plays"], PlaySummaryJSON);
	        this.errors = this.convertValues(source["errors"], ErrorSummaryJSON);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ExecutionSummaryJSON {
	    schema_version: number;
	    timestamp: string;
	    status: string;
	    check_mode: boolean;
	    total_servers: number;
	    success_servers: number;
	    failed_servers: number;
	    unreachable_servers: number;
	    stopped_servers: number;
	    servers: ServerSummaryJSON[];
	    statistics: ExecutionStatistics;
	    tasks: TaskCounts;

	    static createFrom(source: any = {}) {
	        return new ExecutionSummaryJSON(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schema_version = source["schema_version"];
	        this.timestamp = source["timestamp"];
	        this.status = source["status"];
	        this.check_mode = source["check_mode"];
	        this.total_servers = source["total_servers"];
	        this.success_servers = source["success_servers"];
	        this.failed_servers = source["failed_servers"];
	        this.unreachable_servers = source["unreachable_servers"];
	        this.stopped_servers = source["stopped_servers"];
	        this.servers = this.convertValues(source["servers"], ServerSummaryJSON);
	        this.statistics = this.convertValues(source["statistics"], ExecutionStatistics);
	        this.tasks = this.convertValues(source["tasks"], TaskCounts);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}



}

export namespace extension {

	export class HTTPEndpoint {
	    url?: string;
	    method: string;
	    location?: string;
	    allowAuthorization?: boolean;
	    appendPathSegment?: boolean;
	    queryKeys?: string[];

	    static createFrom(source: any = {}) {
	        return new HTTPEndpoint(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.method = source["method"];
	        this.location = source["location"];
	        this.allowAuthorization = source["allowAuthorization"];
	        this.appendPathSegment = source["appendPathSegment"];
	        this.queryKeys = source["queryKeys"];
	    }
	}
	export class BecomeIdentity {
	    method: string;
	    user: string;

	    static createFrom(source: any = {}) {
	        return new BecomeIdentity(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.method = source["method"];
	        this.user = source["user"];
	    }
	}
	export class Target {
	    address: string;
	    port: number;
	    user: string;

	    static createFrom(source: any = {}) {
	        return new Target(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.address = source["address"];
	        this.port = source["port"];
	        this.user = source["user"];
	    }
	}
	export class TextRoots {
	    target: Target;
	    roots: Record<string, string>;
	    become?: BecomeIdentity;

	    static createFrom(source: any = {}) {
	        return new TextRoots(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.target = this.convertValues(source["target"], Target);
	        this.roots = source["roots"];
	        this.become = this.convertValues(source["become"], BecomeIdentity);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ArtifactSource {
	    url: string;
	    sha256: string;
	    format: string;
	    redirectHosts?: string[];

	    static createFrom(source: any = {}) {
	        return new ArtifactSource(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.sha256 = source["sha256"];
	        this.format = source["format"];
	        this.redirectHosts = source["redirectHosts"];
	    }
	}
	export class ProbeEndpoint {
	    host: string;
	    port: number;
	    location: string;
	    tls?: boolean;

	    static createFrom(source: any = {}) {
	        return new ProbeEndpoint(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.location = source["location"];
	        this.tls = source["tls"];
	    }
	}
	export class CommandOptions {
	    port: number;
	    protocol: string;

	    static createFrom(source: any = {}) {
	        return new CommandOptions(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.port = source["port"];
	        this.protocol = source["protocol"];
	    }
	}
	export class Approval {
	    firewallPorts?: CommandOptions[];
	    serviceUnits?: Record<string, Array<string>>;
	    probeEndpoints?: Record<string, ProbeEndpoint>;
	    packages?: string[];
	    artifactSources?: Record<string, ArtifactSource>;
	    grants: string[];
	    // Go type: time
	    approvedAt: any;
	    textRoots?: TextRoots[];
	    httpEndpoints?: Record<string, HTTPEndpoint>;
	    commandProfiles?: string[];

	    static createFrom(source: any = {}) {
	        return new Approval(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.firewallPorts = this.convertValues(source["firewallPorts"], CommandOptions);
	        this.serviceUnits = source["serviceUnits"];
	        this.probeEndpoints = this.convertValues(source["probeEndpoints"], ProbeEndpoint, true);
	        this.packages = source["packages"];
	        this.artifactSources = this.convertValues(source["artifactSources"], ArtifactSource, true);
	        this.grants = source["grants"];
	        this.approvedAt = this.convertValues(source["approvedAt"], null);
	        this.textRoots = this.convertValues(source["textRoots"], TextRoots);
	        this.httpEndpoints = this.convertValues(source["httpEndpoints"], HTTPEndpoint, true);
	        this.commandProfiles = source["commandProfiles"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ApprovalScopes {
	    firewallPorts?: CommandOptions[];
	    serviceUnits?: Record<string, Array<string>>;
	    probeEndpoints?: Record<string, ProbeEndpoint>;
	    packages?: string[];
	    artifactSources?: Record<string, ArtifactSource>;
	    textRoots?: TextRoots[];
	    httpEndpoints?: Record<string, HTTPEndpoint>;
	    commandProfiles?: string[];

	    static createFrom(source: any = {}) {
	        return new ApprovalScopes(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.firewallPorts = this.convertValues(source["firewallPorts"], CommandOptions);
	        this.serviceUnits = source["serviceUnits"];
	        this.probeEndpoints = this.convertValues(source["probeEndpoints"], ProbeEndpoint, true);
	        this.packages = source["packages"];
	        this.artifactSources = this.convertValues(source["artifactSources"], ArtifactSource, true);
	        this.textRoots = this.convertValues(source["textRoots"], TextRoots);
	        this.httpEndpoints = this.convertValues(source["httpEndpoints"], HTTPEndpoint, true);
	        this.commandProfiles = source["commandProfiles"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class Example {
	    name: string;
	    args: Record<string, any>;

	    static createFrom(source: any = {}) {
	        return new Example(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.args = source["args"];
	    }
	}

	export class RuntimeSpec {
	    type: string;
	    entry: string;

	    static createFrom(source: any = {}) {
	        return new RuntimeSpec(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.entry = source["entry"];
	    }
	}
	export class Manifest {
	    apiVersion: string;
	    kind: string;
	    id: string;
	    version: string;
	    title: string;
	    description: string;
	    runtime: RuntimeSpec;
	    permissions: string[];
	    argsSchema: Record<string, any>;
	    examples: Example[];

	    static createFrom(source: any = {}) {
	        return new Manifest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.apiVersion = source["apiVersion"];
	        this.kind = source["kind"];
	        this.id = source["id"];
	        this.version = source["version"];
	        this.title = source["title"];
	        this.description = source["description"];
	        this.runtime = this.convertValues(source["runtime"], RuntimeSpec);
	        this.permissions = source["permissions"];
	        this.argsSchema = source["argsSchema"];
	        this.examples = this.convertValues(source["examples"], Example);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Pin {
	    version: string;
	    sha256: string;

	    static createFrom(source: any = {}) {
	        return new Pin(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.sha256 = source["sha256"];
	    }
	}
	export class PluginDraftIssue {
	    path: string;
	    message: string;

	    static createFrom(source: any = {}) {
	        return new PluginDraftIssue(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.message = source["message"];
	    }
	}



}

export namespace main {

	export class CronPreviewResult {
	    valid: boolean;
	    error?: string;
	    normalized?: string;
	    next_runs: string[];

	    static createFrom(source: any = {}) {
	        return new CronPreviewResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.valid = source["valid"];
	        this.error = source["error"];
	        this.normalized = source["normalized"];
	        this.next_runs = source["next_runs"];
	    }
	}
	export class DesktopProjectAutomation {
	    project_id: number;
	    interval_seconds: number;
	    next_run: number;
	    check_mode: boolean;
	    last_error?: string;
	    webhook_enabled: boolean;
	    webhook_url: string;
	    webhook_error?: string;

	    static createFrom(source: any = {}) {
	        return new DesktopProjectAutomation(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project_id = source["project_id"];
	        this.interval_seconds = source["interval_seconds"];
	        this.next_run = source["next_run"];
	        this.check_mode = source["check_mode"];
	        this.last_error = source["last_error"];
	        this.webhook_enabled = source["webhook_enabled"];
	        this.webhook_url = source["webhook_url"];
	        this.webhook_error = source["webhook_error"];
	    }
	}
	export class ExecutionOptions {
	    extra_vars?: string;
	    check_mode: boolean;
	    diff_mode: boolean;
	    concurrency: number;
	    limit: string;
	    tags: string;
	    skip_tags?: string;
	    task_timeout?: string;

	    static createFrom(source: any = {}) {
	        return new ExecutionOptions(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.extra_vars = source["extra_vars"];
	        this.check_mode = source["check_mode"];
	        this.diff_mode = source["diff_mode"];
	        this.concurrency = source["concurrency"];
	        this.limit = source["limit"];
	        this.tags = source["tags"];
	        this.skip_tags = source["skip_tags"];
	        this.task_timeout = source["task_timeout"];
	    }
	}
	export class LocalTerminalCapability {
	    supported: boolean;
	    platform: string;
	    backend: string;
	    shell?: string;
	    reason?: string;

	    static createFrom(source: any = {}) {
	        return new LocalTerminalCapability(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.platform = source["platform"];
	        this.backend = source["backend"];
	        this.shell = source["shell"];
	        this.reason = source["reason"];
	    }
	}
	export class NotificationChannelInput {
	    name: string;
	    kind: string;
	    enabled: boolean;
	    url: string;
	    secret: string;
	    clear_secret?: boolean;
	    bot_token: string;
	    chat_id: string;
	    base_url?: string;
	    headers?: Record<string, string>;

	    static createFrom(source: any = {}) {
	        return new NotificationChannelInput(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.enabled = source["enabled"];
	        this.url = source["url"];
	        this.secret = source["secret"];
	        this.clear_secret = source["clear_secret"];
	        this.bot_token = source["bot_token"];
	        this.chat_id = source["chat_id"];
	        this.base_url = source["base_url"];
	        this.headers = source["headers"];
	    }
	}
	export class NotificationChannelView {
	    id: number;
	    name: string;
	    kind: string;
	    enabled: boolean;
	    has_url: boolean;
	    url_preview: string;
	    has_secret: boolean;
	    has_token: boolean;
	    chat_id?: string;
	    header_keys?: string[];

	    static createFrom(source: any = {}) {
	        return new NotificationChannelView(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.enabled = source["enabled"];
	        this.has_url = source["has_url"];
	        this.url_preview = source["url_preview"];
	        this.has_secret = source["has_secret"];
	        this.has_token = source["has_token"];
	        this.chat_id = source["chat_id"];
	        this.header_keys = source["header_keys"];
	    }
	}
	export class PingResult {
	    success: boolean;
	    latency_ms: number;
	    error?: string;
	    ssh_stage?: string;

	    static createFrom(source: any = {}) {
	        return new PingResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.latency_ms = source["latency_ms"];
	        this.error = source["error"];
	        this.ssh_stage = source["ssh_stage"];
	    }
	}
	export class QuickConnectInput {
	    host: string;
	    port: number;
	    user: string;
	    auth_type: string;
	    password?: string;
	    key_path?: string;
	    key_passphrase?: string;
	    credential_id?: number;
	    trust_host_key?: boolean;
	    trusted_fingerprint?: string;
	    save_to_inventory?: boolean;
	    save_name?: string;
	    language?: string;

	    static createFrom(source: any = {}) {
	        return new QuickConnectInput(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.auth_type = source["auth_type"];
	        this.password = source["password"];
	        this.key_path = source["key_path"];
	        this.key_passphrase = source["key_passphrase"];
	        this.credential_id = source["credential_id"];
	        this.trust_host_key = source["trust_host_key"];
	        this.trusted_fingerprint = source["trusted_fingerprint"];
	        this.save_to_inventory = source["save_to_inventory"];
	        this.save_name = source["save_name"];
	        this.language = source["language"];
	    }
	}
	export class QuickConnectResult {
	    url?: string;
	    host_id: number;
	    name: string;
	    ip: string;
	    port: number;
	    user: string;
	    requires_trust?: boolean;
	    host_key_type?: string;
	    fingerprint?: string;

	    static createFrom(source: any = {}) {
	        return new QuickConnectResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.host_id = source["host_id"];
	        this.name = source["name"];
	        this.ip = source["ip"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.requires_trust = source["requires_trust"];
	        this.host_key_type = source["host_key_type"];
	        this.fingerprint = source["fingerprint"];
	    }
	}
	export class RoleDetail {
	    id: number;
	    name: string;
	    tasks_path: string;
	    vars_path: string;
	    // Go type: time
	    created_at: any;
	    tasks_content: string;
	    vars_content: string;
	    handlers_content: string;
	    templates_content: string;

	    static createFrom(source: any = {}) {
	        return new RoleDetail(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.tasks_path = source["tasks_path"];
	        this.vars_path = source["vars_path"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.tasks_content = source["tasks_content"];
	        this.vars_content = source["vars_content"];
	        this.handlers_content = source["handlers_content"];
	        this.templates_content = source["templates_content"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ScheduledTaskInput {
	    name: string;
	    enabled: boolean;
	    cron_expr: string;
	    target_type: string;
	    target_ref: string;
	    check_mode: boolean;
	    extra_vars: string;
	    misfire_policy: string;
	    notify_policy: string;
	    notify_desktop: boolean;
	    channel_ids: number[];

	    static createFrom(source: any = {}) {
	        return new ScheduledTaskInput(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.enabled = source["enabled"];
	        this.cron_expr = source["cron_expr"];
	        this.target_type = source["target_type"];
	        this.target_ref = source["target_ref"];
	        this.check_mode = source["check_mode"];
	        this.extra_vars = source["extra_vars"];
	        this.misfire_policy = source["misfire_policy"];
	        this.notify_policy = source["notify_policy"];
	        this.notify_desktop = source["notify_desktop"];
	        this.channel_ids = source["channel_ids"];
	    }
	}
	export class ScheduledTaskView {
	    id: number;
	    name: string;
	    enabled: boolean;
	    cron_expr: string;
	    target_type: string;
	    target_ref: string;
	    target_name: string;
	    check_mode: boolean;
	    extra_vars: string;
	    misfire_policy: string;
	    notify_policy: string;
	    notify_desktop: boolean;
	    channel_ids: number[];
	    next_run: number;
	    last_run_at: number;
	    last_execution_id: number;
	    last_status: string;
	    last_error: string;

	    static createFrom(source: any = {}) {
	        return new ScheduledTaskView(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.enabled = source["enabled"];
	        this.cron_expr = source["cron_expr"];
	        this.target_type = source["target_type"];
	        this.target_ref = source["target_ref"];
	        this.target_name = source["target_name"];
	        this.check_mode = source["check_mode"];
	        this.extra_vars = source["extra_vars"];
	        this.misfire_policy = source["misfire_policy"];
	        this.notify_policy = source["notify_policy"];
	        this.notify_desktop = source["notify_desktop"];
	        this.channel_ids = source["channel_ids"];
	        this.next_run = source["next_run"];
	        this.last_run_at = source["last_run_at"];
	        this.last_execution_id = source["last_execution_id"];
	        this.last_status = source["last_status"];
	        this.last_error = source["last_error"];
	    }
	}
	export class TerminalFileEntry {
	    name: string;
	    kind: string;
	    size: number;
	    // Go type: time
	    modified: any;

	    static createFrom(source: any = {}) {
	        return new TerminalFileEntry(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.size = source["size"];
	        this.modified = this.convertValues(source["modified"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TerminalDirectory {
	    path: string;
	    entries: TerminalFileEntry[];

	    static createFrom(source: any = {}) {
	        return new TerminalDirectory(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.entries = this.convertValues(source["entries"], TerminalFileEntry);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class TerminalHostMetrics {
	    supported: boolean;
	    cpu_percent: number;
	    mem_used_bytes: number;
	    mem_total_bytes: number;
	    mem_percent: number;
	    load1: string;
	    load5: string;
	    load15: string;
	    disk_used_bytes: number;
	    disk_total_bytes: number;
	    disk_percent: number;
	    net_rx_bps: number;
	    net_tx_bps: number;
	    uptime_sec: number;
	    sampled_at: string;
	    reason?: string;

	    static createFrom(source: any = {}) {
	        return new TerminalHostMetrics(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.cpu_percent = source["cpu_percent"];
	        this.mem_used_bytes = source["mem_used_bytes"];
	        this.mem_total_bytes = source["mem_total_bytes"];
	        this.mem_percent = source["mem_percent"];
	        this.load1 = source["load1"];
	        this.load5 = source["load5"];
	        this.load15 = source["load15"];
	        this.disk_used_bytes = source["disk_used_bytes"];
	        this.disk_total_bytes = source["disk_total_bytes"];
	        this.disk_percent = source["disk_percent"];
	        this.net_rx_bps = source["net_rx_bps"];
	        this.net_tx_bps = source["net_tx_bps"];
	        this.uptime_sec = source["uptime_sec"];
	        this.sampled_at = source["sampled_at"];
	        this.reason = source["reason"];
	    }
	}
	export class TerminalProxyState {
	    rules: util.SSHForwardStatus[];
	    route: util.SSHRouteHop[];
	    agentRequested: boolean;
	    agentForwarded: boolean;
	    agentError?: string;

	    static createFrom(source: any = {}) {
	        return new TerminalProxyState(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rules = this.convertValues(source["rules"], util.SSHForwardStatus);
	        this.route = this.convertValues(source["route"], util.SSHRouteHop);
	        this.agentRequested = source["agentRequested"];
	        this.agentForwarded = source["agentForwarded"];
	        this.agentError = source["agentError"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TerminalTextFile {
	    path: string;
	    content: string;
	    size: number;
	    // Go type: time
	    modified: any;
	    mode: number;

	    static createFrom(source: any = {}) {
	        return new TerminalTextFile(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.content = source["content"];
	        this.size = source["size"];
	        this.modified = this.convertValues(source["modified"], null);
	        this.mode = source["mode"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class TerminalTransfer {
	    id: string;
	    token: string;
	    direction: string;
	    name: string;
	    remote_path: string;
	    local_path: string;
	    phase: string;
	    transferred_bytes: number;
	    total_bytes: number;
	    files_done: number;
	    files_total: number;
	    speed_bps: number;
	    error?: string;
	    started_at: string;
	    updated_at: string;

	    static createFrom(source: any = {}) {
	        return new TerminalTransfer(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.token = source["token"];
	        this.direction = source["direction"];
	        this.name = source["name"];
	        this.remote_path = source["remote_path"];
	        this.local_path = source["local_path"];
	        this.phase = source["phase"];
	        this.transferred_bytes = source["transferred_bytes"];
	        this.total_bytes = source["total_bytes"];
	        this.files_done = source["files_done"];
	        this.files_total = source["files_total"];
	        this.speed_bps = source["speed_bps"];
	        this.error = source["error"];
	        this.started_at = source["started_at"];
	        this.updated_at = source["updated_at"];
	    }
	}

}

export namespace plugins {

	export class HostDisk {
	    name: string;
	    size_bytes: number;
	    type: string;

	    static createFrom(source: any = {}) {
	        return new HostDisk(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.size_bytes = source["size_bytes"];
	        this.type = source["type"];
	    }
	}
	export class HostNetwork {
	    name: string;
	    mac: string;
	    state: string;

	    static createFrom(source: any = {}) {
	        return new HostNetwork(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.mac = source["mac"];
	        this.state = source["state"];
	    }
	}
	export class HostMount {
	    device: string;
	    path: string;
	    size_mib: number;
	    free_mib: number;

	    static createFrom(source: any = {}) {
	        return new HostMount(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.device = source["device"];
	        this.path = source["path"];
	        this.size_mib = source["size_mib"];
	        this.free_mib = source["free_mib"];
	    }
	}
	export class HostFacts {
	    os: string;
	    hostname: string;
	    architecture: string;
	    kernel: string;
	    cpu_model: string;
	    logical_cpus: number;
	    memory_mib: number;
	    disks: HostDisk[];
	    mounts: HostMount[];
	    interfaces: HostNetwork[];

	    static createFrom(source: any = {}) {
	        return new HostFacts(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.os = source["os"];
	        this.hostname = source["hostname"];
	        this.architecture = source["architecture"];
	        this.kernel = source["kernel"];
	        this.cpu_model = source["cpu_model"];
	        this.logical_cpus = source["logical_cpus"];
	        this.memory_mib = source["memory_mib"];
	        this.disks = this.convertValues(source["disks"], HostDisk);
	        this.mounts = this.convertValues(source["mounts"], HostMount);
	        this.interfaces = this.convertValues(source["interfaces"], HostNetwork);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}


}

export namespace sdk {

	export class AssetHostKeyStatus {
	    host_id: number;
	    name?: string;
	    ip: string;
	    port: number;
	    user: string;
	    status: string;
	    key_type?: string;
	    fingerprint?: string;
	    error?: string;

	    static createFrom(source: any = {}) {
	        return new AssetHostKeyStatus(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host_id = source["host_id"];
	        this.name = source["name"];
	        this.ip = source["ip"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.status = source["status"];
	        this.key_type = source["key_type"];
	        this.fingerprint = source["fingerprint"];
	        this.error = source["error"];
	    }
	}
	export class AssetHostKeyTrustInput {
	    host_id: number;
	    fingerprint: string;

	    static createFrom(source: any = {}) {
	        return new AssetHostKeyTrustInput(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host_id = source["host_id"];
	        this.fingerprint = source["fingerprint"];
	    }
	}
	export class AssetImportResult {
	    added: number;
	    skipped: number;

	    static createFrom(source: any = {}) {
	        return new AssetImportResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.added = source["added"];
	        this.skipped = source["skipped"];
	    }
	}
	export class AuditPlanDocument {
	    id: number;
	    name: string;
	    source: string;
	    pins: Record<string, string>;

	    static createFrom(source: any = {}) {
	        return new AuditPlanDocument(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.source = source["source"];
	        this.pins = source["pins"];
	    }
	}
	export class AuditPlanRelease {
	    id: number;
	    plan_id: number;
	    name: string;
	    digest: string;

	    static createFrom(source: any = {}) {
	        return new AuditPlanRelease(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.plan_id = source["plan_id"];
	        this.name = source["name"];
	        this.digest = source["digest"];
	    }
	}
	export class AuditPlanSummary {
	    id: number;
	    name: string;

	    static createFrom(source: any = {}) {
	        return new AuditPlanSummary(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	    }
	}
	export class AutoRespondRule {
	    scope_type: string;
	    scope_id?: number;
	    id: string;
	    name: string;
	    pattern: string;
	    is_regex: boolean;
	    action_type: string;
	    response_text?: string;
	    secret_ref?: number;
	    command_id?: string;
	    append_enter: boolean;
	    one_shot: boolean;
	    cooldown_ms: number;
	    enabled: boolean;

	    static createFrom(source: any = {}) {
	        return new AutoRespondRule(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scope_type = source["scope_type"];
	        this.scope_id = source["scope_id"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.pattern = source["pattern"];
	        this.is_regex = source["is_regex"];
	        this.action_type = source["action_type"];
	        this.response_text = source["response_text"];
	        this.secret_ref = source["secret_ref"];
	        this.command_id = source["command_id"];
	        this.append_enter = source["append_enter"];
	        this.one_shot = source["one_shot"];
	        this.cooldown_ms = source["cooldown_ms"];
	        this.enabled = source["enabled"];
	    }
	}
	export class DiscoveryCandidate {
	    ip: string;
	    port: number;

	    static createFrom(source: any = {}) {
	        return new DiscoveryCandidate(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ip = source["ip"];
	        this.port = source["port"];
	    }
	}
	export class DiscoveryResult {
	    checked: number;
	    candidates: DiscoveryCandidate[];

	    static createFrom(source: any = {}) {
	        return new DiscoveryResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.checked = source["checked"];
	        this.candidates = this.convertValues(source["candidates"], DiscoveryCandidate);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Execution {
	    id: number;
	    project_id: number;
	    status: string;
	    summary: string;
	    log_path: string;
	    // Go type: time
	    started_at: any;
	    // Go type: time
	    ended_at?: any;
	    // Go type: time
	    created_at: any;
	    trigger_source?: string;
	    scheduled_task_id?: number;
	    scheduled_task_name?: string;

	    static createFrom(source: any = {}) {
	        return new Execution(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.project_id = source["project_id"];
	        this.status = source["status"];
	        this.summary = source["summary"];
	        this.log_path = source["log_path"];
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.ended_at = this.convertValues(source["ended_at"], null);
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.trigger_source = source["trigger_source"];
	        this.scheduled_task_id = source["scheduled_task_id"];
	        this.scheduled_task_name = source["scheduled_task_name"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Progress {
	    phase?: string;
	    execution_id: number;
	    task_id?: string;
	    timestamp?: string;
	    type: string;
	    play?: string;
	    task?: string;
	    host?: string;
	    asset_id?: number;
	    host_name?: string;
	    host_port?: number;
	    host_user?: string;
	    status?: string;
	    line?: string;
	    err?: string;
	    diff?: string;

	    static createFrom(source: any = {}) {
	        return new Progress(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.phase = source["phase"];
	        this.execution_id = source["execution_id"];
	        this.task_id = source["task_id"];
	        this.timestamp = source["timestamp"];
	        this.type = source["type"];
	        this.play = source["play"];
	        this.task = source["task"];
	        this.host = source["host"];
	        this.asset_id = source["asset_id"];
	        this.host_name = source["host_name"];
	        this.host_port = source["host_port"];
	        this.host_user = source["host_user"];
	        this.status = source["status"];
	        this.line = source["line"];
	        this.err = source["err"];
	        this.diff = source["diff"];
	    }
	}
	export class ExecutionDetails {
	    events: Progress[];
	    truncated: boolean;
	    partial?: boolean;
	    saved_at?: string;
	    report?: executor.ExecutionSummaryJSON;

	    static createFrom(source: any = {}) {
	        return new ExecutionDetails(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.events = this.convertValues(source["events"], Progress);
	        this.truncated = source["truncated"];
	        this.partial = source["partial"];
	        this.saved_at = source["saved_at"];
	        this.report = this.convertValues(source["report"], executor.ExecutionSummaryJSON);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ExecutionHistoryPage {
	    records: Execution[];
	    status_counts: Record<string, number>;
	    page: number;
	    page_size: number;

	    static createFrom(source: any = {}) {
	        return new ExecutionHistoryPage(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.records = this.convertValues(source["records"], Execution);
	        this.status_counts = source["status_counts"];
	        this.page = source["page"];
	        this.page_size = source["page_size"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class FleetKite {


	    static createFrom(source: any = {}) {
	        return new FleetKite(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);

	    }
	}
	export class GlobalConfig {
	    default_port: number;
	    default_user: string;
	    default_password: string;
	    default_key_path: string;
	    default_become: boolean;
	    default_become_method: string;
	    default_become_user: string;
	    log_level: string;
	    log_file: string;
	    workspace_dir: string;
	    concurrency: number;
	    timeout_seconds: number;

	    static createFrom(source: any = {}) {
	        return new GlobalConfig(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.default_port = source["default_port"];
	        this.default_user = source["default_user"];
	        this.default_password = source["default_password"];
	        this.default_key_path = source["default_key_path"];
	        this.default_become = source["default_become"];
	        this.default_become_method = source["default_become_method"];
	        this.default_become_user = source["default_become_user"];
	        this.log_level = source["log_level"];
	        this.log_file = source["log_file"];
	        this.workspace_dir = source["workspace_dir"];
	        this.concurrency = source["concurrency"];
	        this.timeout_seconds = source["timeout_seconds"];
	    }
	}
	export class Group {
	    id: number;
	    name: string;
	    vars: string;
	    // Go type: time
	    created_at: any;

	    static createFrom(source: any = {}) {
	        return new Group(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.vars = source["vars"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Host {
	    id: number;
	    name: string;
	    notes: string;
	    profile_os?: string;
	    ip: string;
	    port: number;
	    user: string;
	    password?: string;
	    keep_password?: boolean;
	    has_password?: boolean;
	    auth_mode?: string;
	    credential_id?: number;
	    ssh_user?: string;
	    key_path: string;
	    groups: number[];
	    vars: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;

	    static createFrom(source: any = {}) {
	        return new Host(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.notes = source["notes"];
	        this.profile_os = source["profile_os"];
	        this.ip = source["ip"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.password = source["password"];
	        this.keep_password = source["keep_password"];
	        this.has_password = source["has_password"];
	        this.auth_mode = source["auth_mode"];
	        this.credential_id = source["credential_id"];
	        this.ssh_user = source["ssh_user"];
	        this.key_path = source["key_path"];
	        this.groups = source["groups"];
	        this.vars = source["vars"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class HostProfile {
	    collected_at: string;
	    facts: plugins.HostFacts;

	    static createFrom(source: any = {}) {
	        return new HostProfile(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.collected_at = source["collected_at"];
	        this.facts = this.convertValues(source["facts"], plugins.HostFacts);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class InventoryImportConfirmRequest {
	    source_path: string;
	    source_hash: string;
	    format?: string;
	    selected_keys?: string[];
	    has_selection?: boolean;

	    static createFrom(source: any = {}) {
	        return new InventoryImportConfirmRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source_path = source["source_path"];
	        this.source_hash = source["source_hash"];
	        this.format = source["format"];
	        this.selected_keys = source["selected_keys"];
	        this.has_selection = source["has_selection"];
	    }
	}
	export class InventoryImportGroupPreview {
	    name: string;
	    host_count: number;
	    direct_hosts: string[];
	    inherited_hosts: string[];
	    children: string[];
	    parents: string[];
	    already_exists: boolean;
	    has_vars: boolean;
	    vars?: string;

	    static createFrom(source: any = {}) {
	        return new InventoryImportGroupPreview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.host_count = source["host_count"];
	        this.direct_hosts = source["direct_hosts"];
	        this.inherited_hosts = source["inherited_hosts"];
	        this.children = source["children"];
	        this.parents = source["parents"];
	        this.already_exists = source["already_exists"];
	        this.has_vars = source["has_vars"];
	        this.vars = source["vars"];
	    }
	}
	export class InventoryImportHostPreview {
	    entry_key: string;
	    alias: string;
	    ip: string;
	    port: number;
	    effective_port: number;
	    user: string;
	    key_path: string;
	    auth_mode: string;
	    groups: string[];
	    status: string;
	    reason?: string;
	    issue_code?: string;
	    line?: number;
	    password_ignored?: boolean;

	    static createFrom(source: any = {}) {
	        return new InventoryImportHostPreview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.entry_key = source["entry_key"];
	        this.alias = source["alias"];
	        this.ip = source["ip"];
	        this.port = source["port"];
	        this.effective_port = source["effective_port"];
	        this.user = source["user"];
	        this.key_path = source["key_path"];
	        this.auth_mode = source["auth_mode"];
	        this.groups = source["groups"];
	        this.status = source["status"];
	        this.reason = source["reason"];
	        this.issue_code = source["issue_code"];
	        this.line = source["line"];
	        this.password_ignored = source["password_ignored"];
	    }
	}
	export class InventoryImportIssue {
	    severity: string;
	    scope: string;
	    target: string;
	    line?: number;
	    code: string;
	    message: string;

	    static createFrom(source: any = {}) {
	        return new InventoryImportIssue(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.severity = source["severity"];
	        this.scope = source["scope"];
	        this.target = source["target"];
	        this.line = source["line"];
	        this.code = source["code"];
	        this.message = source["message"];
	    }
	}
	export class InventoryImportSummary {
	    total_entries: number;
	    importable: number;
	    duplicates: number;
	    blocked: number;
	    groups_total: number;
	    groups_new: number;
	    groups_existing: number;
	    warnings: number;

	    static createFrom(source: any = {}) {
	        return new InventoryImportSummary(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total_entries = source["total_entries"];
	        this.importable = source["importable"];
	        this.duplicates = source["duplicates"];
	        this.blocked = source["blocked"];
	        this.groups_total = source["groups_total"];
	        this.groups_new = source["groups_new"];
	        this.groups_existing = source["groups_existing"];
	        this.warnings = source["warnings"];
	    }
	}
	export class InventoryImportPreview {
	    source_path: string;
	    source_name: string;
	    source_hash: string;
	    format: string;
	    summary: InventoryImportSummary;
	    groups: InventoryImportGroupPreview[];
	    hosts: InventoryImportHostPreview[];
	    issues: InventoryImportIssue[];

	    static createFrom(source: any = {}) {
	        return new InventoryImportPreview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source_path = source["source_path"];
	        this.source_name = source["source_name"];
	        this.source_hash = source["source_hash"];
	        this.format = source["format"];
	        this.summary = this.convertValues(source["summary"], InventoryImportSummary);
	        this.groups = this.convertValues(source["groups"], InventoryImportGroupPreview);
	        this.hosts = this.convertValues(source["hosts"], InventoryImportHostPreview);
	        this.issues = this.convertValues(source["issues"], InventoryImportIssue);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class InventoryImportResult {
	    added_hosts: number;
	    skipped_duplicates: number;
	    blocked_entries: number;
	    created_groups: number;
	    reused_groups: number;
	    created_group_names?: string[];
	    issues?: InventoryImportIssue[];

	    static createFrom(source: any = {}) {
	        return new InventoryImportResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.added_hosts = source["added_hosts"];
	        this.skipped_duplicates = source["skipped_duplicates"];
	        this.blocked_entries = source["blocked_entries"];
	        this.created_groups = source["created_groups"];
	        this.reused_groups = source["reused_groups"];
	        this.created_group_names = source["created_group_names"];
	        this.issues = this.convertValues(source["issues"], InventoryImportIssue);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class ManagedPlugin {
	    info: workflow.PluginInfo;
	    approval?: extension.Approval;
	    upgradeProjects?: number[];

	    static createFrom(source: any = {}) {
	        return new ManagedPlugin(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.info = this.convertValues(source["info"], workflow.PluginInfo);
	        this.approval = this.convertValues(source["approval"], extension.Approval);
	        this.upgradeProjects = source["upgradeProjects"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Play {
	    id: number;
	    playbook_id: number;
	    name: string;
	    hosts: string;
	    vars: string;
	    order: number;

	    static createFrom(source: any = {}) {
	        return new Play(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.playbook_id = source["playbook_id"];
	        this.name = source["name"];
	        this.hosts = source["hosts"];
	        this.vars = source["vars"];
	        this.order = source["order"];
	    }
	}
	export class PluginApprovalAsset {
	    id: number;
	    name: string;
	    groups: number[];
	    target: extension.Target;
	    issue?: string;

	    static createFrom(source: any = {}) {
	        return new PluginApprovalAsset(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.groups = source["groups"];
	        this.target = this.convertValues(source["target"], extension.Target);
	        this.issue = source["issue"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PluginApprovalGroup {
	    id: number;
	    name: string;

	    static createFrom(source: any = {}) {
	        return new PluginApprovalGroup(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	    }
	}
	export class PluginApprovalInventory {
	    hosts: PluginApprovalAsset[];
	    groups: PluginApprovalGroup[];

	    static createFrom(source: any = {}) {
	        return new PluginApprovalInventory(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hosts = this.convertValues(source["hosts"], PluginApprovalAsset);
	        this.groups = this.convertValues(source["groups"], PluginApprovalGroup);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PluginProject {
	    id: number;
	    name: string;
	    pins: Record<string, extension.Pin>;
	    lockError?: string;

	    static createFrom(source: any = {}) {
	        return new PluginProject(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.pins = this.convertValues(source["pins"], extension.Pin, true);
	        this.lockError = source["lockError"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PluginManagement {
	    plugins: ManagedPlugin[];
	    projects: PluginProject[];

	    static createFrom(source: any = {}) {
	        return new PluginManagement(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.plugins = this.convertValues(source["plugins"], ManagedPlugin);
	        this.projects = this.convertValues(source["projects"], PluginProject);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}


	export class Project {
	    missing_plugins?: string[];
	    id: number;
	    name: string;
	    config: string;
	    inventory_id: number;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	    bundle_directory?: string;

	    static createFrom(source: any = {}) {
	        return new Project(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.missing_plugins = source["missing_plugins"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.config = source["config"];
	        this.inventory_id = source["inventory_id"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	        this.bundle_directory = source["bundle_directory"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ProjectCheckIssue {
	    location: string;
	    severity: string;
	    message: string;

	    static createFrom(source: any = {}) {
	        return new ProjectCheckIssue(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.location = source["location"];
	        this.severity = source["severity"];
	        this.message = source["message"];
	    }
	}
	export class ProjectCheckReport {
	    checked: number;
	    issues: ProjectCheckIssue[];
	    addedPermissions: string[];
	    approved: boolean;

	    static createFrom(source: any = {}) {
	        return new ProjectCheckReport(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.checked = source["checked"];
	        this.issues = this.convertValues(source["issues"], ProjectCheckIssue);
	        this.addedPermissions = source["addedPermissions"];
	        this.approved = source["approved"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ProjectPluginCatalogue {
	    plugins: workflow.PluginInfo[];
	    missing: string[];
	    available?: workflow.PluginInfo[];

	    static createFrom(source: any = {}) {
	        return new ProjectPluginCatalogue(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.plugins = this.convertValues(source["plugins"], workflow.PluginInfo);
	        this.missing = source["missing"];
	        this.available = this.convertValues(source["available"], workflow.PluginInfo);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ProjectRoleFiles {
	    tasks_content: string;
	    vars_content: string;
	    handlers_content: string;
	    templates_content: string;

	    static createFrom(source: any = {}) {
	        return new ProjectRoleFiles(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tasks_content = source["tasks_content"];
	        this.vars_content = source["vars_content"];
	        this.handlers_content = source["handlers_content"];
	        this.templates_content = source["templates_content"];
	    }
	}
	export class ProjectTaskFileEntry {
	    path: string;
	    source: string;
	    exists: boolean;
	    referenced: boolean;
	    location: string;

	    static createFrom(source: any = {}) {
	        return new ProjectTaskFileEntry(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.source = source["source"];
	        this.exists = source["exists"];
	        this.referenced = source["referenced"];
	        this.location = source["location"];
	    }
	}
	export class QuickCommand {
	    scope_type: string;
	    scope_id?: number;
	    id: string;
	    name: string;
	    command: string;
	    category: string;
	    tags: string[];
	    exec_mode: string;
	    risk_level: string;
	    pinned: boolean;
	    pin_order: number;
	    use_count: number;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;

	    static createFrom(source: any = {}) {
	        return new QuickCommand(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scope_type = source["scope_type"];
	        this.scope_id = source["scope_id"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.command = source["command"];
	        this.category = source["category"];
	        this.tags = source["tags"];
	        this.exec_mode = source["exec_mode"];
	        this.risk_level = source["risk_level"];
	        this.pinned = source["pinned"];
	        this.pin_order = source["pin_order"];
	        this.use_count = source["use_count"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Role {
	    id: number;
	    name: string;
	    tasks_path: string;
	    vars_path: string;
	    // Go type: time
	    created_at: any;

	    static createFrom(source: any = {}) {
	        return new Role(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.tasks_path = source["tasks_path"];
	        this.vars_path = source["vars_path"];
	        this.created_at = this.convertValues(source["created_at"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class RoleFileChange {
	    section: string;
	    path: string;
	    base: string;
	    content: string;
	    missing: boolean;

	    static createFrom(source: any = {}) {
	        return new RoleFileChange(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.section = source["section"];
	        this.path = source["path"];
	        this.base = source["base"];
	        this.content = source["content"];
	        this.missing = source["missing"];
	    }
	}
	export class RoleFileEntry {
	    section: string;
	    path: string;
	    is_entry: boolean;

	    static createFrom(source: any = {}) {
	        return new RoleFileEntry(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.section = source["section"];
	        this.path = source["path"];
	        this.is_entry = source["is_entry"];
	    }
	}
	export class SSHCredential {
	    id: number;
	    name: string;
	    user: string;
	    method: string;
	    key_path: string;
	    linked_hosts: number;
	    use_ssh_agent: boolean;
	    has_key_passphrase: boolean;

	    static createFrom(source: any = {}) {
	        return new SSHCredential(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.user = source["user"];
	        this.method = source["method"];
	        this.key_path = source["key_path"];
	        this.linked_hosts = source["linked_hosts"];
	        this.use_ssh_agent = source["use_ssh_agent"];
	        this.has_key_passphrase = source["has_key_passphrase"];
	    }
	}
	export class SSHCredentialInput {
	    name: string;
	    user: string;
	    method: string;
	    password: string;
	    key_path: string;
	    key_passphrase: string;
	    clear_key_passphrase: boolean;
	    use_ssh_agent: boolean;

	    static createFrom(source: any = {}) {
	        return new SSHCredentialInput(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.user = source["user"];
	        this.method = source["method"];
	        this.password = source["password"];
	        this.key_path = source["key_path"];
	        this.key_passphrase = source["key_passphrase"];
	        this.clear_key_passphrase = source["clear_key_passphrase"];
	        this.use_ssh_agent = source["use_ssh_agent"];
	    }
	}
	export class SSHProxyInput {
	    protocol: string;
	    address: string;
	    username: string;
	    password: string;
	    keep_password: boolean;
	    jump_host_id: number;

	    static createFrom(source: any = {}) {
	        return new SSHProxyInput(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.protocol = source["protocol"];
	        this.address = source["address"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.keep_password = source["keep_password"];
	        this.jump_host_id = source["jump_host_id"];
	    }
	}
	export class SSHProxySettings {
	    protocol: string;
	    address: string;
	    username: string;
	    has_password: boolean;
	    jump_host_id?: number;

	    static createFrom(source: any = {}) {
	        return new SSHProxySettings(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.protocol = source["protocol"];
	        this.address = source["address"];
	        this.username = source["username"];
	        this.has_password = source["has_password"];
	        this.jump_host_id = source["jump_host_id"];
	    }
	}
	export class TargetPreview {
	    source: string;
	    pattern: string;
	    total: number;
	    matched: number;
	    groups: string[];
	    unmatched: string[];

	    static createFrom(source: any = {}) {
	        return new TargetPreview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.pattern = source["pattern"];
	        this.total = source["total"];
	        this.matched = source["matched"];
	        this.groups = source["groups"];
	        this.unmatched = source["unmatched"];
	    }
	}
	export class Task {
	    id: number;
	    playbook_id: number;
	    play_id?: number;
	    name: string;
	    action_type: string;
	    action_args: string;
	    when?: string;
	    tags?: string;
	    loop?: string;
	    retries?: number;
	    delay?: number;
	    ignore_errors?: boolean;
	    order: number;

	    static createFrom(source: any = {}) {
	        return new Task(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.playbook_id = source["playbook_id"];
	        this.play_id = source["play_id"];
	        this.name = source["name"];
	        this.action_type = source["action_type"];
	        this.action_args = source["action_args"];
	        this.when = source["when"];
	        this.tags = source["tags"];
	        this.loop = source["loop"];
	        this.retries = source["retries"];
	        this.delay = source["delay"];
	        this.ignore_errors = source["ignore_errors"];
	        this.order = source["order"];
	    }
	}
	export class TerminalMacroStep {
	    id: string;
	    expect?: string;
	    is_regex: boolean;
	    action_type: string;
	    send_text?: string;
	    secret_ref?: number;
	    command_id?: string;
	    append_enter: boolean;
	    delay_ms?: number;
	    timeout_sec: number;

	    static createFrom(source: any = {}) {
	        return new TerminalMacroStep(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.expect = source["expect"];
	        this.is_regex = source["is_regex"];
	        this.action_type = source["action_type"];
	        this.send_text = source["send_text"];
	        this.secret_ref = source["secret_ref"];
	        this.command_id = source["command_id"];
	        this.append_enter = source["append_enter"];
	        this.delay_ms = source["delay_ms"];
	        this.timeout_sec = source["timeout_sec"];
	    }
	}
	export class TerminalMacro {
	    scope_type: string;
	    scope_id?: number;
	    id: string;
	    name: string;
	    shortcut?: string;
	    run_on_connect: boolean;
	    steps: TerminalMacroStep[];
	    enabled: boolean;

	    static createFrom(source: any = {}) {
	        return new TerminalMacro(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scope_type = source["scope_type"];
	        this.scope_id = source["scope_id"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.shortcut = source["shortcut"];
	        this.run_on_connect = source["run_on_connect"];
	        this.steps = this.convertValues(source["steps"], TerminalMacroStep);
	        this.enabled = source["enabled"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class TerminalStep {
	    prompt: string;
	    reply: string;
	    secret: boolean;
	    timeout: number;

	    static createFrom(source: any = {}) {
	        return new TerminalStep(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.prompt = source["prompt"];
	        this.reply = source["reply"];
	        this.secret = source["secret"];
	        this.timeout = source["timeout"];
	    }
	}
	export class TerminalPreset {
	    id: string;
	    name: string;
	    command: string;
	    steps: TerminalStep[];

	    static createFrom(source: any = {}) {
	        return new TerminalPreset(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.command = source["command"];
	        this.steps = this.convertValues(source["steps"], TerminalStep);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace securityaudit {
	export class AuditChange {
	    host_id: number;
	    id: string;
	    state: string;

	    static createFrom(source: any = {}) {
	        return new AuditChange(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host_id = source["host_id"];
	        this.id = source["id"];
	        this.state = source["state"];
	    }
	}
	export class AuditComparison {
	    previous_id: number;
	    changes: AuditChange[];

	    static createFrom(source: any = {}) {
	        return new AuditComparison(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.previous_id = source["previous_id"];
	        this.changes = this.convertValues(source["changes"], AuditChange);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AuditPolicy {
	    disabled_checks: string[];
	    allowed_ports: number[];
	    ssh_bruteforce_high: number;
	    ssh_bruteforce_medium: number;
	    disk_high_percent: number;
	    disk_medium_percent: number;
	    mem_high_percent: number;
	    mem_medium_percent: number;
	    high_cpu_percent: number;
	    exposed_ports_medium_count: number;

	    static createFrom(source: any = {}) {
	        return new AuditPolicy(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.disabled_checks = source["disabled_checks"];
	        this.allowed_ports = source["allowed_ports"];
	        this.ssh_bruteforce_high = source["ssh_bruteforce_high"];
	        this.ssh_bruteforce_medium = source["ssh_bruteforce_medium"];
	        this.disk_high_percent = source["disk_high_percent"];
	        this.disk_medium_percent = source["disk_medium_percent"];
	        this.mem_high_percent = source["mem_high_percent"];
	        this.mem_medium_percent = source["mem_medium_percent"];
	        this.high_cpu_percent = source["high_cpu_percent"];
	        this.exposed_ports_medium_count = source["exposed_ports_medium_count"];
	    }
	}
	export class Finding {
	    check_id?: string;
	    dimension?: string;
	    status?: string;
	    id: string;
	    category: string;
	    severity: string;
	    title_key: string;
	    title: string;
	    summary: string;
	    evidence: string;
	    recommendation: string;
	    remediation_template?: string;

	    static createFrom(source: any = {}) {
	        return new Finding(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.check_id = source["check_id"];
	        this.dimension = source["dimension"];
	        this.status = source["status"];
	        this.id = source["id"];
	        this.category = source["category"];
	        this.severity = source["severity"];
	        this.title_key = source["title_key"];
	        this.title = source["title"];
	        this.summary = source["summary"];
	        this.evidence = source["evidence"];
	        this.recommendation = source["recommendation"];
	        this.remediation_template = source["remediation_template"];
	    }
	}
	export class HostReport {
	    security_score?: number;
	    health_score?: number;
	    score_version?: string;
	    score_unavailable?: boolean;
	    completed_checks?: number;
	    applicable_checks?: number;
	    host_id: number;
	    name: string;
	    ip: string;
	    port: number;
	    user: string;
	    status: string;
	    error?: string;
	    os?: string;
	    hostname?: string;
	    score: number;
	    grade: string;
	    high_count: number;
	    medium_count: number;
	    low_count: number;
	    info_count: number;
	    pass_count: number;
	    findings: Finding[];

	    static createFrom(source: any = {}) {
	        return new HostReport(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.security_score = source["security_score"];
	        this.health_score = source["health_score"];
	        this.score_version = source["score_version"];
	        this.score_unavailable = source["score_unavailable"];
	        this.completed_checks = source["completed_checks"];
	        this.applicable_checks = source["applicable_checks"];
	        this.host_id = source["host_id"];
	        this.name = source["name"];
	        this.ip = source["ip"];
	        this.port = source["port"];
	        this.user = source["user"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.os = source["os"];
	        this.hostname = source["hostname"];
	        this.score = source["score"];
	        this.grade = source["grade"];
	        this.high_count = source["high_count"];
	        this.medium_count = source["medium_count"];
	        this.low_count = source["low_count"];
	        this.info_count = source["info_count"];
	        this.pass_count = source["pass_count"];
	        this.findings = this.convertValues(source["findings"], Finding);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Report {
	    score_unavailable?: boolean;
	    scored_hosts?: number;
	    release_id?: number;
	    release_digest?: string;
	    comparison?: AuditComparison;
	    id: number;
	    trigger_source: string;
	    source_type?: string;
	    playbook_id?: number;
	    playbook_name?: string;
	    audit_protocol?: number;
	    plan_sha256?: string;
	    plugin_digests?: Record<string, string>;
	    scheduled_task_id?: number;
	    scheduled_task_name?: string;
	    target_summary: string;
	    started_at: string;
	    ended_at: string;
	    duration_ms: number;
	    status: string;
	    total_hosts: number;
	    scanned_hosts: number;
	    unreachable_hosts: number;
	    average_score: number;
	    high_count: number;
	    medium_count: number;
	    low_count: number;
	    info_count: number;
	    pass_count: number;
	    top_risks: string[];
	    hosts: HostReport[];

	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.score_unavailable = source["score_unavailable"];
	        this.scored_hosts = source["scored_hosts"];
	        this.release_id = source["release_id"];
	        this.release_digest = source["release_digest"];
	        this.comparison = this.convertValues(source["comparison"], AuditComparison);
	        this.id = source["id"];
	        this.trigger_source = source["trigger_source"];
	        this.source_type = source["source_type"];
	        this.playbook_id = source["playbook_id"];
	        this.playbook_name = source["playbook_name"];
	        this.audit_protocol = source["audit_protocol"];
	        this.plan_sha256 = source["plan_sha256"];
	        this.plugin_digests = source["plugin_digests"];
	        this.scheduled_task_id = source["scheduled_task_id"];
	        this.scheduled_task_name = source["scheduled_task_name"];
	        this.target_summary = source["target_summary"];
	        this.started_at = source["started_at"];
	        this.ended_at = source["ended_at"];
	        this.duration_ms = source["duration_ms"];
	        this.status = source["status"];
	        this.total_hosts = source["total_hosts"];
	        this.scanned_hosts = source["scanned_hosts"];
	        this.unreachable_hosts = source["unreachable_hosts"];
	        this.average_score = source["average_score"];
	        this.high_count = source["high_count"];
	        this.medium_count = source["medium_count"];
	        this.low_count = source["low_count"];
	        this.info_count = source["info_count"];
	        this.pass_count = source["pass_count"];
	        this.top_risks = source["top_risks"];
	        this.hosts = this.convertValues(source["hosts"], HostReport);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
}

export namespace store {
	export class ProjectActivity {
	    project_id: number;
	    pinned: boolean;
	    last_status: string;
	    schedule_count: number;

	    static createFrom(source: any = {}) {
	        return new ProjectActivity(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project_id = source["project_id"];
	        this.pinned = source["pinned"];
	        this.last_status = source["last_status"];
	        this.schedule_count = source["schedule_count"];
	    }
	}
	export class SecurityAuditReportSummary {
	    release_id?: number;
	    id: number;
	    trigger_source: string;
	    source_type?: string;
	    playbook_id?: number;
	    playbook_name?: string;
	    scheduled_task_id?: number;
	    scheduled_task_name?: string;
	    target_summary: string;
	    status: string;
	    total_hosts: number;
	    scanned_hosts: number;
	    unreachable_hosts: number;
	    average_score: number;
	    high_count: number;
	    medium_count: number;
	    low_count: number;
	    info_count: number;
	    pass_count: number;
	    duration_ms: number;
	    started_at: string;
	    ended_at: string;
	    created_at: string;

	    static createFrom(source: any = {}) {
	        return new SecurityAuditReportSummary(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.release_id = source["release_id"];
	        this.id = source["id"];
	        this.trigger_source = source["trigger_source"];
	        this.source_type = source["source_type"];
	        this.playbook_id = source["playbook_id"];
	        this.playbook_name = source["playbook_name"];
	        this.scheduled_task_id = source["scheduled_task_id"];
	        this.scheduled_task_name = source["scheduled_task_name"];
	        this.target_summary = source["target_summary"];
	        this.status = source["status"];
	        this.total_hosts = source["total_hosts"];
	        this.scanned_hosts = source["scanned_hosts"];
	        this.unreachable_hosts = source["unreachable_hosts"];
	        this.average_score = source["average_score"];
	        this.high_count = source["high_count"];
	        this.medium_count = source["medium_count"];
	        this.low_count = source["low_count"];
	        this.info_count = source["info_count"];
	        this.pass_count = source["pass_count"];
	        this.duration_ms = source["duration_ms"];
	        this.started_at = source["started_at"];
	        this.ended_at = source["ended_at"];
	        this.created_at = source["created_at"];
	    }
	}
}

export namespace util {

	export class SSHAgentKey {
	    fingerprint: string;
	    comment: string;

	    static createFrom(source: any = {}) {
	        return new SSHAgentKey(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fingerprint = source["fingerprint"];
	        this.comment = source["comment"];
	    }
	}
	export class SSHAgentStatus {
	    available: boolean;
	    keys: SSHAgentKey[];
	    error?: string;

	    static createFrom(source: any = {}) {
	        return new SSHAgentStatus(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.keys = this.convertValues(source["keys"], SSHAgentKey);
	        this.error = source["error"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SSHForwardRule {
	    id: string;
	    name: string;
	    mode: string;
	    bindHost: string;
	    bindPort: number;
	    targetHost: string;
	    targetPort: number;
	    autoStart: boolean;
	    closeWithSession: boolean;

	    static createFrom(source: any = {}) {
	        return new SSHForwardRule(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.mode = source["mode"];
	        this.bindHost = source["bindHost"];
	        this.bindPort = source["bindPort"];
	        this.targetHost = source["targetHost"];
	        this.targetPort = source["targetPort"];
	        this.autoStart = source["autoStart"];
	        this.closeWithSession = source["closeWithSession"];
	    }
	}
	export class SSHForwardStatus {
	    id: string;
	    name: string;
	    mode: string;
	    bindHost: string;
	    bindPort: number;
	    targetHost: string;
	    targetPort: number;
	    autoStart: boolean;
	    closeWithSession: boolean;
	    status: string;
	    lastError?: string;
	    rxBytes: number;
	    txBytes: number;
	    // Go type: time
	    startedAt?: any;

	    static createFrom(source: any = {}) {
	        return new SSHForwardStatus(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.mode = source["mode"];
	        this.bindHost = source["bindHost"];
	        this.bindPort = source["bindPort"];
	        this.targetHost = source["targetHost"];
	        this.targetPort = source["targetPort"];
	        this.autoStart = source["autoStart"];
	        this.closeWithSession = source["closeWithSession"];
	        this.status = source["status"];
	        this.lastError = source["lastError"];
	        this.rxBytes = source["rxBytes"];
	        this.txBytes = source["txBytes"];
	        this.startedAt = this.convertValues(source["startedAt"], null);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SSHRouteHop {
	    host: string;
	    port: number;
	    user: string;

	    static createFrom(source: any = {}) {
	        return new SSHRouteHop(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.user = source["user"];
	    }
	}

}

export namespace workflow {

	export class Argument {
	    name: string;
	    type: string;
	    description: string;
	    required?: boolean;
	    default?: any;
	    values?: string[];

	    static createFrom(source: any = {}) {
	        return new Argument(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.type = source["type"];
	        this.description = source["description"];
	        this.required = source["required"];
	        this.default = source["default"];
	        this.values = source["values"];
	    }
	}
	export class PluginInfo {
	    manifest?: extension.Manifest;
	    version?: string;
	    sha256?: string;
	    publisher?: string;
	    name: string;
	    description: string;
	    kind: string;
	    check_mode: string;
	    diff: boolean;
	    arguments: Argument[];
	    example: Record<string, any>;
	    notes?: string;

	    static createFrom(source: any = {}) {
	        return new PluginInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.manifest = this.convertValues(source["manifest"], extension.Manifest);
	        this.version = source["version"];
	        this.sha256 = source["sha256"];
	        this.publisher = source["publisher"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.kind = source["kind"];
	        this.check_mode = source["check_mode"];
	        this.diff = source["diff"];
	        this.arguments = this.convertValues(source["arguments"], Argument);
	        this.example = source["example"];
	        this.notes = source["notes"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

