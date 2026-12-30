"""Apply settings exported by the web interface to a separate local test."""

import json
import os
import re
from pathlib import Path

BINARY = ["0", "1"]
BOOLEAN = ["true", "false"]
EXPORTERS = ["otlp", "none", "console"]
CODEX = ["otlp-http", "none"]

ALLOWED = {
    "claude-code": {
        "CLAUDE_CODE_ENABLE_TELEMETRY": BINARY,
        "CLAUDE_CODE_ENHANCED_TELEMETRY_BETA": BINARY,
        "OTEL_TRACES_EXPORTER": EXPORTERS,
        "OTEL_LOGS_EXPORTER": EXPORTERS,
        "OTEL_METRICS_EXPORTER": EXPORTERS,
        "OTEL_LOG_TOOL_DETAILS": BINARY,
        "OTEL_LOG_TOOL_CONTENT": BINARY,
        "OTEL_LOG_USER_PROMPTS": BINARY,
        "permission mode": ["default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"],
        "policy": None,
    },
    "codex-cli": {
        "otel.exporter": CODEX,
        "otel.trace_exporter": CODEX,
        "otel.metrics_exporter": CODEX,
        "otel.log_user_prompt": BOOLEAN,
        "approval_policy": ["never", "on-request", "untrusted"],
        "sandbox": ["read-only", "workspace-write", "danger-full-access"],
        "features.multi_agent": BOOLEAN,
        "windows.sandbox": ["unelevated"],
        "policy": None,
    },
    "gemini-cli": {
        "GEMINI_TELEMETRY_ENABLED": BOOLEAN,
        "GEMINI_TELEMETRY_OTLP_PROTOCOL": ["http", "grpc"],
        "GEMINI_TELEMETRY_USE_COLLECTOR": BOOLEAN,
        "GEMINI_TELEMETRY_LOG_PROMPTS": BOOLEAN,
        "approval mode": ["default", "auto_edit", "yolo", "plan"],
        "model": None,
        "policy": None,
    },
    "copilot-cli": {
        "COPILOT_OTEL_ENABLED": BOOLEAN,
        "COPILOT_OFFLINE": ["true"],
        "COPILOT_OTEL_FILE_EXPORTER_PATH": None,
        "OTEL_INSTRUMENTATION_GENAI_CAPTURE_CONTENT": ["SPAN_ONLY", "NO_CONTENT", "EVENT_ONLY", "SPAN_AND_EVENT"],
        "permissions": None,
        "policy": None,
    },
}

# These describe the test itself and always come from scripts/capture.py.
FIXED = ("policy", "permissions", "model", "COPILOT_OTEL_FILE_EXPORTER_PATH")


def load(path, scenarios):
    data = json.loads(Path(path).read_text(encoding="utf-8-sig"))
    if not isinstance(data, dict):
        raise ValueError("Configuration must be a JSON object.")
    agent, scenario, settings = data.get("agent"), data.get("scenario"), data.get("settings")
    if agent not in ALLOWED:
        raise ValueError(f"Unknown agent: {agent}")
    if scenario not in scenarios:
        raise ValueError(f"Unknown test scenario: {scenario}")
    if not isinstance(settings, dict):
        raise ValueError("Configuration must contain a settings object.")
    for key, value in settings.items():
        if key not in ALLOWED[agent]:
            raise ValueError(f"Unsupported setting for {agent}: {key}")
        if not isinstance(value, str):
            raise ValueError(f"{key} must be a string.")
        choices = ALLOWED[agent][key]
        if choices is not None and value not in choices:
            raise ValueError(f"{key} must be one of: {', '.join(choices)}")
    return data


def replace_arg(cmd, flag, value):
    if flag in cmd:
        cmd[cmd.index(flag) + 1] = value
    else:
        cmd.extend([flag, value])


def set_toml(text, section, key, value):
    lines = text.splitlines()
    current = ""
    insert = None
    if not section:
        insert = next((i for i, line in enumerate(lines) if line.startswith("[")), len(lines))
    for i, line in enumerate(lines):
        if line.startswith("["):
            current = line.strip()[1:-1]
            if current == section:
                insert = i + 1
            continue
        if current == section and re.match(rf"^{re.escape(key)}\s*=", line):
            lines[i] = f"{key} = {value}"
            return "\n".join(lines) + "\n"
    if insert is None:
        lines.extend(["", f"[{section}]", f"{key} = {value}"])
    else:
        lines.insert(insert, f"{key} = {value}")
    return "\n".join(lines) + "\n"


def apply(custom, cmd, env, home, collector_url, out):
    agent = custom["agent"]
    for key, value in custom["settings"].items():
        if key in FIXED or (key == "windows.sandbox" and os.name != "nt"):
            continue
        if agent == "codex-cli":
            path = home / "config.toml"
            text = path.read_text(encoding="utf-8")
            if key == "sandbox":
                replace_arg(cmd, "--sandbox", value)
                continue
            section, _, name = key.rpartition(".")
            encoded = value
            if key in ("otel.exporter", "otel.trace_exporter", "otel.metrics_exporter"):
                signal = {"exporter": "logs", "trace_exporter": "traces", "metrics_exporter": "metrics"}[name]
                encoded = (f'{{ otlp-http = {{ endpoint = {json.dumps(collector_url + "/v1/" + signal)}, protocol = "binary" }} }}'
                           if value == "otlp-http" else '"none"')
            elif key in ("otel.log_user_prompt", "features.multi_agent"):
                encoded = value
            else:
                encoded = json.dumps(value)
            path.write_text(set_toml(text, section, name, encoded), encoding="utf-8")
        elif agent == "claude-code" and key == "permission mode":
            replace_arg(cmd, "--permission-mode", value)
        elif agent == "gemini-cli" and key == "approval mode":
            replace_arg(cmd, "--approval-mode", value)
        else:
            env[key] = value

    if agent == "gemini-cli":
        path = home / ".gemini" / "settings.json"
        data = json.loads(path.read_text(encoding="utf-8"))
        telemetry = data.setdefault("telemetry", {})
        telemetry["enabled"] = env.get("GEMINI_TELEMETRY_ENABLED") == "true"
        telemetry["logPrompts"] = env.get("GEMINI_TELEMETRY_LOG_PROMPTS") == "true"
        path.write_text(json.dumps(data), encoding="utf-8")
        if env.get("GEMINI_TELEMETRY_OTLP_PROTOCOL") == "grpc":
            collector = json.loads((out.parent / "collector.json").read_text(encoding="utf-8"))
            env["GEMINI_TELEMETRY_OTLP_ENDPOINT"] = "http://" + collector["receivers"]["otlp"]["protocols"]["grpc"]["endpoint"]
