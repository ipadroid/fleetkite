#!/usr/bin/env python3
"""Run the two sample plugins over verified SSH on dedicated test machines."""

import argparse
import json
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import uuid
import zipfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--runner", type=Path, required=True, help="Built cli-example-runner")
    parser.add_argument("--host", action="append", required=True)
    parser.add_argument("--port", type=int, default=22)
    parser.add_argument("--user", required=True)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--known-hosts", type=Path, required=True)
    parser.add_argument("--remote-root", required=True, help="Existing private directory with a private nested/ subdirectory")
    parser.add_argument("--report-dir", type=Path, required=True)
    args = parser.parse_args()
    args.report_dir.mkdir(parents=True, exist_ok=True)
    samples = Path(__file__).resolve().parent
    relative = f"nested/fleetkite-v1-{uuid.uuid4().hex}.txt"
    remote = shlex.quote(f"{args.remote_root}/{relative}")

    def ssh(host, command):
        return subprocess.check_output([
            "ssh", "-p", str(args.port), "-i", str(args.key.resolve()),
            "-o", f"UserKnownHostsFile={args.known_hosts.resolve()}",
            "-o", "StrictHostKeyChecking=yes", "-o", "BatchMode=yes",
            "-o", "ConnectTimeout=5", f"{args.user}@{host}", command,
        ], text=True)

    with tempfile.TemporaryDirectory(prefix="fleetkite-plugin-qa-") as directory:
        root = Path(directory)
        env = os.environ | {"FLEETKITE_DATA_DIR": str(root / "data")}

        def cli(*command):
            return subprocess.check_output([str(args.cli.resolve()), *command], env=env, text=True)

        for sample in ("service-status", "test-text-file"):
            local = samples / sample
            bundle = root / f"{sample}.zip"
            with zipfile.ZipFile(bundle, "w") as archive:
                for name in ("manifest.yaml", "index.js"):
                    archive.write(local / name, name)
            from_dir = json.loads(cli("plugins", "install", str(local), "--format", "json"))
            from_zip = json.loads(cli("plugins", "install", str(bundle), "--format", "json"))
            assert from_dir["sha256"] == from_zip["sha256"]
            name = from_dir["name"]
            cli("plugins", "lock", name, "--project", str(root))
            description = json.loads(cli("plugins", "show", name, "--project", str(root), "--format", "json"))
            assert description["manifest"]["id"] == name
        catalogue = json.loads(cli("plugins", "list", "--project", str(root), "--format", "json"))
        assert {"fleetkite/service-status", "fleetkite/test-text-file"}.issubset({p["name"] for p in catalogue})

        roots = [{
            "target": {"address": host, "port": args.port, "user": args.user},
            "roots": {"test": args.remote_root},
        } for host in args.host]
        approvals = root / "roots.json"
        approvals.write_text(json.dumps(roots))
        cli("plugins", "trust", "fleetkite/service-status", "--yes")
        cli("plugins", "trust", "fleetkite/test-text-file", "--roots", str(approvals), "--yes")

        suite = root / "playbook.yml"
        suite.write_bytes((samples / "playbook.yml").read_bytes())
        connection = root / "connection.json"
        initial = "FleetKite plugin regression\n"
        update = "FleetKite plugin regression updated\n"

        def execute(label, action, applied, content, *, check=False, path=relative, failing=False):
            configuration = {
                "global": {
                    "default_user": args.user, "default_key_path": str(args.key.resolve()),
                    "known_hosts_path": str(args.known_hosts.resolve()), "strict_host_key_check": True,
                },
                "servers": [{"ip": host, "port": args.port} for host in args.host],
                "vars": {
                    "expected_action": action, "expected_applied": applied,
                    "text_path": path, "desired_text": content,
                },
            }
            connection.write_text(json.dumps(configuration))
            summary = args.report_dir.resolve() / (label + ".json")
            cmd = [
                str(args.runner.resolve()), "-connection", str(connection), "-suite", str(suite),
                "-binary", str(args.cli.resolve()), "--", "--diff", "--json-summary", str(summary),
            ]
            if check:
                cmd.append("--check")
            result = subprocess.run(cmd, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
            (args.report_dir / (label + ".log")).write_text(result.stdout)
            assert result.returncode == int(failing), f"{label}: {result.stdout}"
            report = json.loads(summary.read_text())
            assert report["status"] == ("failed" if failing else "success")
            if not failing:
                assert report["tasks"]["changed"] == (0 if action == "unchanged" else len(args.host))
                assert report["tasks"]["failed"] == 0
            return result.stdout

        try:
            for host in args.host:
                assert ssh(host, "systemctl is-active systemd-journald.service").strip() == "active"
                ssh(host, f"test ! -e {remote}")
            result = execute("create-check", "create", False, initial, check=True)
            assert "--- /dev/null" in result and "[check mode]" in result
            for host in args.host:
                ssh(host, f"test ! -e {remote}")
            execute("create", "create", True, initial)
            for host in args.host:
                assert ssh(host, f"cat -- {remote}") == initial
            execute("repeat", "unchanged", False, initial)

            result = execute("update-check", "update", False, update, check=True)
            assert "-FleetKite plugin regression" in result and "+FleetKite plugin regression updated" in result
            for host in args.host:
                assert ssh(host, f"cat -- {remote}") == initial
            execute("update", "update", True, update)
            for host in args.host:
                assert ssh(host, f"cat -- {remote}") == update
            execute("repeat-updated", "unchanged", False, update)

            absent_parent = f"missing-{uuid.uuid4().hex}"
            msg = execute("missing-parent", "", False, initial, path=absent_parent + "/file", failing=True)
            assert "must already exist" in msg
            for host in args.host:
                ssh(host, f"test ! -e {shlex.quote(args.remote_root + '/' + absent_parent)}")
            msg = execute("traversal", "", False, initial, check=True, path="../outside.txt", failing=True)
            assert "without traversal" in msg
        finally:
            for host in args.host:
                ssh(host, f"rm -f -- {remote}")

    print(f"Plugin acceptance passed on {len(args.host)} SSH hosts. Reports: {args.report_dir.resolve()}")


if __name__ == "__main__":
    main()
